package app

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"
)

// setAutoMode is a local-user-only action. Safe mode requires explicit
// confirmation. A changed epoch revokes all previously granted auto sessions.
func (a *App) setAutoMode(id, mode string, confirm bool) error {
	switch mode {
	case "off", "review", "safe":
	default:
		return errors.New("invalid background sync mode")
	}
	if mode == "safe" && !confirm {
		return errors.New("explicit safe-sync confirmation required")
	}
	endAuto := a.beginProfileClose(id, true)
	defer endAuto()
	release, err := a.drainSyncGrant(id)
	if err != nil {
		return err
	}
	defer release()
	a.syncGate.Lock()
	defer a.syncGate.Unlock()
	a.mu.Lock()
	p, ok := a.disk.Profiles[id]
	if !ok || !p.Enabled {
		a.mu.Unlock()
		return errors.New("profile not active")
	}
	if modeOf(p) == mode {
		a.mu.Unlock()
		return nil
	}
	if mode == "safe" && p.RemoteGrantID == "" {
		a.mu.Unlock()
		return errors.New("preview the matching folder link manually before enabling safe sync")
	}
	old := p
	p.AutoMode = mode
	p.AutoEpoch = randomID()
	oldJobs := map[string]diskJob{}
	cancelIDs := []string{}
	a.disk.Profiles[id] = p
	for jid, j := range a.disk.Jobs {
		if j.ProfileID == id && j.Auto != nil && !terminalJob(j.Status) {
			oldJobs[jid] = j
			j.Status = "cancelled"
			j.Error = "Automatic sync consent changed"
			j.UpdatedAt = time.Now()
			a.disk.Jobs[jid] = j
			cancelIDs = append(cancelIDs, jid)
		}
	}
	if err = a.saveLocked(); err != nil {
		a.disk.Profiles[id] = old
		for jid, j := range oldJobs {
			a.disk.Jobs[jid] = j
		}
		a.mu.Unlock()
		return err
	}
	for _, jid := range cancelIDs {
		if stop := a.running[jid]; stop != nil {
			stop()
		}
	}
	var incoming []string
	for oid, permit := range a.disk.AutoOffers {
		if permit.ProfileID == id {
			incoming = append(incoming, oid)
		}
	}
	for key, v := range a.previews {
		if v.ProfileID == id {
			delete(a.previews, key)
		}
	}
	a.mu.Unlock()
	a.idle.forget(id)
	a.autoMu.Lock()
	for key, s := range a.autoSessions {
		if s.ProfileID == id {
			delete(a.autoSessions, key)
		}
	}
	if a.autoStatus == nil {
		a.autoStatus = map[string]AutoStatus{}
	}
	a.autoStatus[id] = AutoStatus{Mode: mode, State: "idle", Message: "Background mode updated"}
	a.autoMu.Unlock()
	for _, oid := range incoming {
		o, exists := a.rx.Get(oid)
		if exists && (o.Status == "pending" || o.Status == "approved") {
			if a.rx.Cancel(oid) == nil {
				a.unpinCancelled(oid)
			}
		}
	}
	return nil
}
func (a *App) unpinCancelled(id string) {
	a.mu.Lock()
	profile := a.disk.SyncOffers[id]
	a.mu.Unlock()
	if profile == "" {
		return
	}
	o, ok := a.rx.Get(id)
	if ok && (o.Status == "rejected" || o.Status == "cancelled") {
		if a.clearAncestorPairs(id) == nil {
			_ = a.rx.UnpinReceipt(id)
		}
	}
}

