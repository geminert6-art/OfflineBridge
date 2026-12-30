package app

// Bounded manual and automatic preview orchestration and ephemeral local state.

import (
	"context"
	"errors"
	"offlinebridge/internal/syncplan"
	"sync"
	"time"
)

// Admit a bounded number of potentially expensive authorized peer indexing
// operations. Each successful call returns a release function. No peer gets
// an unbounded number of concurrent full-folder disk reads.
var scanAdmissions struct {
	sync.Mutex
	active map[*App]map[string]int
}

func (a *App) admitIndex(profileID string) (func(), bool) {
	scanAdmissions.Lock()
	defer scanAdmissions.Unlock()
	if scanAdmissions.active == nil {
		scanAdmissions.active = map[*App]map[string]int{}
	}
	m := scanAdmissions.active[a]
	if m == nil {
		m = map[string]int{}
		scanAdmissions.active[a] = m
	}
	n := 0
	for _, v := range m {
		n += v
	}
	if m[profileID] >= 1 || n >= 3 {
		return nil, false
	}
	m[profileID]++
	return func() {
		scanAdmissions.Lock()
		defer scanAdmissions.Unlock()
		m[profileID]--
		if m[profileID] == 0 {
			delete(m, profileID)
		}
		if len(m) == 0 {
			delete(scanAdmissions.active, a)
		}
	}, true
}

func (a *App) previewSync(id string) (syncPreview, error) {
	ctx, stop := context.WithTimeout(a.opContext(), 5*time.Minute)
	defer stop()
	v, _, e := a.compareProfile(ctx, id, nil)
	if e != nil {
		return syncPreview{}, e
	}
	// The returned view contains all visible decisions. The in-memory authority
	// only retains fingerprints and grant identities, never three full trees per
	// refresh. Apply must validate and regenerate precisely this preview.
	compact := v
	compact.LocalDigest, e = syncplan.Fingerprint(v.Local)
	if e != nil {
		return syncPreview{}, e
	}
	compact.RemoteDigest, e = syncplan.Fingerprint(v.Remote)
	if e != nil {
		return syncPreview{}, e
	}
	compact.BaseDigest, e = syncplan.Fingerprint(v.Base)
	if e != nil {
		return syncPreview{}, e
	}
	compact.Local = nil
	compact.Remote = nil
	compact.Base = nil
	compact.Actions = nil
	a.mu.Lock()
	a.storePreviewLocked(compact)
	a.mu.Unlock()
	return v, nil
}

// previewAuto creates no manual Apply capability. Only the issuer of the
// mutually agreed, short-lived session can continue with automatic sends.
func (a *App) previewAuto(ctx context.Context, p Profile) (syncPreview, AutoCompareAnswer, error) {
	return a.previewBackground(ctx, p, true)
}

func (a *App) previewBackground(ctx context.Context, p Profile, wantSafe bool) (syncPreview, AutoCompareAnswer, error) {
	if ctx == nil {
		return syncPreview{}, AutoCompareAnswer{}, errors.New("missing sync context")
	}
	v, remote, e := a.compareProfile(ctx, p.ID, &p, wantSafe)
	if e != nil {
		return syncPreview{}, AutoCompareAnswer{}, e
	}
	if remote == nil {
		return syncPreview{}, AutoCompareAnswer{}, errors.New("peer does not advertise automatic folder sync")
	}
	return v, *remote, nil
}

