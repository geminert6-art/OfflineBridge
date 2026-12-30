package app

import (
	"context"
	"errors"
	"net/http"
	"offlinebridge/internal/syncplan"
)

var errSyncFilterMismatch = errors.New("linked folder exclusions differ; recreate both links with the same relative path exclusions")

func profileFilter(p Profile) (syncplan.ExclusionSet, error) {
	f, e := syncplan.CompileExclusions(p.Exclusions)
	if e != nil || f.Digest() != p.FilterDigest {
		return syncplan.ExclusionSet{}, errors.New("invalid stored folder exclusions; recreate the link")
	}
	return f, nil
}
func profileAllowsSyncPaths(p Profile, paths ...string) error {
	f, e := profileFilter(p)
	if e != nil {
		return e
	}
	return f.CheckPaths(paths...)
}
func profileMatchesFilter(p Profile, digest string) error {
	if _, e := profileFilter(p); e != nil {
		return e
	}
	if p.FilterDigest != digest {
		return errSyncFilterMismatch
	}
	return nil
}
func profileValidSnapshot(p Profile, s syncplan.Snapshot) error {
	f, e := profileFilter(p)
	if e != nil {
		return e
	}
	return f.ValidateSnapshot(s)
}
func scanGranted(ctx context.Context, p Profile) (syncplan.Snapshot, error) {
	f, e := profileFilter(p)
	if e != nil {
		return nil, e
	}
	snapshot, e := syncplan.ScanBound(ctx, p.Root, p.RootIdentity, syncplan.ScanOptions{Exclusions: f})
	return snapshot, syncWorkFailure(ctx, e)
}
func metadataGranted(ctx context.Context, p Profile) (string, error) {
	f, e := profileFilter(p)
	if e != nil {
		return "", e
	}
	return syncplan.MetadataFingerprintBound(ctx, p.Root, p.RootIdentity, f)
}

type syncPolicyWire struct {
	Name          string `json:"name"`
	GrantID       string `json:"grantId,omitempty"`
	SourceGrantID string `json:"sourceGrantId"`
	FilterDigest  string `json:"filterDigest,omitempty"`
}
type syncPolicyAnswer struct {
	GrantID      string `json:"grantId"`
	FilterDigest string `json:"filterDigest,omitempty"`
}

func (a *App) handleSyncPolicy(w http.ResponseWriter, r *http.Request, peerID string) {
	r.Body = http.MaxBytesReader(w, r.Body, 2048)
	var in syncPolicyWire
	if e := readJSON(w, r, &in); e != nil {
		fail(w, 400, e)
		return
	}
	if !validGrantWire(in.SourceGrantID) || in.GrantID != "" && !validGrantWire(in.GrantID) {
		fail(w, 400, errors.New("invalid linked folder permission"))
		return
	}
	a.syncGate.RLock()
	defer a.syncGate.RUnlock()
	p, ok := a.profileByName(peerID, in.Name)
	if !ok || in.GrantID != "" && in.GrantID != p.ID || p.RemoteGrantID != "" && p.RemoteGrantID != in.SourceGrantID {
		fail(w, 403, errRemoteLineage)
		return
	}
	if e := profileMatchesFilter(p, in.FilterDigest); e != nil {
		fail(w, 403, e)
		return
	}
	writeJSON(w, 200, syncPolicyAnswer{GrantID: p.ID, FilterDigest: p.FilterDigest})
}
func (a *App) remotePolicy(ctx context.Context, p Profile) (syncPolicyAnswer, error) {
	var ans syncPolicyAnswer
	if _, e := profileFilter(p); e != nil {
		return ans, e
	}
	a.mu.Lock()
	addr := a.disk.Addresses[p.PeerID]
	a.mu.Unlock()
	c := a.peerClient(p.PeerID)
	defer c.CloseIdleConnections()
	e := peerJSON(ctx, c, addr, "POST", "/v1/sync/policy", syncPolicyWire{Name: p.Name, GrantID: p.RemoteGrantID, SourceGrantID: p.ID, FilterDigest: p.FilterDigest}, &ans)
	if e != nil {
		return ans, e
	}
	if !validGrantWire(ans.GrantID) || p.RemoteGrantID != "" && p.RemoteGrantID != ans.GrantID {
		return ans, errRemoteLineage
	}
	if e = profileMatchesFilter(p, ans.FilterDigest); e != nil {
		return ans, e
	}
	return ans, nil
}
