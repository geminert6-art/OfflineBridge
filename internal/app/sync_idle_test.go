package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func idlePair(t *testing.T, mode string) (*App, *App, Profile, Profile, string, string) {
	t.Helper()
	a, b, _, _ := syncPair(t)
	if a.id.Local().ID > b.id.Local().ID {
		a, b = b, a
	}
	l, r := t.TempDir(), t.TempDir()
	for _, dir := range []string{l, r} {
		syncWrite(t, dir, "finance/private-note", "aaaa")
	}
	p, e := a.addProfile(b.id.Local().ID, "Fieldbook", l)
	if e != nil {
		t.Fatal(e)
	}
	q, e := b.addProfile(a.id.Local().ID, "Fieldbook", r)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = a.previewSync(p.ID); e != nil {
		t.Fatal(e)
	}
	if e = a.setAutoMode(p.ID, mode, true); e != nil {
		t.Fatal(e)
	}
	if e = b.setAutoMode(q.ID, mode, true); e != nil {
		t.Fatal(e)
	}
	p, _ = a.getProfile(p.ID)
	q, _ = b.getProfile(q.ID)
	return a, b, p, q, l, r
}
func verifyQuietWarm(t *testing.T, a *App, p Profile) {
	t.Helper()
	// A first no-action compare can legitimately advance a changed common
	// checkpoint. That rotates both tokens and intentionally requires one
	// more stable, full comparison before reusable idle evidence exists.
	for i := 0; i < 2; i++ {
		v, _, quiet, e := a.previewScheduled(t.Context(), p, modeOf(p) == "safe", false)
		if e != nil || quiet != nil || len(v.Actions) != 0 || v.ID == "" {
			t.Fatalf("warm did not verify both snapshots: %s %#v %#v %v", v.ID, v.Actions, quiet, e)
		}
		a.idle.Lock()
		s, ok := a.idle.pairs[p.ID]
		a.idle.Unlock()
		if ok && !s.VerifiedAt.IsZero() && s.RemoteToken != "" {
			return
		}
	}
	t.Fatal("stable full comparison did not establish bounded idle evidence")
}
func TestSyncIdleSkipsOnlyBilateralUnchangedFullBasis(t *testing.T) {
	a, b, p, q, left, right := idlePair(t, "safe")
	verifyQuietWarm(t, a, p)
	b.autoMu.Lock()
	old := len(b.autoSessions)
	b.autoMu.Unlock()
	v, ans, idle, e := a.previewScheduled(t.Context(), p, true, false)
	if e != nil || idle == nil || v.ID != "" || v.Local != nil || v.Remote != nil || ans.SessionID != "" {
		t.Fatal(v.ID, ans, idle, e)
	}
	if idle.FullDue.Sub(idle.LastVerified) != 15*time.Minute {
		t.Fatal(idle)
	}
	b.autoMu.Lock()
	newCount := len(b.autoSessions)
	b.autoMu.Unlock()
	if newCount != old {
		t.Fatal("negative metadata-only basis minted a transfer session", old, newCount)
	}
	syncWrite(t, right, "incoming/changed", "on remote")
	v, _, idle, e = a.previewScheduled(t.Context(), p, true, false)
	if e != nil || idle != nil || len(v.Actions) != 1 || v.Actions[0].Path != "incoming/changed" {
		t.Fatal(v.Actions, idle, e)
	}
	if _, e = os.Stat(filepath.Join(left, "incoming/changed")); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("a preview applied a change", e)
	}
	a.idle.Lock()
	_, cached := a.idle.pairs[p.ID]
	a.idle.Unlock()
	if cached {
		t.Fatal("unresolved differences seeded equality hint")
	}
	syncWrite(t, left, "incoming/changed", "on remote")
	verifyQuietWarm(t, a, p)
	// Turning off on the remote means no file inventory may be disclosed.
	if e = b.setAutoMode(q.ID, "off", false); e != nil {
		t.Fatal(e)
	}
	_, _, idle, e = a.previewScheduled(t.Context(), p, true, false)
	if !errors.Is(e, errPeerBackgroundOff) || idle != nil {
		t.Fatal("off endpoint did not refuse", idle, e)
	}
}
func TestSyncIdleForcedAndPeriodicScrubsCatchCoarseMetadata(t *testing.T) {
	a, _, p, _, left, _ := idlePair(t, "review")
	verifyQuietWarm(t, a, p)
	full, _, idle, e := a.previewScheduled(t.Context(), p, false, true)
	if e != nil || idle != nil || full.ID == "" || full.Local == nil {
		t.Fatal("Check now returned a metadata-only answer", idle, e)
	}
	// Simulate coarse/stat-preserving storage: seed exactly the stamp this
	// filesystem reports now, despite a subsequent same-length content
	// change. The cached value still cannot construct a plan/session.
	syncWrite(t, left, "finance/private-note", "bbbb")
	current, e := a.observeIdle(t.Context(), p)
	if e != nil {
		t.Fatal(e)
	}
	a.rememberIdle(current, time.Now().Add(-time.Minute))
	full, ans, idle, e := a.previewScheduled(t.Context(), p, false, false)
	if e != nil || idle == nil || full.ID != "" || ans.SessionID != "" {
		t.Fatal(idle, full.ID, ans, e)
	}
	a.rememberIdle(current, time.Now().Add(-idleFullInterval(a.cfg.Platform)-time.Second))
	full, _, idle, e = a.previewScheduled(t.Context(), p, false, false)
	if e != nil || idle != nil || len(full.Actions) != 1 || full.Actions[0].Path != "finance/private-note" {
		t.Fatal("full scrub failed to find actual content change", full.Actions, idle, e)
	}
	if idleFullInterval("android") != 30*time.Minute {
		t.Fatal("mobile full scrub deadline incorrect")
	}
}
func TestSyncIdleWireOpaqueConsentScopedAndColdAfterRemoteRestart(t *testing.T) {
	a, b, p, q, _, _ := idlePair(t, "review")
	verifyQuietWarm(t, a, p)
	a.mu.Lock()
	addr := a.disk.Addresses[p.PeerID]
	a.mu.Unlock()
	c := a.peerClient(p.PeerID)
	defer c.CloseIdleConnections()
	in := idleWire{Name: p.Name, GrantID: q.ID, SourceGrantID: p.ID, SourceEpoch: p.AutoEpoch, TargetEpoch: q.AutoEpoch}
	var one, two map[string]string
	for _, out := range []*map[string]string{&one, &two} {
		if e := peerJSON(context.Background(), c, addr, "POST", "/v1/sync/idle", in, out); e != nil {
			t.Fatal(e)
		}
	}
	if len(one) != 3 || one["epoch"] != q.AutoEpoch || one["grantId"] != q.ID || !validGrantWire(one["token"]) || one["token"] != two["token"] {
		t.Fatal("opaque response contains unexpected metadata", one, two)
	}
	// The only local responder token cache is in process memory. Simulate
	// disposal of that ephemeral memory, as happens on remote process start.
	b.idle.forget(q.ID)
	v, _, idle, e := a.previewScheduled(t.Context(), p, false, false)
	if e != nil || idle != nil || v.ID == "" {
		t.Fatal("old counterpart instance evidence survived", idle, e)
	}
	if e = b.setAutoMode(q.ID, "off", false); e != nil {
		t.Fatal(e)
	}
	var denied map[string]string
	if e = peerJSON(t.Context(), c, addr, "POST", "/v1/sync/idle", in, &denied); e == nil || len(denied) != 0 {
		t.Fatal("withdrawn consent returned metadata token", denied, e)
	}
}