func (a *App) compareProfile(ctx context.Context, id string, requested *Profile, wantSafe ...bool) (syncPreview, *AutoCompareAnswer, error) {
	return a.compareProfileObserved(ctx, id, requested, nil, wantSafe...)
}
func (a *App) compareProfileObserved(ctx context.Context, id string, requested *Profile, observe func(string), wantSafe ...bool) (syncPreview, *AutoCompareAnswer, error) {
	lease, finish, e := a.beginSyncLease(ctx, id)
	if e != nil {
		return syncPreview{}, nil, e
	}
	defer finish()
	// Local scanning and remote API I/O do not share the same held RWMutex.
	// Revocation cancels the lease during either phase, including network reads.
	a.syncGate.RLock()
	p, e := a.activeGrant(id)
	if e == nil && requested == nil {
		a.idle.forget(id)
	}
	var opt compareOptions
	if e == nil && requested != nil && !validGrantWire(p.RemoteGrantID) {
		e = errUnboundLineage
	}
	if e == nil && requested != nil && (p.ID != requested.ID || p.RootIdentity != requested.RootIdentity || p.PeerID != requested.PeerID || p.AutoMode != requested.AutoMode || p.AutoEpoch != requested.AutoEpoch || modeOf(p) == "off" || !validGrantWire(p.AutoEpoch)) {
		e = errors.New("automatic folder permission changed")
	}
	a.syncGate.RUnlock()
	if e != nil {
		return syncPreview{}, nil, e
	}
	// Negotiate metadata consent using only the already linked opaque grant IDs
	// before any content scan or transmission of directory names or hashes.
	wantGrant := p.RemoteGrantID
	if requested != nil {
		proof, er := a.remoteBackground(lease, p)
		if er != nil {
			return syncPreview{}, nil, er
		}
		opt.Background = true
		opt.TargetEpoch = proof.Epoch
		if len(wantSafe) == 1 && wantSafe[0] && modeOf(p) == "safe" && proof.Mode == "safe" {
			opt.Auto = &AutoCompareRequest{SourceGrantID: p.ID, SourceEpoch: p.AutoEpoch}
		}
	} else {
		proof, er := a.remotePolicy(lease, p)
		if er != nil {
			return syncPreview{}, nil, er
		}
		wantGrant = proof.GrantID
	}
	a.syncGate.RLock()
	check, er := a.activeGrant(id)
	if er == nil && (check.FilterDigest != p.FilterDigest || check.RemoteGrantID != "" && check.RemoteGrantID != wantGrant) {
		er = errRemoteLineage
	}
	if er == nil && requested != nil && (check.AutoEpoch != p.AutoEpoch || check.AutoMode != p.AutoMode) {
		er = errors.New("automatic folder permission changed")
	}
	var local syncplan.Snapshot
	var witness checkpointWitness
	if er == nil {
		witness, er = a.captureCheckpoint(p, wantGrant)
	}
	if er == nil {
		end, ok := a.admitIndex(id)
		if !ok {
			er = errors.New("folder is already indexing")
		} else {
			local, er = scanGranted(lease, p)
			end()
		}
	}
	a.syncGate.RUnlock()
	if er != nil {
		return syncPreview{}, nil, er
	}
	remote, e := a.remoteCompare(lease, p, local, wantGrant, opt)
	if e != nil {
		return syncPreview{}, nil, e
	}
	if observe != nil {
		observe("after-remote-answer")
	}
	a.syncGate.RLock()
	defer a.syncGate.RUnlock()
	live, e := a.activeGrant(id)
	if e != nil {
		return syncPreview{}, nil, e
	}
	if requested != nil && (live.AutoMode != p.AutoMode || live.AutoEpoch != p.AutoEpoch) {
		return syncPreview{}, nil, errors.New("automatic folder permission changed during preview")
	}
	if e = lease.Err(); e != nil {
		return syncPreview{}, nil, e
	}
	if live.RemoteGrantID == "" {
		if _, e = syncplan.Plan(nil, local, remote.Files); e != nil {
			return syncPreview{}, nil, e
		}
	}
	p, e = a.bindLineage(live, remote.GrantID, requested == nil)
	if e != nil {
		return syncPreview{}, nil, e
	}
	base, revision, e := a.reconcileFrom(p, local, remote.Files, witness, nil)
	if e != nil {
		return syncPreview{}, nil, e
	}
	actions, e := syncplan.Plan(base, local, remote.Files)
	if e != nil {
		return syncPreview{}, nil, e
	}
	return syncPreview{ID: randomID(), ProfileID: id, BaseRevision: revision, RevisionBound: true, Actions: actions, Local: local, Remote: remote.Files, Base: base, RemoteGrant: remote.GrantID, FilterDigest: p.FilterDigest, Expiry: time.Now().Add(10 * time.Minute)}, remote.Auto, nil
}

func (a *App) prunePreviewsLocked() {
	now := time.Now()
	for k, v := range a.previews {
		if now.After(v.Expiry) {
			delete(a.previews, k)
		}
	}
}

// One latest preview per profile+offer; cap retained review decisions as well
// as entry count. Eviction is safe: the user simply refreshes the preview.
func (a *App) storePreviewLocked(v syncPreview) {
	a.prunePreviewsLocked()
	if a.previews == nil {
		a.previews = make(map[string]syncPreview)
	}
	for k, prior := range a.previews {
		if prior.ProfileID == v.ProfileID && prior.OfferID == v.OfferID {
			delete(a.previews, k)
		}
	}
	for {
		total := len(v.Incoming)
		oldest := ""
		var first time.Time
		for k, prior := range a.previews {
			total += len(prior.Incoming)
			if oldest == "" || prior.Expiry.Before(first) || prior.Expiry.Equal(first) && k < oldest {
				oldest = k
				first = prior.Expiry
			}
		}
		if oldest == "" || len(a.previews) < 48 && total <= 2048 {
			break
		}
		delete(a.previews, oldest)
	}
	a.previews[v.ID] = v
}

func (a *App) consumePreview(id, profileID string) (syncPreview, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.prunePreviewsLocked()
	p, ok := a.previews[id]
	if !ok || p.ProfileID != profileID {
		return syncPreview{}, errors.New("preview expired, refresh")
	}
	delete(a.previews, id)
	return p, nil
}
