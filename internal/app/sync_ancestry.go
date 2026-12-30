package app

// Private two-grant common checkpoints and per-file sender/receiver ancestry fences.

import (
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"io/fs"
	"maps"
	"offlinebridge/internal/syncplan"
	"offlinebridge/internal/transfer"
	"os"
	"path/filepath"
	"sync"
)

func (a *App) checkpointPath(p Profile) (string, error) {
	if !validGrantWire(p.ID) || !validGrantWire(p.RemoteGrantID) {
		return "", errUnboundLineage
	}
	return filepath.Join(a.cfg.StateDir, "checkpoints", p.ID, p.RemoteGrantID+".json"), nil
}

func (a *App) baseline(p Profile) (syncplan.Snapshot, error) {
	name, e := a.checkpointPath(p)
	if e != nil {
		return nil, e
	}
	base, e := syncplan.LoadCheckpoint(name)
	if e != nil {
		return nil, e
	}
	if e = profileValidSnapshot(p, base); e != nil {
		return nil, errors.New("invalid or excluded path in shared folder history; recreate this link")
	}
	return base, nil
}

// Only the app's own atomic checkpoint writes advance this in-memory
// generation. It never authorizes a plan: the actual validated checkpoint
// fingerprint is pinned as well. A generation detects A->B->A while an
// earlier comparison waits for the other device. Restart has no old leases.
type checkpointWitness struct {
	Local, Remote, Digest, FilterDigest string
	Generation                          uint64
}

var errCheckpointAdvanced = errors.New("shared folder history changed during comparison; preview again")

func (a *App) checkpointGeneration(id string) uint64 {
	v, ok := a.checkpointRevisions.Load(id)
	if !ok {
		return 0
	}
	return v.(uint64)
}
func (a *App) captureCheckpoint(p Profile, remoteID string) (checkpointWitness, error) {
	var w checkpointWitness
	if !validGrantWire(p.ID) || remoteID != "" && !validGrantWire(remoteID) || p.RemoteGrantID != "" && remoteID != p.RemoteGrantID {
		return w, errRemoteLineage
	}
	lock := shareLock(a.cfg.StateDir + "#" + p.ID)
	lock.Lock()
	defer lock.Unlock()
	base := syncplan.Snapshot{} // a first, as-yet-unlinked grant has a known empty prior history
	var e error
	if remoteID != "" {
		p.RemoteGrantID = remoteID
		base, e = a.baseline(p)
		if e != nil {
			return w, e
		}
	}
	digest, e := syncplan.Fingerprint(base)
	if e != nil {
		return w, e
	}
	return checkpointWitness{Local: p.ID, Remote: remoteID, Digest: digest, FilterDigest: p.FilterDigest, Generation: a.checkpointGeneration(p.ID)}, nil
}
func (a *App) saveBaseline(p Profile, b syncplan.Snapshot) error {
	lock := shareLock(a.cfg.StateDir + "#" + p.ID)
	lock.Lock()
	defer lock.Unlock()
	return a.saveBaselineLocked(p, b)
}
func (a *App) saveBaselineLocked(p Profile, b syncplan.Snapshot) error {
	if e := profileValidSnapshot(p, b); e != nil {
		return e
	}
	name, e := a.checkpointPath(p)
	if e != nil {
		return e
	}
	if e = syncplan.SaveCheckpoint(name, b); e != nil {
		return e
	}
	a.checkpointRevisions.Store(p.ID, a.checkpointGeneration(p.ID)+1)
	// A comparison that changed common ancestry invalidates old negative
	// hints and outstanding automatic sessions. A legitimate later session
	// must be derived from an independently verified, current full plan.
	a.idle.forget(p.ID)
	a.autoMu.Lock()
	for key, s := range a.autoSessions {
		if s.ProfileID == p.ID {
			delete(a.autoSessions, key)
		}
	}
	a.autoMu.Unlock()
	return nil
}

var shareCheckpointStripes [64]sync.Mutex

func shareLock(key string) *sync.Mutex {
	h := fnv.New32a()
	_, _ = io.WriteString(h, key)
	return &shareCheckpointStripes[h.Sum32()%64]
}

