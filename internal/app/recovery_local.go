package app

// Local recovery is a separate short-lived explicit directory selection. No
// peer authorization, discovery or network operation is needed. The exact
// directory identity is rechecked for every access, and any current Safe
// overlap requires fresh acknowledgement before writing a recovered file.
import (
	"context"
	"errors"
	"time"

	"offlinebridge/internal/syncplan"
)

const recoveryTTL = 15 * time.Minute
const maxLocalRecoveries = 16

type localRecoveryGrant struct {
	ID           string    `json:"id"`
	Folder       string    `json:"folder"`
	RootIdentity string    `json:"-"`
	ExpiresAt    time.Time `json:"expiresAt"`
	LinkedFolder bool      `json:"linkedFolder"`
	AutoMayShare bool      `json:"autoMayShare"`
}

func (a *App) recoveryOverlapLocked(root string) (bool, bool) {
	linked, safe := false, false
	for _, p := range a.disk.Profiles {
		if !p.Enabled || (!inside(p.Root, root) && !inside(root, p.Root)) {
			continue
		}
		linked = true
		if modeOf(p) == "safe" {
			safe = true
		}
	}
	return linked, safe
}

func (a *App) startLocalRecovery(path string) (localRecoveryGrant, error) {
	var out localRecoveryGrant
	a.syncGate.RLock()
	defer a.syncGate.RUnlock()
	if mobileSandbox(a.cfg.Platform) {
		if path != "" {
			return out, errors.New("Mobile recovery uses only the authorized private mirror")
		}
		path = a.cfg.SyncRoot
		if path == "" {
			return out, errors.New("private sync folder is unavailable")
		}
	}
	root, e := canonicalRoot(path)
	if e != nil {
		return out, e
	}
	if !mobileSandbox(a.cfg.Platform) && (inside(a.cfg.StateDir, root) || inside(root, a.cfg.StateDir)) {
		return out, errors.New("select the original versioned folder outside application data")
	}
	rootID, e := syncplan.DirectoryIdentity(root)
	if e != nil {
		return out, e
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	if a.localRecoveries == nil {
		a.localRecoveries = map[string]localRecoveryGrant{}
	}
	for id, g := range a.localRecoveries {
		if !now.Before(g.ExpiresAt) {
			delete(a.localRecoveries, id)
		}
	}
	if len(a.localRecoveries) >= maxLocalRecoveries {
		return out, errors.New("too many local recovery selections; close a previous selection")
	}
	link, safe := a.recoveryOverlapLocked(root)
	out = localRecoveryGrant{ID: randomID(), Folder: root, RootIdentity: rootID, ExpiresAt: now.Add(recoveryTTL), LinkedFolder: link, AutoMayShare: safe}
	a.localRecoveries[out.ID] = out
	return out, nil
}

func (a *App) closeLocalRecovery(id string) {
	a.syncGate.Lock()
	defer a.syncGate.Unlock()
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.localRecoveries, id)
}

// Caller holds syncGate (exclusive for writes, read for inspection).
func (a *App) localRecovery(id string) (localRecoveryGrant, error) {
	var zero localRecoveryGrant
	if !validGrantWire(id) {
		return zero, errors.New("invalid local recovery selection")
	}
	a.mu.Lock()
	g, ok := a.localRecoveries[id]
	if !ok || !time.Now().Before(g.ExpiresAt) {
		delete(a.localRecoveries, id)
		a.mu.Unlock()
		return zero, errors.New("local recovery selection expired; choose the original folder again")
	}
	g.LinkedFolder, g.AutoMayShare = a.recoveryOverlapLocked(g.Folder)
	a.mu.Unlock()
	actual, e := syncplan.DirectoryIdentity(g.Folder)
	if e != nil || actual != g.RootIdentity {
		return zero, syncplan.ErrGrantReplaced
	}
	return g, nil
}
func (a *App) listLocalHistory(ctx context.Context, id, query, after string, limit int) (syncplan.HistoryPage, error) {
	a.syncGate.RLock()
	defer a.syncGate.RUnlock()
	g, e := a.localRecovery(id)
	if e != nil {
		return syncplan.HistoryPage{}, e
	}
	return syncplan.HistoryPathsBound(ctx, g.Folder, g.RootIdentity, query, after, limit)
}
func (a *App) listLocalVersions(ctx context.Context, id, path string) ([]syncplan.Version, error) {
	a.syncGate.RLock()
	defer a.syncGate.RUnlock()
	g, e := a.localRecovery(id)
	if e != nil {
		return nil, e
	}
	return syncplan.ListVersionsBound(ctx, g.Folder, g.RootIdentity, path)
}
func (a *App) restoreLocalVersion(ctx context.Context, id, path, version, target string, confirm bool) (syncplan.ApplyResult, error) {
	a.syncGate.Lock()
	defer a.syncGate.Unlock()
	g, e := a.localRecovery(id)
	if e != nil {
		return syncplan.ApplyResult{}, e
	}
	if g.AutoMayShare && !confirm {
		return syncplan.ApplyResult{}, errors.New("this original folder now overlaps a Safe automatic link; reselect and explicitly confirm that recovered files may later synchronize")
	}
	res, e := syncplan.RestoreVersionBound(ctx, g.Folder, g.RootIdentity, path, version, target, nil)
	if e == nil {
		a.forgetRecoveryIdle(g.Folder)
	}
	return res, e
}
func (a *App) repairLocalVersion(ctx context.Context, id, path, version string, confirm bool) error {
	a.syncGate.Lock()
	defer a.syncGate.Unlock()
	g, e := a.localRecovery(id)
	if e != nil {
		return e
	}
	if g.AutoMayShare && !confirm {
		return errors.New("this folder overlaps a Safe automatic link; turn Safe mode off before local repair or explicitly confirm linked recovery")
	}
	e = syncplan.RecoverInterruptedBound(ctx, g.Folder, g.RootIdentity, path, version)
	if e == nil {
		a.forgetRecoveryIdle(g.Folder)
	}
	return e
}
func (a *App) forgetLocalVersion(ctx context.Context, id, path, version string) error {
	a.syncGate.Lock()
	defer a.syncGate.Unlock()
	g, e := a.localRecovery(id)
	if e != nil {
		return e
	}
	return syncplan.ForgetVersionBound(ctx, g.Folder, g.RootIdentity, path, version)
}
func (a *App) forgetRecoveryIdle(root string) {
	a.mu.Lock()
	var ids []string
	for id, p := range a.disk.Profiles {
		if inside(root, p.Root) || inside(p.Root, root) {
			ids = append(ids, id)
		}
	}
	a.mu.Unlock()
	for _, id := range ids {
		a.idle.forget(id)
	}
}
