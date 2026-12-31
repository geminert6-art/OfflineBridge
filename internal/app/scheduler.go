package app

// The foreground application owns this loop. It does not install a service,
// wake a sleeping device or touch external Android Storage Access Framework
// trees. Safe mode is bilateral; "review" compares metadata only, never
// creates an Apply capability, queues bytes or accepts incoming offers.
import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"offlinebridge/internal/transfer"
)

const autoInterval = 2 * time.Minute
const autoInboxInterval = 5 * time.Second
const maxAutoChecks = 2
const maxAutoReceipts = 2

// Avoid repeatedly hashing a large folder or consuming ordinary Android
// battery. Check now remains a separate, bounded user-requested operation.
func autoCheckInterval(platform string, work time.Duration) time.Duration {
	base := autoInterval
	if mobileSandbox(platform) {
		base = 5 * time.Minute
	}
	// Only lengthen intervals. Cap before multiplication to avoid overflow.
	if work > 15*time.Minute/4 {
		return 15 * time.Minute
	}
	if longer := work * 4; longer > base {
		return longer
	}
	return base
}

func (a *App) startBackground() {
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		tick := time.NewTicker(autoInboxInterval)
		defer tick.Stop()
		for {
			select {
			case <-a.ctx.Done():
				return
			case now := <-tick.C:
				a.pumpAutoInbox()
				a.pumpAutoChecks(now)
			}
		}
	}()
}

// Existing accepted, pending, paused, or unreviewed work takes precedence.
// This intentionally includes manual items: automatic planning must never
// replace an explicit outstanding user decision.
func (a *App) profileWorkPending(profileID string) bool {
	a.mu.Lock()
	for _, j := range a.disk.Jobs {
		if j.ProfileID == profileID && !terminalJob(j.Status) {
			a.mu.Unlock()
			return true
		}
	}
	var ids []string
	for id, pid := range a.disk.SyncOffers {
		if pid == profileID && !a.disk.AppliedSync[id] && !a.disk.DiscardedSync[id] {
			ids = append(ids, id)
		}
	}
	a.mu.Unlock()
	for _, id := range ids {
		s, ok := a.rx.Status(id)
		if ok && (s == transfer.StatusPending || s == transfer.StatusApproved || s == transfer.StatusCompleted) {
			return true
		}
	}
	return false
}

func shortAutoError(e error) string {
	if e == nil {
		return ""
	}
	msg := strings.Join(strings.Fields(e.Error()), " ")
	if len([]rune(msg)) > 240 {
		return string([]rune(msg)[:237]) + "…"
	}
	return msg
}

// Update local UI only for this exact consent generation. A late result from
// a revoked session must not overwrite the new mode or suggest it is running.
func (a *App) updateAutoStatus(p Profile, s AutoStatus) {
	a.mu.Lock()
	defer a.mu.Unlock()
	live, ok := a.disk.Profiles[p.ID]
	if !ok || !live.Enabled || modeOf(live) != modeOf(p) || live.AutoEpoch != p.AutoEpoch || a.ctx.Err() != nil {
		return
	}
	a.autoMu.Lock()
	defer a.autoMu.Unlock()
	if a.autoStatus == nil {
		a.autoStatus = map[string]AutoStatus{}
	}
	old := a.autoStatus[p.ID]
	s.Mode = modeOf(p)
	if s.State == "applied" && old.Manual > 0 {
		s.Manual = old.Manual
		s.Message += fmt.Sprintf(" Last comparison had %d change(s) for manual review.", old.Manual)
	}
	if s.LastCheck.IsZero() {
		s.LastCheck = old.LastCheck
	}
	if s.NextCheck.IsZero() {
		s.NextCheck = old.NextCheck
	}
	a.autoStatus[p.ID] = s
}

