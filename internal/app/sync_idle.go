package app

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"
)

// Negative hints are deliberately memory-only and never represent a
// content baseline, a transfer permission, or a completed file operation.
type syncIdleState struct {
	sync.Mutex
	pairs  map[string]idlePairStamp
	tokens map[string]idleToken
}
type idlePairStamp struct {
	Revision                                                                                          uint64
	Grant, RemoteGrant, Root, LocalEpoch, RemoteEpoch, LocalMode, RemoteMode, LocalStamp, RemoteToken string
	VerifiedAt                                                                                        time.Time
}
type idleToken struct {
	Revision                                            uint64
	SourceGrant, SourceEpoch, Epoch, Root, Stamp, Token string
}
type idleEvidence struct {
	LastVerified time.Time
	FullDue      time.Time
}
type idleWire struct {
	FilterDigest  string `json:"filterDigest,omitempty"`
	Name          string `json:"name"`
	GrantID       string `json:"grantId"`
	SourceGrantID string `json:"sourceGrantId"`
	SourceEpoch   string `json:"sourceEpoch"`
	TargetEpoch   string `json:"targetEpoch"`
}
type idleReply struct {
	FilterDigest string `json:"filterDigest,omitempty"`
	GrantID      string `json:"grantId"`
	Epoch        string `json:"epoch"`
	Token        string `json:"token"`
}

func (s *syncIdleState) forget(id string) {
	s.Lock()
	delete(s.pairs, id)
	delete(s.tokens, id)
	s.Unlock()
}
func (s *syncIdleState) invalidatePair(id string) { s.Lock(); delete(s.pairs, id); s.Unlock() }

func idleFullInterval(platform string) time.Duration {
	if mobileSandbox(platform) {
		return 30 * time.Minute
	}
	return 15 * time.Minute
}
func (a *App) rememberedIdle(k idlePairStamp, now time.Time) *idleEvidence {
	a.idle.Lock()
	old, ok := a.idle.pairs[k.Grant]
	a.idle.Unlock()
	if !ok {
		return nil
	}
	verified := old.VerifiedAt
	old.VerifiedAt = time.Time{}
	k.VerifiedAt = time.Time{}
	due := verified.Add(idleFullInterval(a.cfg.Platform))
	if old != k || verified.IsZero() || now.Before(verified) || !now.Before(due) {
		return nil
	}
	return &idleEvidence{LastVerified: verified, FullDue: due}
}
func (a *App) rememberIdle(s idlePairStamp, at time.Time) {
	lock := shareLock(a.cfg.StateDir + "#" + s.Grant)
	lock.Lock()
	defer lock.Unlock()
	if s.Revision != a.checkpointGeneration(s.Grant) {
		return
	}
	s.VerifiedAt = at
	a.idle.Lock()
	defer a.idle.Unlock()
	if a.idle.pairs == nil {
		a.idle.pairs = map[string]idlePairStamp{}
	}
	if _, ok := a.idle.pairs[s.Grant]; !ok && len(a.idle.pairs) >= 64 {
		clear(a.idle.pairs)
	}
	a.idle.pairs[s.Grant] = s
}