// Compatibility helper used by direct synchronous tests/workflows. All
// network comparisons take their witness *before* either local scan begins.
func (a *App) reconcile(p Profile, local, remote syncplan.Snapshot) (syncplan.Snapshot, error) {
	w, e := a.captureCheckpoint(p, p.RemoteGrantID)
	if e != nil {
		return nil, e
	}
	common, _, e := a.reconcileFrom(p, local, remote, w, nil)
	return common, e
}
func (a *App) reconcileFrom(p Profile, local, remote syncplan.Snapshot, w checkpointWitness, after func(syncplan.Snapshot) error) (syncplan.Snapshot, uint64, error) {
	lock := shareLock(a.cfg.StateDir + "#" + p.ID)
	lock.Lock()
	defer lock.Unlock()
	if w.FilterDigest != p.FilterDigest || w.Local != p.ID || w.Remote != "" && w.Remote != p.RemoteGrantID || w.Generation != a.checkpointGeneration(p.ID) {
		return nil, 0, errCheckpointAdvanced
	}
	base, e := a.baseline(p)
	if e != nil {
		return nil, 0, e
	}
	digest, e := syncplan.Fingerprint(base)
	if e != nil {
		return nil, 0, e
	}
	if digest != w.Digest {
		return nil, 0, errCheckpointAdvanced
	}
	if e := profileValidSnapshot(p, local); e != nil {
		return nil, 0, e
	}
	if e := profileValidSnapshot(p, remote); e != nil {
		return nil, 0, e
	}
	common, e := syncplan.Common(base, local, remote)
	if e != nil {
		return nil, 0, e
	}
	// Equal verified snapshots should neither rewrite an idle checkpoint
	// nor rotate its generation. A stale response cannot replace a newer one.
	if !maps.Equal(base, common) {
		if e = a.saveBaselineLocked(p, common); e != nil {
			return nil, 0, e
		}
	}
	if after != nil {
		if e = after(common); e != nil {
			return nil, 0, e
		}
	}
	return common, a.checkpointGeneration(p.ID), nil
}

// Keep the local handoff from verified comparison to new ephemeral session
// atomic relative to subsequent checkpoint advances.
func (a *App) withPreviewRevision(p Profile, v syncPreview, f func() error) error {
	lock := shareLock(a.cfg.StateDir + "#" + p.ID)
	lock.Lock()
	defer lock.Unlock()
	if !v.RevisionBound || v.ProfileID != p.ID || v.RemoteGrant != p.RemoteGrantID || v.FilterDigest != p.FilterDigest || v.BaseRevision != a.checkpointGeneration(p.ID) {
		return errCheckpointAdvanced
	}
	return f()
}

func (a *App) readBaseline(p Profile) (syncplan.Snapshot, error) {
	lock := shareLock(a.cfg.StateDir + "#" + p.ID)
	lock.Lock()
	defer lock.Unlock()
	return a.baseline(p)
}

// Capture nullable per-file common ancestors at the time an immutable sender
// job is assembled. A nil map or a missing key is not a proof of absence.
func (a *App) senderAncestors(p Profile, files []syncplan.File) (map[string]*syncplan.File, error) {
	if len(files) < 1 || len(files) > transfer.MaxFiles {
		return nil, errors.New("invalid sync ancestry selection")
	}
	filter, e := profileFilter(p)
	if e != nil {
		return nil, e
	}
	for _, f := range files {
		if e = filter.CheckPaths(f.Path); e != nil {
			return nil, e
		}
	}
	b, e := a.readBaseline(p)
	if e != nil {
		return nil, e
	}
	out := make(map[string]*syncplan.File, len(files))
	for _, f := range files {
		if _, dup := out[f.Path]; dup {
			return nil, errors.New("duplicate ancestor path")
		}
		out[f.Path] = getFile(b, f.Path)
	}
	return out, nil
}

