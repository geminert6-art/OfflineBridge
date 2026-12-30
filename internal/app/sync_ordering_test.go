package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"offlinebridge/internal/syncplan"
)

// Pause a real, paired end-to-end compare just after receiving its remote
// answer. A second completed compare cannot then be rolled back by the
// delayed one, even when both machines initially agreed on the stale bytes.
func TestSyncDelayedPairedComparisonCannotRollbackNewerCommon(t *testing.T) {
	a, b, p, q, left, right := idlePair(t, "safe")
	// Seed a different common ancestor so the first delayed response would
	// have actually replaced history in the absence of the generation fence.
	prior := syncF("finance/private-note", "zero")
	for _, x := range []struct {
		a *App
		p Profile
	}{{a, p}, {b, q}} {
		if e := x.a.saveBaseline(x.p, syncplan.Snapshot{prior.Path: prior}); e != nil {
			t.Fatal(e)
		}
	}
	stopped, release := make(chan struct{}), make(chan struct{})
	var closed bool
	defer func() {
		if !closed {
			close(release)
		}
	}()
	type response struct {
		v      syncPreview
		answer *AutoCompareAnswer
		err    error
	}
	result := make(chan response, 1)
	go func() {
		ctx, stop := context.WithTimeout(a.opContext(), 10*time.Second)
		defer stop()
		v, answer, e := a.compareProfileObserved(ctx, p.ID, &p, func(at string) {
			if at == "after-remote-answer" {
				close(stopped)
				select {
				case <-release:
				case <-ctx.Done():
				}
			}
		}, true)
		result <- response{v, answer, e}
	}()
	select {
	case <-stopped:
	case r := <-result:
		t.Fatal("old compare failed before planned delay", r.err)
	case <-time.After(6 * time.Second):
		t.Fatal("old compare never reached peer answer")
	}
	changed := syncF(prior.Path, "newer agreed file")
	for _, dir := range []string{left, right} {
		syncWrite(t, dir, prior.Path, "newer agreed file")
	}
	if _, e := a.previewSync(p.ID); e != nil {
		t.Fatal(e)
	}
	close(release)
	closed = true
	var got response
	select {
	case got = <-result:
	case <-time.After(4 * time.Second):
		t.Fatal("old compare never left CAS fence")
	}
	if !errors.Is(got.err, errCheckpointAdvanced) || got.v.ID != "" || got.answer != nil {
		t.Fatal("outdated response obtained an application/session capability", got.v.ID, got.answer, got.err)
	}
	for _, x := range []struct {
		a *App
		p Profile
	}{{a, p}, {b, q}} {
		common, e := x.a.readBaseline(x.p)
		if e != nil || len(common) != 1 || common[prior.Path] != changed {
			t.Fatal("ancestry rolled backward", common, e)
		}
		x.a.autoMu.Lock()
		n := len(x.a.autoSessions)
		x.a.autoMu.Unlock()
		if n != 0 {
			t.Fatal("old automatic session survived newer verified history", n)
		}
	}
}

func TestSyncABAHistoryPreventsStaleSessionAndIdleReuse(t *testing.T) {
	a, b, p, q, _, _ := idlePair(t, "safe")
	verifyQuietWarm(t, a, p)
	w, e := a.captureCheckpoint(p, p.RemoteGrantID)
	if e != nil {
		t.Fatal(e)
	}
	v, answer, e := a.previewBackground(t.Context(), p, true)
	if e != nil {
		t.Fatal(e)
	}
	base, e := a.readBaseline(p)
	if e != nil {
		t.Fatal(e)
	}
	old := base["finance/private-note"]
	temp := syncF(old.Path, "intervening baseline")
	if e = a.saveBaseline(p, syncplan.Snapshot{old.Path: temp}); e != nil {
		t.Fatal(e)
	}
	if e = a.saveBaseline(p, base); e != nil {
		t.Fatal(e)
	}
	callback := false
	if _, _, e = a.reconcileFrom(p, base, base, w, func(syncplan.Snapshot) error { callback = true; return nil }); !errors.Is(e, errCheckpointAdvanced) || callback {
		t.Fatal("A→B→A minted an outdated receiver session", e, callback)
	}
	if _, e = a.installAutoSession(p, v, answer); !errors.Is(e, errCheckpointAdvanced) {
		t.Fatal("initiator reinstalled an outdated safe session", e)
	}
	a.idle.Lock()
	_, cached := a.idle.pairs[p.ID]
	a.idle.Unlock()
	if cached {
		t.Fatal("old metadata hint survived history revision")
	}
	a.autoMu.Lock()
	_, yes := a.autoSessions[answer.SessionID]
	a.autoMu.Unlock()
	if yes {
		t.Fatal("stale automatic session recorded")
	}
	// A newer responder checkpoint invalidates already issued immutable tokens
	// even if both directories' timestamps and sizes remain unchanged.
	priorToken := b.remoteIdleToken(q, p.AutoEpoch, "unchanged local meta")
	if e = b.saveBaseline(q, base); e != nil {
		t.Fatal(e)
	}
	if b.remoteIdleToken(q, p.AutoEpoch, "unchanged local meta") == priorToken {
		t.Fatal("remote hint did not rotate for new common history")
	}
}

func TestCheckpointFenceHeldAcrossNativeMutationContract(t *testing.T) {
	a, p, _ := fixtureGrant(t)
	f := syncF("memo", "original")
	if e := a.saveBaseline(p, syncplan.Snapshot{f.Path: f}); e != nil {
		t.Fatal(e)
	}
	g := commitLineage{app: a, profile: p, pairs: map[string]SyncAncestorPair{f.Path: {Sender: &f, Receiver: &f}}}
	act := incomingAction{Kind: "replace", Original: f.Path}
	lock := shareLock(a.cfg.StateDir + "#" + p.ID)
	done, e := g.acquire(act, func() error {
		if lock.TryLock() {
			lock.Unlock()
			t.Fatal("permission check happened outside ancestry fence")
		}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	if lock.TryLock() {
		lock.Unlock()
		done()
		t.Fatal("returned gate released before native effect")
	}
	done()
	if !lock.TryLock() {
		t.Fatal("native mutation release leaked lock")
	}
	lock.Unlock()
	changed := syncF(f.Path, "new agreed bytes")
	if e = a.saveBaseline(p, syncplan.Snapshot{f.Path: changed}); e != nil {
		t.Fatal(e)
	}
	if release, e := g.acquire(act, nil); e == nil {
		release()
		t.Fatal("old ancestor now allowed")
	}
}