// Reply with an opaque random token, NOT the metadata fingerprint itself.
// It may be reused only for the same peer grant, epochs, root and unchanged
// local metadata within this running app. Restart/regrant rotates the token.
func (a *App) remoteIdleToken(p Profile, sourceEpoch, stamp string) string {
	lock := shareLock(a.cfg.StateDir + "#" + p.ID)
	lock.Lock()
	defer lock.Unlock()
	a.idle.Lock()
	defer a.idle.Unlock()
	if a.idle.tokens == nil {
		a.idle.tokens = map[string]idleToken{}
	}
	want := idleToken{Revision: a.checkpointGeneration(p.ID), SourceGrant: p.RemoteGrantID, SourceEpoch: sourceEpoch, Epoch: p.AutoEpoch, Root: p.RootIdentity, Stamp: stamp}
	old, ok := a.idle.tokens[p.ID]
	token := old.Token
	old.Token = ""
	if ok && old == want && validGrantWire(token) {
		return token
	}
	if !ok && len(a.idle.tokens) >= 64 {
		clear(a.idle.tokens)
	}
	want.Token = randomID()
	a.idle.tokens[p.ID] = want
	return want.Token
}
func (a *App) handleSyncIdle(w http.ResponseWriter, r *http.Request, peerID string) {
	r.Body = http.MaxBytesReader(w, r.Body, 2<<10)
	var in idleWire
	if e := readJSON(w, r, &in); e != nil {
		fail(w, 400, e)
		return
	}
	if !validGrantWire(in.GrantID) || !validGrantWire(in.SourceGrantID) || !validGrantWire(in.SourceEpoch) || !validGrantWire(in.TargetEpoch) {
		fail(w, 400, errors.New("invalid metadata permission"))
		return
	}
	p, ok := a.getProfile(in.GrantID)
	if !ok || p.Name != in.Name || p.PeerID != peerID || p.RemoteGrantID != in.SourceGrantID {
		fail(w, 403, errRemoteLineage)
		return
	}
	ctx, done, ok := a.beginProfileRequest(p.ID, true, w, r)
	if !ok {
		fail(w, 409, errors.New("folder permission is closing or busy"))
		return
	}
	defer done()
	a.syncGate.RLock()
	defer a.syncGate.RUnlock()
	// Refuse Off/stale permission before disk indexing, rather than reading
	// a folder to decide if the peer is allowed to know about a change.
	p, ok = a.getProfile(in.GrantID)
	if !ok {
		fail(w, 403, errRemoteLineage)
		return
	}
	if e := profileMatchesFilter(p, in.FilterDigest); e != nil {
		fail(w, 403, e)
		return
	}
	if e := a.checkBackgroundGate(p, peerID, in.SourceGrantID, in.TargetEpoch); e != nil {
		fail(w, 403, e)
		return
	}
	if _, e := a.activeGrant(p.ID); e != nil {
		fail(w, 409, errors.New("folder permission changed"))
		return
	}
	release, ok := a.admitIndex(p.ID)
	if !ok {
		fail(w, 429, errors.New("folder is already indexing"))
		return
	}
	defer release()
	lease, finish, e := a.beginSyncLease(ctx, p.ID)
	if e != nil {
		fail(w, 409, e)
		return
	}
	defer finish()
	stamp, e := metadataGranted(lease, p)
	if e != nil || lease.Err() != nil {
		fail(w, 409, errors.New("metadata hint unavailable; full comparison required"))
		return
	}
	writeJSON(w, 200, idleReply{GrantID: p.ID, Epoch: p.AutoEpoch, Token: a.remoteIdleToken(p, in.SourceEpoch, stamp), FilterDigest: p.FilterDigest})
}