// makeAutoReady atomically admits at most two comparisons globally and one
// per peer. File scanning, TLS calls and UI progress never hold app.mu.
func (a *App) makeAutoReady(p Profile, now time.Time, force bool) (bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	live, ok := a.disk.Profiles[p.ID]
	if !ok || !live.Enabled || a.ctx.Err() != nil {
		return false, errors.New("folder unavailable")
	}
	if modeOf(live) == "off" || live.AutoEpoch != p.AutoEpoch || modeOf(live) != modeOf(p) {
		return false, errors.New("background sync is off or changed")
	}
	a.autoMu.Lock()
	defer a.autoMu.Unlock()
	if a.autoStatus == nil {
		a.autoStatus = map[string]AutoStatus{}
	}
	if a.autoRunning == nil {
		a.autoRunning = map[string]bool{}
	}
	if a.autoRunning[p.ID] {
		return false, errors.New("a check is already running")
	}
	s := a.autoStatus[p.ID]
	s.Mode = modeOf(live)
	if !force && now.Before(s.NextCheck) {
		return false, nil
	}
	if !validGrantWire(live.RemoteGrantID) {
		s.State = "review"
		s.Message = "Compare this folder manually once to link it to the peer’s current folder."
		s.NextCheck = now.Add(autoCheckInterval(a.cfg.Platform, 0))
		a.autoStatus[p.ID] = s
		return false, errors.New("first compare the two selected folders manually")
	}
	// A review-only check can start at either end; preflight must obtain
	// remote metadata consent before reading or transmitting any manifest.
	if s.Mode == "safe" && a.id.Local().ID >= p.PeerID {
		s.State = "waiting"
		s.Message = "Listening for safe changes. The paired device runs the comparison."
		s.NextCheck = now.Add(autoCheckInterval(a.cfg.Platform, 0))
		a.autoStatus[p.ID] = s
		if force {
			return false, errors.New("this device is listening; use Check now on the paired device")
		}
		return false, nil
	}
	if len(a.autoRunning) >= maxAutoChecks {
		return false, errors.New("other folders are checking; try again shortly")
	}
	for id := range a.autoRunning {
		if other, ok := a.disk.Profiles[id]; ok && other.PeerID == p.PeerID {
			return false, errors.New("another folder on this peer is checking")
		}
	}
	a.autoRunning[p.ID] = true
	s.State = "checking"
	s.Message = "Comparing the two authorized folders…"
	s.LastCheck = now
	s.NextCheck = now.Add(autoCheckInterval(a.cfg.Platform, 0))
	a.autoStatus[p.ID] = s
	// A nonzero WaitGroup owner (scheduler or HTTP handler lifecycle) remains
	// while admitting this goroutine; App.Close cancels and drains both.
	a.wg.Add(1)
	return true, nil
}
func (a *App) launchAutoCheck(p Profile, now time.Time, force bool) error {
	ok, err := a.makeAutoReady(p, now, force)
	if !ok {
		return err
	}
	go func() {
		defer a.wg.Done()
		defer func() { a.autoMu.Lock(); delete(a.autoRunning, p.ID); a.autoMu.Unlock() }()
		ctx, stop := context.WithTimeout(a.ctx, 5*time.Minute)
		defer stop()
		start := time.Now()
		s := a.runAutoCheck(ctx, p, force)
		s.LastCheck = time.Now()
		next := s.LastCheck.Add(autoCheckInterval(a.cfg.Platform, s.LastCheck.Sub(start)))
		// A negative hint's full-scrub deadline is stricter than the normal
		// adaptive interval; arrange the next eligible tick accordingly.
		if s.NextCheck.IsZero() || next.Before(s.NextCheck) {
			s.NextCheck = next
		}
		a.updateAutoStatus(p, s)
	}()
	return nil
}
func (a *App) requestAutoCheck(profileID string) error {
	p, ok := a.getProfile(profileID)
	if !ok {
		return errors.New("folder no longer exists")
	}
	return a.launchAutoCheck(p, time.Now(), true)
}
func (a *App) autoBlockedSnapshot() map[string]string {
	a.autoMu.Lock()
	defer a.autoMu.Unlock()
	out := make(map[string]string, len(a.autoBlocked))
	for id, e := range a.autoBlocked {
		out[id] = e
	}
	return out
}

