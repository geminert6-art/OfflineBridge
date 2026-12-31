package app

// Local folder selection, immutable peer linkage, cancellable leases, and version access.

import (
	"context"
	"errors"
	"offlinebridge/internal/syncplan"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

func (a *App) profileByName(peer, name string) (Profile, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, p := range a.disk.Profiles {
		if p.PeerID == peer && p.Enabled && p.Name == name {
			return p, true
		}
	}
	return Profile{}, false
}

func (a *App) getProfile(id string) (Profile, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	p, ok := a.disk.Profiles[id]
	return p, ok
}

func canonicalRoot(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", errors.New("select a directory")
	}
	// UI selects a specific absolute root. Never resolve a relative string
	// against the launcher working directory: that is not a reviewed folder.
	if !filepath.IsAbs(path) {
		return "", errors.New("select an absolute folder path")
	}
	root, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if filepath.VolumeName(root)+string(os.PathSeparator) == root || root == string(os.PathSeparator) {
		return "", errors.New("select a specific folder, not an entire disk")
	}
	if err := validateSelectedRoot(root, path); err != nil {
		return "", err
	}
	return root, nil
}

// All callers use this relation to *exclude* a protected overlap. If an
// existing directory cannot be identified, never treat it as outside.
func inside(root, path string) bool {
	root, err := directoryComparisonName(root)
	if err != nil {
		return true
	}
	path, err = directoryComparisonName(path)
	if err != nil {
		return true
	}
	r, err := filepath.Rel(root, path)
	return err == nil && r != ".." && !strings.HasPrefix(r, ".."+string(os.PathSeparator)) && !filepath.IsAbs(r)
}

func (a *App) addProfile(peer, name, root string, exclusions ...[]string) (Profile, error) {
	a.syncGate.Lock()
	defer a.syncGate.Unlock()
	if _, ok := a.id.Peer(peer); !ok {
		return Profile{}, errors.New("pair device first")
	}
	if !safeName(name) || len(name) > 80 {
		return Profile{}, errors.New("invalid shared folder name")
	}
	if len(exclusions) > 1 {
		return Profile{}, syncplan.ErrInvalidExclusions
	}
	var paths []string
	if len(exclusions) == 1 {
		var e error
		paths, e = syncplan.NormalizeExclusions(exclusions[0])
		if e != nil {
			return Profile{}, e
		}
	}
	filter, e := syncplan.CompileExclusions(paths)
	if e != nil {
		return Profile{}, e
	}
	if a.cfg.Platform == "android" {
		root = a.cfg.SyncRoot
		if root == "" {
			return Profile{}, errors.New("Android sync mirror not authorized")
		}
	}
	root, err := canonicalRoot(root)
	if err != nil {
		return Profile{}, err
	}
	// Never share app credentials/state, Inbox, staging or ancestor directory.
	if a.cfg.Platform != "android" && (inside(a.cfg.StateDir, root) || inside(root, a.cfg.StateDir)) {
		return Profile{}, errors.New("select a folder outside OfflineBridge application data")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.disk.Profiles) >= 64 {
		return Profile{}, errors.New("profile limit reached")
	}
	for _, p := range a.disk.Profiles {
		if p.PeerID == peer && strings.EqualFold(p.Name, name) {
			return Profile{}, errors.New("a profile with that name already exists for this device")
		}
		if a.cfg.Platform == "android" || inside(p.Root, root) || inside(root, p.Root) {
			return Profile{}, errors.New("sync folders may not overlap")
		}
	}
	rootID, err := syncplan.DirectoryIdentity(root)
	if err != nil {
		return Profile{}, err
	}
	p := Profile{ID: randomID(), PeerID: peer, Name: name, Root: root, RootIdentity: rootID, Enabled: true, AutoMode: "off", AutoEpoch: randomID(), Exclusions: paths, FilterDigest: filter.Digest()}
	a.disk.Profiles[p.ID] = p
	if err = a.saveLocked(); err != nil {
		delete(a.disk.Profiles, p.ID)
		return Profile{}, err
	}
	return p, nil
}

