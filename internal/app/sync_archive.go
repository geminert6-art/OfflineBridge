package app

import (
	"context"
	"errors"
	"net/http"
	"time"

	"offlinebridge/internal/syncplan"
)

type presenceWire struct {
	FilterDigest  string `json:"filterDigest,omitempty"`
	Name          string `json:"name"`
	GrantID       string `json:"grantId"`
	SourceGrantID string `json:"sourceGrantId"`
	Path          string `json:"path"`
}
type presenceAnswer struct {
	FilterDigest string `json:"filterDigest,omitempty"`
	GrantID      string `json:"grantId"`
	Present      *bool  `json:"present"`
}

// No private history enumeration, data bytes, digests, mtime or user-supplied
// filesystem roots are accepted or returned by this paired point lookup.
func (a *App) handleSyncPresence(w http.ResponseWriter, r *http.Request, peerID string) {
	var in presenceWire
	if e := readJSON(w, r, &in); e != nil {
		fail(w, 400, e)
		return
	}
	if !validGrantWire(in.GrantID) || !validGrantWire(in.SourceGrantID) || syncplan.ValidatePath(in.Path) != nil {
		fail(w, 400, errors.New("invalid folder link or path"))
		return
	}
	p, ok := a.getProfile(in.GrantID)
	if !ok || !p.Enabled || p.PeerID != peerID || p.Name != in.Name || p.RemoteGrantID != in.SourceGrantID {
		fail(w, 403, errRemoteLineage)
		return
	}
	if e := profileMatchesFilter(p, in.FilterDigest); e != nil {
		fail(w, 403, e)
		return
	}
	if e := profileAllowsSyncPaths(p, in.Path); e != nil {
		fail(w, 403, e)
		return
	}
	ctx, done, ok := a.beginProfileRequest(p.ID, false, w, r)
	if !ok {
		fail(w, 409, errors.New("folder permission is closing or busy"))
		return
	}
	defer done()
	a.syncGate.RLock()
	defer a.syncGate.RUnlock()
	now, e := a.activeGrant(p.ID)
	if e != nil || now.RemoteGrantID != in.SourceGrantID || now.FilterDigest != p.FilterDigest {
		fail(w, 409, errors.New("folder permission changed"))
		return
	}
	lease, finish, e := a.beginSyncLease(ctx, p.ID)
	if e != nil {
		fail(w, 409, e)
		return
	}
	defer finish()
	present, e := syncplan.ExistsBound(lease, p.Root, p.RootIdentity, in.Path)
	if e != nil {
		fail(w, 409, errors.New("path presence could not be safely verified"))
		return
	}
	writeJSON(w, 200, presenceAnswer{GrantID: p.ID, Present: &present, FilterDigest: p.FilterDigest})
}

func (a *App) requireRemoteAbsent(ctx context.Context, p Profile, path string) error {
	if e := profileAllowsSyncPaths(p, path); e != nil {
		return e
	}
	timeout, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()
	a.mu.Lock()
	addr := a.disk.Addresses[p.PeerID]
	a.mu.Unlock()
	c := a.peerClient(p.PeerID)
	defer c.CloseIdleConnections()
	var ans presenceAnswer
	if e := peerJSON(timeout, c, addr, "POST", "/v1/sync/presence", presenceWire{Name: p.Name, GrantID: p.RemoteGrantID, SourceGrantID: p.ID, Path: path, FilterDigest: p.FilterDigest}, &ans); e != nil {
		return e
	}
	if ans.GrantID != p.RemoteGrantID || ans.Present == nil || ans.FilterDigest != p.FilterDigest {
		return errors.New("peer did not confirm current exact path presence")
	}
	if *ans.Present {
		return errors.New("file is present again on the other device; retained local copy, preview again")
	}
	return nil
}

// archiveLocal is a separately confirmed, one-path-only operation. Apply
// changes never calls this method; neither do remote endpoints or background
// sync. The caller holds a short-lived consent to the *selected original*,
// not a blanket delete/overwrite permission.
func (a *App) archiveLocal(id, planID, path string, confirm bool) (syncplan.ArchiveResult, error) {
	empty := syncplan.ArchiveResult{}
	if !confirm {
		return empty, errors.New("confirm archiving this local copy to version history")
	}
	if e := syncplan.ValidatePath(path); e != nil {
		return empty, e
	}
	policy, ok := a.getProfile(id)
	if !ok {
		return empty, errRemoteLineage
	}
	if e := profileAllowsSyncPaths(policy, path); e != nil {
		return empty, e
	}
	v, e := a.consumePreview(planID, id)
	if e != nil {
		return empty, e
	}
	if v.OfferID != "" {
		return empty, errors.New("archive requires a reviewed folder comparison")
	}
	ctx, stop := context.WithTimeout(a.opContext(), 5*time.Minute)
	defer stop()
	lease, finish, e := a.beginSyncLease(ctx, id)
	if e != nil {
		return empty, e
	}
	defer finish()
	p, remote, actions, e := a.revalidateManualPlan(lease, id, v)
	if e != nil {
		return empty, e
	}
	var match *syncplan.File
	for _, act := range actions {
		if act.Path == path && act.Kind == syncplan.KindReviewDelete && act.To == syncplan.Local && act.Remote == nil && act.Local != nil && act.Before != nil && *act.Local == *act.Before {
			copy := *act.Local
			match = &copy
			break
		}
	}
	if match == nil {
		return empty, errors.New("only an unchanged local copy missing on the paired device can be archived")
	}
	a.syncGate.RLock()
	defer a.syncGate.RUnlock()
	current, e := a.activeGrant(id)
	if e != nil {
		return empty, e
	}
	if current.RemoteGrantID != remote.GrantID || current.RootIdentity != p.RootIdentity || current.PeerID != p.PeerID || current.FilterDigest != p.FilterDigest {
		return empty, errRemoteLineage
	}
	defer a.idle.forget(p.ID)
	return syncplan.ArchiveFenced(lease, p.Root, p.RootIdentity, *match, func() error {
		// Network calls and a long freeze never hold the checkpoint lock.
		if e := lease.Err(); e != nil {
			return e
		}
		return a.requireRemoteAbsent(lease, p, path)
	}, func() (func(), error) {
		lock := shareLock(a.cfg.StateDir + "#" + p.ID)
		lock.Lock()
		denied := func(e error) (func(), error) { lock.Unlock(); return nil, e }
		if e := lease.Err(); e != nil {
			return denied(e)
		}
		live, e := a.activeGrant(id)
		if e != nil {
			return denied(e)
		}
		if live.RemoteGrantID != p.RemoteGrantID || live.FilterDigest != p.FilterDigest {
			return denied(errRemoteLineage)
		}
		if !v.RevisionBound || v.BaseRevision != a.checkpointGeneration(p.ID) {
			return denied(errCheckpointAdvanced)
		}
		baseline, e := a.baseline(live)
		if e != nil {
			return denied(e)
		}
		if before, ok := baseline[path]; !ok || before != *match {
			return denied(errors.New("shared file history changed during archive; retained local copy"))
		}
		return lock.Unlock, nil
	})
}