func (a *App) pumpAutoChecks(now time.Time) {
	a.mu.Lock()
	// Reports are transient presentation data, not an unbounded independent
	// history. Keep explicit decisions and durable receipts in the main store.
	a.autoMu.Lock()
	for id := range a.autoStatus {
		if _, ok := a.disk.Profiles[id]; !ok {
			delete(a.autoStatus, id)
		}
	}
	for id := range a.autoBlocked {
		if _, ok := a.disk.AutoOffers[id]; !ok || a.disk.AppliedSync[id] || a.disk.DiscardedSync[id] {
			delete(a.autoBlocked, id)
		}
	}
	for id, session := range a.autoSessions {
		if !now.Before(session.Expiry) {
			delete(a.autoSessions, id)
		}
	}
	a.autoMu.Unlock()
	var profiles []Profile
	for _, p := range a.disk.Profiles {
		if p.Enabled && modeOf(p) != "off" {
			profiles = append(profiles, p)
		}
	}
	a.mu.Unlock()
	sort.Slice(profiles, func(i, j int) bool { return profiles[i].ID < profiles[j].ID })
	for _, p := range profiles {
		_ = a.launchAutoCheck(p, now, false)
	}
}

func (a *App) runAutoCheck(ctx context.Context, p Profile, force bool) AutoStatus {
	s := AutoStatus{Mode: modeOf(p)}
	failed := func(e error) AutoStatus { s.State = "review"; s.Message = shortAutoError(e); return s }
	if modeOf(p) == "off" {
		return failed(errors.New("background sync is off"))
	}
	if modeOf(p) == "safe" && a.id.Local().ID >= p.PeerID {
		return failed(errors.New("paired device initiates this link"))
	}
	live, e := a.activeGrant(p.ID)
	if e != nil {
		return failed(e)
	}
	if live.AutoEpoch != p.AutoEpoch || live.AutoMode != p.AutoMode || !validGrantWire(p.RemoteGrantID) || live.RemoteGrantID != p.RemoteGrantID || live.FilterDigest != p.FilterDigest {
		return failed(errors.New("folder consent changed; compare manually"))
	}
	if a.profileWorkPending(p.ID) {
		s.State = "waiting"
		s.Message = "Finish or review the existing folder transfer before another comparison."
		return s
	}
	// Keep a cancellable lease until all local staging and reverse requests
	// end, not just until the metadata comparison returns.
	lease, release, e := a.beginSyncLease(ctx, p.ID)
	if e != nil {
		return failed(e)
	}
	defer release()
	v, answer, quiet, e := a.previewScheduled(lease, p, modeOf(p) == "safe", force)
	if e != nil {
		s.State = "waiting"
		if errors.Is(e, errPeerBackgroundOff) {
			s.Message = "No file lists shared. Enable background comparisons on both devices."
			return s
		}
		s.Message = "Comparison unavailable: " + shortAutoError(e)
		return s
	}
	if quiet != nil {
		// No manifest, content check, baseline update, automatic session or
		// transfer can be constructed from this optional negative hint.
		s.State = "metadata-unchanged"
		s.Message = "No metadata changes since last full comparison. File contents were not rehashed on this check."
		a.idle.Lock()
		basis, known := a.idle.pairs[p.ID]
		a.idle.Unlock()
		if modeOf(p) == "safe" && known && basis.RemoteMode != "safe" {
			s.Message += " The paired device has not enabled safe automatic sync."
		}
		s.LastVerified = quiet.LastVerified
		s.FullDue = quiet.FullDue
		s.NextCheck = quiet.FullDue
		return s
	}
	// Actual full comparison, not an idle observation. If a quiet basis
	// was established, publish its exact verification/scrub timestamps.
	s.LastVerified = time.Now()
	a.idle.Lock()
	if basis, ok := a.idle.pairs[p.ID]; ok && !basis.VerifiedAt.IsZero() {
		s.LastVerified = basis.VerifiedAt
		s.FullDue = basis.VerifiedAt.Add(idleFullInterval(a.cfg.Platform))
		s.NextCheck = s.FullDue
	}
	a.idle.Unlock()
	s.Changes = len(v.Actions)
	if modeOf(p) == "review" {
		s.Manual = s.Changes
		s.State = "review"
		if s.Changes == 0 {
			s.State = "up-to-date"
			s.Message = "Folders match. Review-only mode sent no files."
		} else {
			s.Message = fmt.Sprintf("%d change(s) to review. No files were sent.", s.Changes)
		}
		return s
	}
	if answer.Mode != "safe" {
		s.State = "waiting"
		s.Manual = s.Changes
		s.Message = "No files sent: the paired device has not enabled safe automatic sync."
		return s
	}
	// Manual work may have arrived while hashing large roots. Do not supersede it.
	if a.profileWorkPending(p.ID) {
		s.State = "waiting"
		s.Message = "A folder transfer is already awaiting review."
		return s
	}
	plan, e := a.installAutoSession(p, v, answer)
	if e != nil {
		return failed(e)
	}
	s.Manual = plan.Manual
	queued := 0
	for _, batch := range splitSyncBatches(plan.Outgoing) {
		if e = lease.Err(); e != nil {
			return failed(e)
		}
		a.syncGate.RLock()
		_, e = a.queueAutoGrantFiles(lease, p, batch, plan.RemoteGrant, plan.Permit)
		a.syncGate.RUnlock()
		if e != nil {
			return failed(e)
		}
		queued += len(batch)
	}
	for _, batch := range splitSyncBatches(plan.Incoming) {
		if e = lease.Err(); e != nil {
			return failed(e)
		}
		current, e := a.activeGrant(p.ID)
		if e != nil {
			return failed(e)
		}
		if modeOf(current) != "safe" || current.AutoEpoch != p.AutoEpoch || current.RemoteGrantID != plan.RemoteGrant || current.FilterDigest != p.FilterDigest {
			return failed(errors.New("automatic permission changed before requesting incoming files"))
		}
		a.mu.Lock()
		address := a.disk.Addresses[p.PeerID]
		a.mu.Unlock()
		if !validAddress(address) {
			return failed(errors.New("paired device address unavailable"))
		}
		c := a.syncWorkClient(p.PeerID)
		var reply struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		}
		// Request travels initiator -> peer; the peer authenticates and reverses
		// the epochs for its returned, independently authorized sender job.
		e = peerJSON(lease, c, address, "POST", "/v1/sync/pull", pullWire{Name: p.Name, GrantID: plan.RemoteGrant, ReturnGrantID: p.ID, Paths: batch, Auto: &plan.Permit, FilterDigest: p.FilterDigest}, &reply)
		c.CloseIdleConnections()
		if e != nil {
			return failed(fmt.Errorf("reverse offer not confirmed; check transfers: %w", syncPeerWaitFailure(lease, e)))
		}
		if !validGrantWire(reply.ID) || reply.Status == "" {
			return failed(errors.New("peer did not confirm its queued job"))
		}
		queued += len(batch)
	}
	switch {
	case queued > 0:
		s.State = "transferring"
		s.Message = fmt.Sprintf("%d verified change(s) queued; %d require manual review.", queued, s.Manual)
	case s.Manual > 0:
		s.State = "review"
		s.Message = fmt.Sprintf("%d change(s) need a decision. Conflicts and deletions were left untouched.", s.Manual)
	default:
		s.State = "up-to-date"
		s.Message = "Folders match. No files needed to move."
	}
	return s
}