// Discarding a completed sync receipt removes only app-private verified copies,
// never the original files or any live selected folder. A local user must
// explicitly choose this action; no automatic deletion of unreviewed data.
func (a *App) discardSyncReceipt(id string) error {
	if !validOfferID(id) {
		return errors.New("invalid receipt ID")
	}
	a.syncGate.Lock()
	defer a.syncGate.Unlock()
	o, ok := a.rx.Get(id)
	if !ok || (o.Status != "completed" && o.Status != "cancelled" && o.Status != "rejected") {
		return errors.New("sync receipt is not terminal")
	}
	a.mu.Lock()
	if a.disk.SyncOffers[id] == "" && !a.rx.IsPinned(id) {
		a.mu.Unlock()
		return errors.New("not a sync receipt")
	}
	if a.disk.DiscardedSync == nil {
		a.disk.DiscardedSync = map[string]bool{}
	}
	oldPairs, hadPairs := a.disk.SyncAncestors[id]
	delete(a.disk.SyncAncestors, id)
	a.disk.DiscardedSync[id] = true
	err := a.saveLocked()
	if err != nil {
		delete(a.disk.DiscardedSync, id)
		if hadPairs {
			a.disk.SyncAncestors[id] = oldPairs
		}
	}
	a.mu.Unlock()
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(filepath.Join(a.cfg.StateDir, "sync-incoming"))
	if err != nil {
		return err
	}
	defer root.Close()
	if err = root.RemoveAll(id); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("private receipt cleanup: %w", err)
	}
	return a.rx.UnpinReceipt(id)
}
func (a *App) clearHistory() (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	old := map[string]diskJob{}
	for id, j := range a.disk.Jobs {
		if !terminalJob(j.Status) {
			continue
		}
		retain := false
		for _, stage := range j.StageIDs {
			if _, ok := a.disk.Stages[stage]; ok {
				retain = true
				break
			}
		}
		if retain {
			continue
		}
		old[id] = j
		delete(a.disk.Jobs, id)
	}
	if err := a.saveLocked(); err != nil {
		for id, j := range old {
			a.disk.Jobs[id] = j
		}
		return 0, err
	}
	return len(old), nil
}
func (a *App) openInbox() error {
	if mobileSandbox(a.cfg.Platform) || (runtime.GOOS != "windows" && runtime.GOOS != "darwin") {
		return errors.New("native Inbox opening is unavailable on this platform")
	}
	a.mu.Lock()
	path := a.disk.Settings.ReceiveRoot
	a.mu.Unlock()
	root, err := canonicalRoot(path)
	if err != nil {
		return err
	}
	// Explorer receives one filesystem-directory argument, not a shell string.
	var cmd *exec.Cmd
	if runtime.GOOS == "darwin" {
		cmd = exec.Command("/usr/bin/open", "--", root)
	} else {
		cmd = exec.Command("explorer.exe", root)
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// Private sync staging can be purged after the durable applied receipt proves
// all reviewed copies were published or already identical. User files and
// retained versions are outside this app-owned staging root.
func (a *App) cleanupAppliedSync(id string) error {
	if !validOfferID(id) {
		return errors.New("invalid receipt ID")
	}
	a.mu.Lock()
	applied := a.disk.AppliedSync[id]
	a.mu.Unlock()
	if !applied {
		return errors.New("sync receipt not fully applied")
	}
	root, err := os.OpenRoot(filepath.Join(a.cfg.StateDir, "sync-incoming"))
	if err != nil {
		return err
	}
	defer root.Close()
	if err = root.RemoveAll(id); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err = a.clearAncestorPairs(id); err != nil {
		return err
	}
	return a.rx.UnpinReceipt(id)
}

// Reconcile the only crash gap between a receiver's pinned journal and app
// metadata. Never convert an orphan protected receipt into an ordinary offer.
func (a *App) recoverReceiptPins() error {
	for _, o := range a.rx.List() {
		if !a.rx.IsPinned(o.ID) {
			continue
		}
		a.mu.Lock()
		profile := a.disk.SyncOffers[o.ID]
		applied := a.disk.AppliedSync[o.ID]
		discarded := a.disk.DiscardedSync[o.ID]
		a.mu.Unlock()
		if applied {
			_ = a.cleanupAppliedSync(o.ID)
			continue
		}
		if discarded {
			_ = a.discardSyncReceipt(o.ID)
			continue
		}
		if o.Status == "pending" && profile == "" {
			if err := a.rx.Reject(o.ID); err != nil {
				return err
			}
			_ = a.rx.UnpinReceipt(o.ID)
			continue
		}
		if profile == "" && o.Status == "approved" {
			if err := a.rx.Cancel(o.ID); err != nil {
				return err
			}
			continue
		}
		if profile != "" && (o.Status == "cancelled" || o.Status == "rejected") {
			a.unpinCancelled(o.ID)
		}
	}
	return nil
}

func (a *App) clearAncestorPairs(id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	old, ok := a.disk.SyncAncestors[id]
	if !ok {
		return nil
	}
	delete(a.disk.SyncAncestors, id)
	if err := a.saveLocked(); err != nil {
		a.disk.SyncAncestors[id] = old
		return err
	}
	return nil
}