// Lock order: a.peerGate (peer handlers/revoke), a.syncGate, then a.mu.
// Never acquire the same RWMutex recursively, and never wait on peer HTTP
// while holding an exclusive local sync gate.
func (a *App) removeProfile(id string) error {
	reopenRequests := a.beginProfileClose(id, false)
	defer reopenRequests()
	release, e := a.drainSyncGrant(id)
	if e != nil {
		return e
	}
	defer release()
	a.syncGate.Lock()
	defer a.syncGate.Unlock()
	a.mu.Lock()
	p, ok := a.disk.Profiles[id]
	if !ok {
		a.mu.Unlock()
		return errors.New("profile not found")
	}
	jobs := map[string]diskJob{}
	incoming := []string{}
	delete(a.disk.Profiles, id)
	for jid, j := range a.disk.Jobs {
		if j.ProfileID != id || terminalJob(j.Status) {
			continue
		}
		jobs[jid] = j
		j.Status = "cancelled"
		j.Error = "Folder permission removed"
		j.UpdatedAt = time.Now()
		a.disk.Jobs[jid] = j
	}
	// Keep immutable offer->old-grant bindings as tombstones. Deleting them
	// would let an old sync offer masquerade as an ordinary file transfer.
	for oid, g := range a.disk.SyncOffers {
		if g == id {
			incoming = append(incoming, oid)
		}
	}
	if e := a.saveLocked(); e != nil {
		a.disk.Profiles[id] = p
		for jid, j := range jobs {
			a.disk.Jobs[jid] = j
		}
		a.mu.Unlock()
		return e
	}
	for jid := range jobs {
		if stop := a.running[jid]; stop != nil {
			stop()
		}
	}
	for k, v := range a.previews {
		if v.ProfileID == id {
			delete(a.previews, k)
		}
	}
	a.mu.Unlock()
	var obsoleteStages []string
	for _, j := range jobs {
		obsoleteStages = append(obsoleteStages, j.StageIDs...)
	}
	if len(obsoleteStages) > 0 {
		_, _, _ = a.discardUnusedStages(obsoleteStages)
	}
	if a.rx != nil {
		for _, oid := range incoming {
			if o, yes := a.rx.Get(oid); yes && (o.Status == "pending" || o.Status == "approved") {
				if a.rx.Cancel(oid) == nil {
					a.unpinCancelled(oid)
				}
			}
		}
	}
	a.idle.forget(id)
	a.checkpointRevisions.Delete(id)
	return nil
}

func terminalJob(status string) bool {
	return status == "cancelled" || status == "rejected" || status == "completed"
}

func (a *App) activeGrant(id string) (Profile, error) {
	p, ok := a.getProfile(id)
	if !ok || !p.Enabled || p.RootIdentity == "" {
		return Profile{}, errors.New("folder permission is inactive; select it again")
	}
	if _, e := profileFilter(p); e != nil {
		return Profile{}, e
	}
	if _, ok = a.id.Peer(p.PeerID); !ok {
		return Profile{}, errors.New("paired device revoked")
	}
	actual, e := syncplan.DirectoryIdentity(p.Root)
	if e != nil || actual != p.RootIdentity {
		return Profile{}, syncplan.ErrGrantReplaced
	}
	return p, nil
}

var errRemoteLineage = errors.New("remote folder grant changed; remove and recreate the matching folder links on both devices, then preview manually")

var errUnboundLineage = errors.New("this folder pair is not linked; preview manually once on either device before automatic sync")