type autoInboxItem struct {
	id     string
	p      Profile
	permit AutoOfferPermit
}

// Only peer-validated session receipts are eligible. Ad-hoc offers and
// ordinary/manual folder offers never enter this list, irrespective of names.
func (a *App) pumpAutoInbox() {
	a.mu.Lock()
	var items []autoInboxItem
	for id, perm := range a.disk.AutoOffers {
		if a.disk.AppliedSync[id] || a.disk.DiscardedSync[id] {
			continue
		}
		p, ok := a.disk.Profiles[perm.ProfileID]
		if !ok || !p.Enabled || modeOf(p) != "safe" {
			continue
		}
		items = append(items, autoInboxItem{id, p, perm})
	}
	a.mu.Unlock()
	sort.Slice(items, func(i, j int) bool { return items[i].id < items[j].id })
	for _, item := range items {
		status, ok := a.rx.Status(item.id)
		if !ok {
			continue
		}
		if status == transfer.StatusApproved {
			// A restarted/expired half-received offer cannot safely resume as
			// automatic. Keep its private bytes, but show a concrete reason
			// instead of leaving the receiver silently "receiving" forever.
			if a.autoPermitCurrent(item.p, item.id, item.permit) {
				continue
			}
		} else if status != transfer.StatusPending && status != transfer.StatusCompleted {
			continue
		}
		if !a.claimAutoInbox(item) {
			continue
		}
		go func(item autoInboxItem, status string) {
			defer a.wg.Done()
			defer func() { a.autoMu.Lock(); delete(a.autoOfferRunning, item.id); a.autoMu.Unlock() }()
			e := a.runAutoInbox(item, status)
			if e != nil && a.ctx.Err() == nil {
				a.autoMu.Lock()
				if a.autoBlocked == nil {
					a.autoBlocked = map[string]string{}
				}
				a.autoBlocked[item.id] = shortAutoError(e)
				a.autoMu.Unlock()
				a.updateAutoStatus(item.p, AutoStatus{State: "review", Message: "Incoming changes need manual review: " + shortAutoError(e), Manual: 1})
			}
		}(item, status)
	}
}
func (a *App) claimAutoInbox(item autoInboxItem) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.ctx.Err() != nil || a.disk.AppliedSync[item.id] || a.disk.DiscardedSync[item.id] || a.disk.AutoOffers[item.id] != item.permit {
		return false
	}
	p, ok := a.disk.Profiles[item.p.ID]
	if !ok || modeOf(p) != "safe" || p.AutoEpoch != item.p.AutoEpoch {
		return false
	}
	a.autoMu.Lock()
	defer a.autoMu.Unlock()
	if a.autoOfferRunning == nil {
		a.autoOfferRunning = map[string]bool{}
	}
	if a.autoOfferRunning[item.id] || len(a.autoOfferRunning) >= maxAutoReceipts || a.autoBlocked[item.id] != "" {
		return false
	}
	for id := range a.autoOfferRunning {
		if a.disk.SyncOffers[id] == p.ID {
			return false
		}
	}
	a.autoOfferRunning[item.id] = true
	a.wg.Add(1)
	return true
}
func (a *App) runAutoInbox(item autoInboxItem, status string) error {
	if a.ctx.Err() != nil {
		return a.ctx.Err()
	}
	p, e := a.activeGrant(item.p.ID)
	if e != nil {
		return e
	}
	if !a.autoPermitCurrent(p, item.id, item.permit) {
		return errors.New("session expired, restarted, or consent changed")
	}
	switch status {
	case transfer.StatusApproved:
		return nil // an already approved, still-live session needs no action
	case transfer.StatusPending:
		// This wrapper checks the same grant *inside* the read gate covering
		// private receiver approval. No live user file is published here.
		return a.approveReceiveAuto(item.id, item.permit)
	case transfer.StatusCompleted:
		v, e := a.reviewIncoming(item.id)
		if e != nil {
			return e
		}
		if e = a.checkAutoCommit(p, item.id, v.Incoming, item.permit); e != nil {
			return e
		}
		_, e = a.commitIncomingAuto(p.ID, v.ID, item.permit)
		if e == nil {
			a.updateAutoStatus(p, AutoStatus{State: "applied", Message: fmt.Sprintf("Applied %d verified incoming file(s).", len(v.Incoming)), LastCheck: time.Now(), Changes: len(v.Incoming)})
		}
		return e
	}
	return errors.New("automatic receipt is not ready")
}