func (a *App) idleProfileMatches(p Profile) error {
	live, e := a.activeGrant(p.ID)
	if e != nil {
		return e
	}
	if modeOf(live) == "off" || !validGrantWire(live.RemoteGrantID) || !validGrantWire(live.AutoEpoch) || live.PeerID != p.PeerID || live.RootIdentity != p.RootIdentity || live.RemoteGrantID != p.RemoteGrantID || live.FilterDigest != p.FilterDigest || live.AutoEpoch != p.AutoEpoch || modeOf(live) != modeOf(p) {
		return errors.New("background folder consent changed")
	}
	return nil
}
func (a *App) observeIdle(ctx context.Context, p Profile) (idlePairStamp, error) {
	empty := idlePairStamp{}
	a.syncGate.RLock()
	e := a.idleProfileMatches(p)
	a.syncGate.RUnlock()
	if e != nil {
		return empty, e
	}
	// First request includes no names beyond the existing share label. A peer
	// that is Off cannot trigger even the initiator's metadata traversal.
	proof, e := a.remoteBackground(ctx, p)
	if e != nil {
		return empty, e
	}
	a.syncGate.RLock()
	e = a.idleProfileMatches(p)
	var local string
	if e == nil {
		done, ok := a.admitIndex(p.ID)
		if !ok {
			e = errors.New("folder is already indexing")
		} else {
			local, e = metadataGranted(ctx, p)
			done()
		}
	}
	a.syncGate.RUnlock()
	if e != nil {
		return empty, e
	}
	a.mu.Lock()
	addr := a.disk.Addresses[p.PeerID]
	a.mu.Unlock()
	c := a.peerClient(p.PeerID)
	defer c.CloseIdleConnections()
	var answer idleReply
	e = peerJSON(ctx, c, addr, "POST", "/v1/sync/idle", idleWire{Name: p.Name, GrantID: p.RemoteGrantID, SourceGrantID: p.ID, SourceEpoch: p.AutoEpoch, TargetEpoch: proof.Epoch, FilterDigest: p.FilterDigest}, &answer)
	if e != nil {
		return empty, backgroundErr(e)
	}
	if e = profileMatchesFilter(p, answer.FilterDigest); e != nil {
		return empty, e
	}
	if answer.GrantID != p.RemoteGrantID || answer.Epoch != proof.Epoch || !validGrantWire(answer.Token) {
		return empty, errors.New("peer returned no valid metadata hint")
	}
	a.syncGate.RLock()
	e = a.idleProfileMatches(p)
	a.syncGate.RUnlock()
	if e != nil {
		return empty, e
	}
	return idlePairStamp{Revision: a.checkpointGeneration(p.ID), Grant: p.ID, RemoteGrant: p.RemoteGrantID, Root: p.RootIdentity, LocalEpoch: p.AutoEpoch, RemoteEpoch: proof.Epoch, LocalMode: modeOf(p), RemoteMode: proof.Mode, LocalStamp: local, RemoteToken: answer.Token}, nil
}

// previewScheduled may return negative evidence ONLY. In that branch there
// is no Snapshot, compare session, queued job, or live-file permission. A
// manual preview and a forced Check now always fully hash both folders.
// Failure of an optional capability simply takes the normal full path, which
// independently negotiates bilateral consent before sharing metadata.
func (a *App) previewScheduled(ctx context.Context, p Profile, wantSafe, force bool) (syncPreview, AutoCompareAnswer, *idleEvidence, error) {
	if ctx == nil {
		return syncPreview{}, AutoCompareAnswer{}, nil, errors.New("missing scheduler context")
	}
	lease, finish, e := a.beginSyncLease(ctx, p.ID)
	if e != nil {
		return syncPreview{}, AutoCompareAnswer{}, nil, e
	}
	defer finish()
	before, beforeErr := a.observeIdle(lease, p)
	if beforeErr != nil && (errors.Is(beforeErr, errPeerBackgroundOff) || lease.Err() != nil) {
		a.idle.invalidatePair(p.ID)
		return syncPreview{}, AutoCompareAnswer{}, nil, beforeErr
	}
	if beforeErr == nil && !force {
		if proof := a.rememberedIdle(before, time.Now()); proof != nil {
			return syncPreview{}, AutoCompareAnswer{}, proof, nil
		}
	}
	// No old evidence survives a mismatch, force, failed optional check, or
	// due full scrub, even when the subsequent comparison discovers changes.
	a.idle.invalidatePair(p.ID)
	v, remote, e := a.previewBackground(lease, p, wantSafe)
	if e != nil {
		return syncPreview{}, AutoCompareAnswer{}, nil, e
	}
	// Unresolved/manual changes are never hidden by subsequent cheap checks.
	// Observe both snapshots before and after the verified full operation;
	// changing a file or returning to an earlier stat cannot be a write grant.
	if beforeErr == nil && len(v.Actions) == 0 && v.RemoteGrant == before.RemoteGrant && remote.Epoch == before.RemoteEpoch && remote.Mode == before.RemoteMode {
		after, er := a.observeIdle(lease, p)
		if er == nil && after == before {
			a.rememberIdle(after, time.Now())
		}
	}
	return v, remote, nil, nil
}