func (a *App) captureOfferAncestors(p Profile, files []transfer.File, sender map[string]*syncplan.File) (map[string]SyncAncestorPair, error) {
	if len(files) < 1 || len(files) > transfer.MaxFiles || sender == nil || len(sender) != len(files) {
		return nil, errors.New("every sync path needs an explicit common ancestor or null")
	}
	filter, e := profileFilter(p)
	if e != nil {
		return nil, e
	}
	present := syncplan.Snapshot{}
	seen := map[string]bool{}
	for _, f := range files {
		v, ok := sender[f.Path]
		if !ok || seen[f.Path] || filter.CheckPaths(f.Path) != nil {
			return nil, errors.New("invalid sync ancestor selection")
		}
		seen[f.Path] = true
		if v != nil {
			if v.Path != f.Path {
				return nil, errors.New("sync ancestor path mismatch")
			}
			present[v.Path] = *v
		}
	}
	if e := syncplan.Validate(present); e != nil {
		return nil, e
	}
	b, e := a.readBaseline(p)
	if e != nil {
		return nil, e
	}
	out := make(map[string]SyncAncestorPair, len(files))
	for _, f := range files {
		var remote *syncplan.File
		if v := sender[f.Path]; v != nil {
			cp := *v
			remote = &cp
		}
		out[f.Path] = SyncAncestorPair{Sender: remote, Receiver: getFile(b, f.Path)}
	}
	return out, nil
}

func equalAncestors(x, y map[string]*syncplan.File) bool {
	if x == nil || y == nil || len(x) != len(y) {
		return false
	}
	for k, a := range x {
		b, ok := y[k]
		if !ok || !fileEqual(a, b) || a != nil && a.Path != b.Path {
			return false
		}
	}
	return true
}

func (a *App) offerAncestors(id string) map[string]SyncAncestorPair {
	a.mu.Lock()
	defer a.mu.Unlock()
	// Per-offer values are immutable once the receiver records admission.
	return a.disk.SyncAncestors[id]
}

func matchesAncestor(prior *syncplan.File, pair SyncAncestorPair, proven bool) bool {
	return proven && fileEqual(prior, pair.Sender) && fileEqual(prior, pair.Receiver)
}

// Ordinary (non-override) primary writes must continue to match both devices'
// captured common ancestry. Cache only while the app-private, atomically
// replaced checkpoint inode/version remains unchanged. A full folder's JSON
// must not be re-read for each file when applying a 512-file batch.
type commitLineage struct {
	app      *App
	profile  Profile
	pairs    map[string]SyncAncestorPair
	cached   syncplan.Snapshot
	revision uint64
	stat     os.FileInfo
	have     bool
}

func (g *commitLineage) check(t incomingAction) error {
	done, e := g.acquire(t, nil)
	if e != nil {
		return e
	}
	done()
	return nil
}

// acquire keeps the share lock through the actual short native capture or
// no-replace publication. A compare cannot advance ancestry between the last
// check and the syscall. Explicitly confirmed, hash-matched conflict overrides
// are independent local decisions: they do not obtain generic ancestry rights.
func (g *commitLineage) acquire(t incomingAction, consent func() error) (func(), error) {
	if t.Kind != "add" && t.Kind != "replace" {
		if consent != nil {
			if e := consent(); e != nil {
				return nil, e
			}
		}
		return func() {}, nil
	}
	name, e := g.app.checkpointPath(g.profile)
	if e != nil {
		return nil, e
	}
	lock := shareLock(g.app.cfg.StateDir + "#" + g.profile.ID)
	lock.Lock()
	if consent != nil {
		if e = consent(); e != nil {
			lock.Unlock()
			return nil, e
		}
	}
	if e = g.checkLocked(t, name); e != nil {
		lock.Unlock()
		return nil, e
	}
	return lock.Unlock, nil
}
func (g *commitLineage) checkLocked(t incomingAction, name string) error {
	st, e := os.Lstat(name)
	if errors.Is(e, fs.ErrNotExist) {
		st = nil
	} else if e != nil {
		return e
	}
	revision := g.app.checkpointGeneration(g.profile.ID)
	same := g.have && g.revision == revision && (st == nil && g.stat == nil || st != nil && g.stat != nil && os.SameFile(st, g.stat) && st.Size() == g.stat.Size() && st.ModTime().Equal(g.stat.ModTime()))
	if !same {
		g.cached, e = g.app.baseline(g.profile)
		if e != nil {
			return e
		}
		g.revision = revision
		g.stat = st
		g.have = true
	}
	pair, ok := g.pairs[t.Original]
	if !matchesAncestor(getFile(g.cached, t.Original), pair, ok) {
		return fmt.Errorf("%s was offered under a different common version; review the incoming copy again", t.Original)
	}
	return nil
}