// The share name is only a first-rendezvous label. Once manually linked,
// this immutable local grant cannot adopt a new same-named peer directory.
// Called under syncGate.RLock; serializing binders under mu prevents competing
// first comparisons from substituting different ancestries for the same grant.
func (a *App) bindLineage(p Profile, remoteID string, manual bool) (Profile, error) {
	if !validGrantWire(p.ID) || !validGrantWire(remoteID) {
		return Profile{}, errors.New("invalid immutable folder grant")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	live, ok := a.disk.Profiles[p.ID]
	if !ok || !live.Enabled || live.PeerID != p.PeerID || live.RootIdentity != p.RootIdentity || live.FilterDigest != p.FilterDigest {
		return Profile{}, errors.New("folder grant no longer active")
	}
	if _, e := profileFilter(live); e != nil {
		return Profile{}, e
	}
	if live.RemoteGrantID != "" {
		if live.RemoteGrantID != remoteID {
			return Profile{}, errRemoteLineage
		}
		return live, nil
	}
	if !manual {
		return Profile{}, errUnboundLineage
	}
	previous := live
	live.RemoteGrantID = remoteID
	a.disk.Profiles[p.ID] = live
	if e := a.saveLocked(); e != nil {
		a.disk.Profiles[p.ID] = previous
		return Profile{}, e
	}
	return live, nil
}

func validGrantWire(v string) bool {
	if len(v) != 32 {
		return false
	}
	for _, c := range v {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

// Network comparisons can span a local grant lock boundary to avoid
// cross-device lock inversions. A per-grant cancellable lease closes that
// boundary: removal blocks new leases, cancels old ones, and waits for every
// already-admitted operation to unwind before acknowledging removal.
type syncGrantLeases struct {
	closing bool
	n       int
	next    int
	cancels map[int]context.CancelFunc
	drained chan struct{}
}

var syncLeases struct {
	sync.Mutex
	byApp map[*App]map[string]*syncGrantLeases
}

func (a *App) beginSyncLease(parent context.Context, id string) (context.Context, func(), error) {
	if parent == nil {
		parent = context.Background()
	}
	syncLeases.Lock()
	defer syncLeases.Unlock()
	if syncLeases.byApp == nil {
		syncLeases.byApp = map[*App]map[string]*syncGrantLeases{}
	}
	m := syncLeases.byApp[a]
	if m == nil {
		m = map[string]*syncGrantLeases{}
		syncLeases.byApp[a] = m
	}
	v := m[id]
	if v == nil {
		v = &syncGrantLeases{cancels: map[int]context.CancelFunc{}}
		m[id] = v
	}
	if v.closing {
		return nil, nil, errors.New("folder permission is closing")
	}
	ctx, cancel := context.WithCancel(parent)
	v.next++
	k := v.next
	v.cancels[k] = cancel
	v.n++
	return ctx, func() {
		cancel()
		syncLeases.Lock()
		defer syncLeases.Unlock()
		delete(v.cancels, k)
		v.n--
		if v.n == 0 {
			if v.closing && v.drained != nil {
				close(v.drained)
				v.drained = nil
			}
			if !v.closing {
				delete(m, id)
				if len(m) == 0 {
					delete(syncLeases.byApp, a)
				}
			}
		}
	}, nil
}

func (a *App) drainSyncGrant(id string) (func(), error) {
	syncLeases.Lock()
	if syncLeases.byApp == nil {
		syncLeases.byApp = map[*App]map[string]*syncGrantLeases{}
	}
	m := syncLeases.byApp[a]
	if m == nil {
		m = map[string]*syncGrantLeases{}
		syncLeases.byApp[a] = m
	}
	v := m[id]
	if v == nil {
		v = &syncGrantLeases{cancels: map[int]context.CancelFunc{}}
		m[id] = v
	}
	if v.closing {
		syncLeases.Unlock()
		return nil, errors.New("folder permission is already closing")
	}
	v.closing = true
	var done chan struct{}
	if v.n > 0 {
		done = make(chan struct{})
		v.drained = done
	}
	for _, c := range v.cancels {
		c()
	}
	syncLeases.Unlock()
	if done != nil {
		<-done
	}
	return func() {
		syncLeases.Lock()
		defer syncLeases.Unlock()
		delete(m, id)
		if len(m) == 0 {
			delete(syncLeases.byApp, a)
		}
	}, nil
}

func (a *App) listProfileVersions(ctx context.Context, id, path string) ([]syncplan.Version, error) {
	a.syncGate.RLock()
	defer a.syncGate.RUnlock()
	p, e := a.activeGrant(id)
	if e != nil {
		return nil, e
	}
	return syncplan.ListVersionsBound(ctx, p.Root, p.RootIdentity, path)
}

func (a *App) restoreProfileVersion(ctx context.Context, id, path, version, target string) (syncplan.ApplyResult, error) {
	a.syncGate.RLock()
	defer a.syncGate.RUnlock()
	p, e := a.activeGrant(id)
	if e != nil {
		return syncplan.ApplyResult{}, e
	}
	defer a.idle.forget(id)
	return syncplan.RestoreVersionBound(ctx, p.Root, p.RootIdentity, path, version, target, nil)
}

func (a *App) recoverProfileVersion(ctx context.Context, id, path, version string) error {
	a.syncGate.RLock()
	defer a.syncGate.RUnlock()
	p, e := a.activeGrant(id)
	if e != nil {
		return e
	}
	defer a.idle.forget(id)
	return syncplan.RecoverInterruptedBound(ctx, p.Root, p.RootIdentity, path, version)
}

func (a *App) forgetProfileVersion(ctx context.Context, id, path, version string) error {
	a.syncGate.RLock()
	defer a.syncGate.RUnlock()
	p, e := a.activeGrant(id)
	if e != nil {
		return e
	}
	return syncplan.ForgetVersionBound(ctx, p.Root, p.RootIdentity, path, version)
}

// listProfileHistory is a local authenticated UI action only. The peer wire
// has no history-enumeration route, and persisted private version names are
// never part of an outgoing manifest.
func (a *App) listProfileHistory(ctx context.Context, id, query, after string, limit int) (syncplan.HistoryPage, error) {
	a.syncGate.RLock()
	defer a.syncGate.RUnlock()
	p, e := a.activeGrant(id)
	if e != nil {
		return syncplan.HistoryPage{}, e
	}
	lease, finish, e := a.beginSyncLease(ctx, id)
	if e != nil {
		return syncplan.HistoryPage{}, e
	}
	defer finish()
	return syncplan.HistoryPathsBound(lease, p.Root, p.RootIdentity, query, after, limit)
}
