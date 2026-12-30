package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"offlinebridge/internal/transfer"
)

type autoRig struct {
	t            *testing.T
	leader, peer *App
	lw, pw       *browserAPI
	ld, pd       string
	lp, pp       Profile
}

func newAutoRig(t *testing.T) *autoRig {
	t.Helper()
	a, b, aa, bb := syncPair(t)
	if a.id.Local().ID > b.id.Local().ID {
		a, b = b, a
		aa, bb = bb, aa
	}
	r := &autoRig{t: t, leader: a, peer: b, lw: aa, pw: bb, ld: t.TempDir(), pd: t.TempDir()}
	aa.action(map[string]any{"action": "addProfile", "peerId": b.id.Local().ID, "name": "Field notes", "root": r.ld}, &r.lp)
	bb.action(map[string]any{"action": "addProfile", "peerId": a.id.Local().ID, "name": "Field notes", "root": r.pd}, &r.pp)
	return r
}
func (r *autoRig) link() {
	r.t.Helper()
	r.lw.action(map[string]any{"action": "previewSync", "id": r.lp.ID}, nil)
	r.lp, _ = r.leader.getProfile(r.lp.ID)
	r.pp, _ = r.peer.getProfile(r.pp.ID)
	if r.lp.RemoteGrantID != r.pp.ID || r.pp.RemoteGrantID != r.lp.ID {
		r.t.Fatal("manual first compare did not link exact grants")
	}
}
func (r *autoRig) set(modeA, modeB string) {
	r.t.Helper()
	for i, x := range []struct {
		a    *App
		p    *Profile
		mode string
	}{{r.leader, &r.lp, modeA}, {r.peer, &r.pp, modeB}} {
		if e := x.a.setAutoMode(x.p.ID, x.mode, true); e != nil {
			r.t.Fatal(i, e)
		}
		*x.p, _ = x.a.getProfile(x.p.ID)
		// Test explicitly drives the foreground timer, while the production
		// launcher is active. Suppress only spontaneous folder comparisons.
		x.a.autoMu.Lock()
		if x.a.autoStatus == nil {
			x.a.autoStatus = map[string]AutoStatus{}
		}
		s := x.a.autoStatus[x.p.ID]
		s.NextCheck = time.Now().Add(time.Hour)
		x.a.autoStatus[x.p.ID] = s
		x.a.autoMu.Unlock()
	}
}
func (r *autoRig) check() AutoStatus {
	r.t.Helper()
	ctx, done := context.WithTimeout(r.leader.ctx, 8*time.Second)
	defer done()
	return r.leader.runAutoCheck(ctx, r.lp, false)
}
func jobsAndOffers(a *App) (int, int) {
	a.mu.Lock()
	n := len(a.disk.Jobs)
	a.mu.Unlock()
	return n, len(a.rx.List())
}
func allApplied(a *App) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.disk.SyncOffers) == 0 {
		return false
	}
	for id := range a.disk.SyncOffers {
		if !a.disk.AppliedSync[id] {
			return false
		}
	}
	for _, j := range a.disk.Jobs {
		if j.Status != "completed" {
			return false
		}
	}
	return true
}
func TestBackgroundConsentAndReviewOnly(t *testing.T) {
	r := newAutoRig(t)
	if modeOf(r.lp) != "off" || modeOf(r.pp) != "off" {
		t.Fatal("must default off")
	}
	if e := r.leader.requestAutoCheck(r.lp.ID); e == nil {
		t.Fatal("off check accepted")
	}
	if e := r.leader.setAutoMode(r.lp.ID, "safe", true); e == nil {
		t.Fatal("safe admitted an unbound folder link")
	}
	syncWrite(t, r.ld, "left.txt", "Only on the leader.")
	r.link()
	if e := r.leader.setAutoMode(r.lp.ID, "safe", false); e == nil {
		t.Fatal("safe admitted without explicit confirmation")
	}
	r.set("review", "review")
	r.leader.mu.Lock()
	nPrev := len(r.leader.previews)
	r.leader.mu.Unlock()
	s := r.check()
	if s.State != "review" || s.Changes != 1 || s.Manual != 1 {
		t.Fatalf("review-only report: %+v", s)
	}
	r.leader.mu.Lock()
	nAfter := len(r.leader.previews)
	r.leader.mu.Unlock()
	if nAfter != nPrev {
		t.Fatal("review-only silently minted an Apply capability")
	}
	r.set("safe", "review")
	if s = r.check(); s.State != "waiting" || s.Changes != 1 || s.Manual != 1 {
		t.Fatalf("one-sided safe with peer allowing metadata, not files: %+v", s)
	}
	r.set("safe", "off")
	if s = r.check(); s.State != "waiting" || s.Changes != 0 || s.Manual != 0 || !strings.Contains(s.Message, "No file lists shared") {
		t.Fatalf("off peer must disclose no information about changes: %+v", s)
	}
	for _, x := range []*App{r.leader, r.peer} {
		j, o := jobsAndOffers(x)
		if j != 0 || o != 0 {
			t.Fatal("data queued without bilateral safe consent", j, o)
		}
	}
	r.set("safe", "safe")
	if e := r.peer.requestAutoCheck(r.pp.ID); e == nil {
		t.Fatal("follower started a competing compare")
	}
	if !strings.Contains(r.peer.autoStatusSnapshot()[r.pp.ID].Message, "paired device") {
		t.Fatal("follower status does not explain safe initiator")
	}
}
func TestBackgroundBilateralTwoPeerWithConflictsAndVersion(t *testing.T) {
	r := newAutoRig(t)
	for _, dir := range []string{r.ld, r.pd} {
		for _, path := range []string{"common.md", "conflict.md", "locally-removed.md"} {
			syncWrite(t, dir, path, "same baseline")
		}
	}
	r.link()
	syncWrite(t, r.ld, "common.md", "revised once")
	syncWrite(t, r.ld, "from-laptop.txt", "alpha")
	syncWrite(t, r.pd, "from-peer.txt", "beta")
	syncWrite(t, r.ld, "conflict.md", "my edits")
	syncWrite(t, r.pd, "conflict.md", "their edits")
	if e := os.Remove(filepath.Join(r.ld, "locally-removed.md")); e != nil {
		t.Fatal(e)
	}
	r.set("safe", "safe")
	s := r.check()
	if s.State != "transferring" || s.Changes != 5 || s.Manual != 2 {
		t.Fatalf("safe bilateral plan: %+v", s)
	}
	if s2 := r.check(); s2.State != "waiting" {
		t.Fatalf("active upload was not preserved: %+v", s2)
	}
	waitFor(t, 10*time.Second, func() bool {
		r.peer.pumpAutoInbox()
		r.leader.pumpAutoInbox()
		return allApplied(r.leader) && allApplied(r.peer)
	}, "bidirectional automatically staged AND preconditioned live commits")
	for _, dir := range []string{r.ld, r.pd} {
		if syncRead(t, dir, "from-laptop.txt") != "alpha" || syncRead(t, dir, "from-peer.txt") != "beta" || syncRead(t, dir, "common.md") != "revised once" {
			t.Fatal("propagated bytes differ")
		}
	}
	if syncRead(t, r.ld, "conflict.md") != "my edits" || syncRead(t, r.pd, "conflict.md") != "their edits" || syncRead(t, r.pd, "locally-removed.md") != "same baseline" {
		t.Fatal("manual-only conflict/deletion changed")
	}
	if _, e := os.Stat(filepath.Join(r.ld, "locally-removed.md")); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("automatic mode recreated removed file", e)
	}
	vs, e := r.peer.listProfileVersions(context.Background(), r.pp.ID, "common.md")
	if e != nil || len(vs) != 1 || vs[0].Previous != syncF("common.md", "same baseline") {
		t.Fatalf("prior version was not retained: %+v %v", vs, e)
	}
	for _, a := range []*App{r.leader, r.peer} {
		j, o := jobsAndOffers(a)
		if j != 1 || o != 1 {
			t.Fatalf("expected one job and one receipt per device: %d/%d", j, o)
		}
	}
	if s = r.check(); s.State != "review" || s.Changes != 2 || s.Manual != 2 {
		t.Fatalf("unresolved list: %+v", s)
	}
	for _, a := range []*App{r.leader, r.peer} {
		j, o := jobsAndOffers(a)
		if j != 1 || o != 1 {
			t.Fatal("repeat check queued a duplicate")
		}
	}
}
func TestBackgroundInboxGuardsChangedPrecondition(t *testing.T) {
	r := newAutoRig(t)
	r.link()
	r.set("safe", "safe")
	syncWrite(t, r.ld, "planning.md", "first copy from peer")
	if s := r.check(); s.State != "transferring" {
		t.Fatal(s)
	}
	o := pendingOffer(t, r.peer, r.pp.ID)
	permit, ok := r.peer.autoOffer(o.ID)
	if !ok {
		t.Fatal("no authenticated automatic offer")
	}
	// Someone creates their own local version after compare, before commit.
	syncWrite(t, r.pd, "planning.md", "my independent work")
	if e := r.peer.runAutoInbox(autoInboxItem{o.ID, r.pp, permit}, transfer.StatusPending); e != nil {
		t.Fatal(e)
	}
	waitFor(t, 5*time.Second, func() bool { s, _ := r.peer.rx.Status(o.ID); return s == transfer.StatusCompleted }, "staged receive")
	r.peer.pumpAutoInbox()
	waitFor(t, 5*time.Second, func() bool { r.peer.autoMu.Lock(); defer r.peer.autoMu.Unlock(); return r.peer.autoBlocked[o.ID] != "" }, "manual-review status for changed condition")
	if syncRead(t, r.pd, "planning.md") != "my independent work" {
		t.Fatal("automatic commit overwrote concurrent local contents")
	}
	if entries, e := os.ReadDir(r.pd); e != nil || len(entries) != 1 {
		t.Fatal("automatic mode secretly published conflict/supplemental files", entries, e)
	}
	r.peer.mu.Lock()
	applied := r.peer.disk.AppliedSync[o.ID]
	r.peer.mu.Unlock()
	if applied {
		t.Fatal("blocked offer falsely marked applied")
	}
	if s := r.peer.autoStatusSnapshot()[r.pp.ID]; s.State != "review" {
		t.Fatal(s)
	}
}
func TestBackgroundConsentWithdrawalAndOrdinaryOffer(t *testing.T) {
	r := newAutoRig(t)
	r.link()
	r.set("safe", "safe")
	syncWrite(t, r.ld, "a.txt", "Pending data.")
	s := r.check()
	if s.State != "transferring" {
		t.Fatal(s)
	}
	o := pendingOffer(t, r.peer, r.pp.ID)
	perm, ok := r.peer.autoOffer(o.ID)
	if !ok {
		t.Fatal("missing trusted offer binding")
	}
	r.leader.mu.Lock()
	var old diskJob
	for _, j := range r.leader.disk.Jobs {
		old = j
	}
	r.leader.mu.Unlock()
	if old.Auto == nil {
		t.Fatal("sender lost authorization type")
	}
	r.set("off", "off")
	if e := r.leader.retrySend(old.ID); e == nil {
		t.Fatal("revoked auto job retried as manual")
	}
	if e := r.peer.approveReceiveAuto(o.ID, perm); e == nil {
		t.Fatal("stale session approved")
	}
	if got, _ := r.peer.rx.Status(o.ID); got != transfer.StatusCancelled {
		t.Fatal("withdrawal failed to close auto receive", got)
	}
	if _, e := os.Stat(filepath.Join(r.pd, "a.txt")); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("withdrawal published data", e)
	}
	// Explicit safe mode for an authorized folder still never swallows an
	// ordinary offer with the same relative name from the very same peer.
	r.set("safe", "safe")
	st := r.lw.stage("a.txt", []byte("ordinary private choice"))
	var j SendJob
	r.lw.action(map[string]any{"action": "send", "peerId": r.peer.id.Local().ID, "files": []string{st.ID}}, &j)
	var ordinary string
	waitFor(t, 5*time.Second, func() bool {
		for _, o := range r.peer.rx.List() {
			if o.ID != perm.ClientID && o.Status == "pending" {
				ordinary = o.ID
				return true
			}
		}
		return false
	}, "ordinary offer")
	for i := 0; i < 3; i++ {
		r.peer.pumpAutoInbox()
	}
	if got, _ := r.peer.rx.Status(ordinary); got != transfer.StatusPending {
		t.Fatal("ordinary offer bypassed manual approval", got)
	}
	if _, ok := r.peer.autoOffer(ordinary); ok {
		t.Fatal("ordinary offer acquired automatic grant")
	}
}
func TestBackgroundRestartCannotResumeExpiredPeerPermission(t *testing.T) {
	r := newAutoRig(t)
	r.link()
	r.set("safe", "safe")
	syncWrite(t, r.ld, "not-after-restart.md", "private fixture")
	if s := r.check(); s.State != "transferring" {
		t.Fatal(s)
	}
	o := pendingOffer(t, r.peer, r.pp.ID)
	perm, ok := r.peer.autoOffer(o.ID)
	if !ok {
		t.Fatal("missing permit")
	}
	// Stop sender while still pending; retain a genuine, approved but
	// never-written receive across a real process lifecycle.
	if e := r.leader.Close(); e != nil {
		t.Fatal(e)
	}
	if e := r.peer.approveReceiveAuto(o.ID, perm); e != nil {
		t.Fatal(e)
	}
	if e := r.peer.Close(); e != nil {
		t.Fatal(e)
	}
	restarted := startTestApp(t, "Receiving peer", r.peer.cfg.StateDir, "")
	p, _ := restarted.getProfile(r.pp.ID)
	if !p.Enabled || modeOf(p) != "safe" {
		t.Fatal("expected durable explicit preferences")
	}
	if restarted.autoPermitCurrent(p, o.ID, perm) {
		t.Fatal("session was resurrected from file")
	}
	restarted.pumpAutoInbox()
	waitFor(t, 3*time.Second, func() bool { return restarted.autoBlockedSnapshot()[o.ID] != "" }, "honest needs-review reason for interrupted approved automatic receipt")
	tlsPeer := r.leader.peerClient(restarted.id.Local().ID)
	defer tlsPeer.CloseIdleConnections()
	q, e := http.NewRequest("PUT", "https://"+restarted.PeerAddress()+chunkURL(o.ID, "not-after-restart.md", 0), strings.NewReader("private fixture"))
	if e != nil {
		t.Fatal(e)
	}
	q.Header.Set("Content-Type", "application/octet-stream")
	res, e := tlsPeer.Do(q)
	if e != nil {
		t.Fatal(e)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("expired peer session admitted a chunk after receiver restart: %d", res.StatusCode)
	}
	got, _ := restarted.rx.Get(o.ID)
	if got.Progress["not-after-restart.md"].Offset != 0 {
		t.Fatal("unconsented bytes written after restart")
	}
	again := startTestApp(t, "Sending peer", r.leader.cfg.StateDir, "")
	again.mu.Lock()
	var old diskJob
	for _, j := range again.disk.Jobs {
		old = j
	}
	again.mu.Unlock()
	if old.Auto == nil || old.Status != "paused" {
		t.Fatal("restart did not retain stopped auto/job metadata", old)
	}
	if e := again.retrySend(old.ID); e == nil {
		t.Fatal("sender downgraded expired automatic session to manual")
	}
}

// A real clock smoke test protects the Start/Close integration. No manual
// scans, pumping, acceptance, apply call or synthetic timer is used here.
func TestBackgroundForegroundTimerAlonePropagates(t *testing.T) {
	r := newAutoRig(t)
	r.link()
	syncWrite(t, r.ld, "timer.txt", "foreground service actually ran")
	if e := r.peer.setAutoMode(r.pp.ID, "safe", true); e != nil {
		t.Fatal(e)
	}
	if e := r.leader.setAutoMode(r.lp.ID, "safe", true); e != nil {
		t.Fatal(e)
	}
	start := time.Now()
	waitFor(t, 22*time.Second, func() bool {
		b, e := os.ReadFile(filepath.Join(r.pd, "timer.txt"))
		return e == nil && string(b) == "foreground service actually ran"
	}, "actual periodic app scheduler/receiver/application")
	t.Logf("Foreground timers alone compared, transferred and applied in %.2fs on loopback", time.Since(start).Seconds())
	if s := r.leader.autoStatusSnapshot()[r.lp.ID]; s.LastCheck.IsZero() || s.NextCheck.IsZero() {
		t.Fatalf("no useful visible schedule: %+v", s)
	}
}

// Verify the negative path on actual TLS wire and both checkpoints, not just
// a front-end preference label. Index slots are held so a misplaced scan
// would produce a distinct failure before/after the proof.
func TestBackgroundOffDoesNotScanOrDiscloseManifest(t *testing.T) {
	r := newAutoRig(t)
	r.link()
	r.set("review", "off")
	const path = "a-private-off-name.txt"
	const value = "must not even compare"
	syncWrite(t, r.ld, path, value)
	syncWrite(t, r.pd, path, value)
	var probe, other atomic.Int64
	var invalid atomic.Bool
	addr, _ := countedPeerServer(t, r.peer, func(w http.ResponseWriter, q *http.Request) bool {
		if q.URL.Path != "/v1/sync/background" {
			// updateAddress confirms the TLS endpoint with a lightweight ping.
			// Count manifest/offer requests separately from that expected probe.
			if q.URL.Path != "/v1/ping" {
				other.Add(1)
				t.Logf("unexpected peer route: %s", q.URL.Path)
			}
			return false
		}
		probe.Add(1)
		raw, e := io.ReadAll(io.LimitReader(q.Body, 8192))
		if e != nil {
			invalid.Store(true)
		}
		q.Body = io.NopCloser(bytes.NewReader(raw))
		var body map[string]any
		if json.Unmarshal(raw, &body) != nil || len(body) != 3 || body["name"] != r.lp.Name || body["grantId"] != r.pp.ID || body["sourceGrantId"] != r.lp.ID {
			invalid.Store(true)
		}
		res := httptest.NewRecorder()
		r.peer.handlePeer(res, q)
		if res.Code != http.StatusForbidden || strings.Contains(res.Body.String(), path) || strings.Contains(res.Body.String(), value) || strings.Contains(res.Body.String(), syncF(path, value).SHA256) {
			invalid.Store(true)
		}
		w.WriteHeader(res.Code)
		_, _ = w.Write(res.Body.Bytes())
		return true
	})
	r.lw.action(map[string]any{"action": "updateAddress", "peerId": r.peer.id.Local().ID, "address": addr}, nil)
	localDone, ok := r.leader.admitIndex(r.lp.ID)
	if !ok {
		t.Fatal("local fixture index busy")
	}
	defer localDone()
	remoteDone, ok := r.peer.admitIndex(r.pp.ID)
	if !ok {
		t.Fatal("peer fixture index busy")
	}
	defer remoteDone()
	s := r.check()
	if s.State != "waiting" || !strings.Contains(s.Message, "No file lists shared") {
		t.Fatal(s)
	}
	if probe.Load() != 1 || other.Load() != 0 || invalid.Load() {
		t.Fatalf("unexpected disclosure: probes=%d manifest requests=%d invalid proof=%v", probe.Load(), other.Load(), invalid.Load())
	}
	for _, x := range []struct {
		a *App
		p Profile
	}{{r.leader, r.lp}, {r.peer, r.pp}} {
		base, e := x.a.readBaseline(x.p)
		if e != nil {
			t.Fatal(e)
		}
		if _, ok := base[path]; ok {
			t.Fatal("automatic comparison advanced an Off peer's checkpoint")
		}
		j, o := jobsAndOffers(x.a)
		if j != 0 || o != 0 {
			t.Fatal("Off peer caused transfer", j, o)
		}
	}
}

func TestBackgroundAdaptiveIntervals(t *testing.T) {
	for _, tc := range []struct {
		platform   string
		work, want time.Duration
	}{
		{"windows", time.Second, 2 * time.Minute}, {"android", time.Second, 5 * time.Minute},
		{"windows", time.Minute, 4 * time.Minute}, {"android", 2 * time.Minute, 8 * time.Minute},
		{"android", 4 * time.Minute, 15 * time.Minute}, {"linux", time.Hour, 15 * time.Minute},
	} {
		if got := autoCheckInterval(tc.platform, tc.work); got != tc.want {
			t.Fatalf("platform=%s work=%v interval=%v want=%v", tc.platform, tc.work, got, tc.want)
		}
	}
}

func nextRealTick(a *App, p Profile) {
	a.autoMu.Lock()
	defer a.autoMu.Unlock()
	s := a.autoStatus[p.ID]
	// Make the next production timer tick eligible without waiting several
	// minutes in a test. No synthetic ticker or direct work invocation.
	s.NextCheck = time.Now().Add(-time.Second)
	a.autoStatus[p.ID] = s
}
func waitAutoStatus(t *testing.T, a *App, p Profile, until time.Duration, pred func(AutoStatus) bool) AutoStatus {
	t.Helper()
	var s AutoStatus
	waitFor(t, until, func() bool {
		a.autoMu.Lock()
		defer a.autoMu.Unlock()
		s = a.autoStatus[p.ID]
		return !a.autoRunning[p.ID] && pred(s)
	}, "background status on actual scheduler")
	return s
}

type syncRouteCounts struct {
	full       atomic.Int64
	hint       atomic.Int64
	permission atomic.Int64
}

func countBackgroundRoutes(r *autoRig) *syncRouteCounts {
	r.t.Helper()
	count := &syncRouteCounts{}
	addr, _ := countedPeerServer(r.t, r.peer, func(w http.ResponseWriter, q *http.Request) bool {
		switch q.URL.Path {
		case "/v1/sync/compare":
			count.full.Add(1)
		case "/v1/sync/idle":
			count.hint.Add(1)
		case "/v1/sync/background":
			count.permission.Add(1)
		}
		return false
	})
	r.lw.action(map[string]any{"action": "updateAddress", "peerId": r.peer.id.Local().ID, "address": addr}, nil)
	return count
}
func sessionSet(a *App) string {
	a.autoMu.Lock()
	defer a.autoMu.Unlock()
	var ids []string
	for id := range a.autoSessions {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return strings.Join(ids, ",")
}

// Observe the production pump and authenticated wire, not a direct unit
// invocation. The quiet timer tick must perform no full compare or renew a
// session. A real Check now action and an actual changed folder follow.
func TestBackgroundTimerIdleThenExplicitAndChangedFullCheck(t *testing.T) {
	r := newAutoRig(t)
	for _, dir := range []string{r.ld, r.pd} {
		syncWrite(t, dir, "start.md", "equal baseline")
	}
	r.link()
	r.set("safe", "safe")
	count := countBackgroundRoutes(r)
	nextRealTick(r.leader, r.lp)
	first := waitAutoStatus(t, r.leader, r.lp, 9*time.Second, func(s AutoStatus) bool { return s.State == "up-to-date" && !s.LastVerified.IsZero() })
	if first.FullDue.Sub(first.LastVerified) != idleFullInterval(r.leader.cfg.Platform) || count.full.Load() != 1 || count.hint.Load() != 2 {
		t.Fatalf("first real tick did not establish exactly one verified quiet basis: %+v full=%d hints=%d", first, count.full.Load(), count.hint.Load())
	}
	localSessions, remoteSessions := sessionSet(r.leader), sessionSet(r.peer)
	nextRealTick(r.leader, r.lp)
	quiet := waitAutoStatus(t, r.leader, r.lp, 9*time.Second, func(s AutoStatus) bool { return s.State == "metadata-unchanged" && s.LastCheck.After(first.LastCheck) })
	if !quiet.LastVerified.Equal(first.LastVerified) || !quiet.FullDue.Equal(first.FullDue) || !strings.Contains(quiet.Message, "not rehashed") || quiet.NextCheck.After(quiet.FullDue) || count.full.Load() != 1 || count.hint.Load() != 3 {
		t.Fatalf("quiet timer tick did not save full rehash: %+v full=%d hints=%d", quiet, count.full.Load(), count.hint.Load())
	}
	if sessionSet(r.leader) != localSessions || sessionSet(r.peer) != remoteSessions {
		t.Fatal("quiet metadata hint minted a new transfer session")
	}
	for _, a := range []*App{r.leader, r.peer} {
		j, o := jobsAndOffers(a)
		if j != 0 || o != 0 {
			t.Fatal("quiet timer created work")
		}
	}
	// This is the actual authenticated local UI action. Though not yet due,
	// an explicit requested check must never reuse the quiet basis.
	r.lw.action(map[string]any{"action": "checkAuto", "profileId": r.lp.ID}, nil)
	forced := waitAutoStatus(t, r.leader, r.lp, 7*time.Second, func(s AutoStatus) bool { return s.State == "up-to-date" && s.LastVerified.After(first.LastVerified) })
	if !forced.LastVerified.After(quiet.LastVerified) || count.full.Load() != 2 {
		t.Fatalf("Check now was not a full compare: %+v full=%d", forced, count.full.Load())
	}
	syncWrite(t, r.pd, "fresh.txt", "actual new bytes")
	nextRealTick(r.leader, r.lp)
	waitFor(t, 22*time.Second, func() bool {
		b, e := os.ReadFile(filepath.Join(r.ld, "fresh.txt"))
		return e == nil && string(b) == "actual new bytes"
	}, "normal safe timer comparison and guarded application after metadata changed")
	if count.full.Load() != 3 {
		t.Fatalf("changed folder did not necessarily undergo a full comparison: %d", count.full.Load())
	}
	t.Log("actual timer: initial full compare=1; idle tick=0 new full compares and 1 opaque hint; explicit Check now=1; changed data=1 full compare plus verified safe transfer")
}

// A real same-size write + restored mtime on disposable data is tested.
// Strong filesystems also change ctime/inode metadata; deliberately seeding
// the *current* observed stamp models a coarse provider that reports no
// such indication. Only full hashes can discover this hidden content change.
func seedCoarseMetadata(t *testing.T, r *autoRig, at time.Time, value string) {
	t.Helper()
	path := filepath.Join(r.ld, "note.txt")
	old, e := os.Stat(path)
	if e != nil {
		t.Fatal(e)
	}
	if int64(len(value)) != old.Size() {
		t.Fatal("test must preserve file size")
	}
	if e = os.WriteFile(path, []byte(value), 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.Chtimes(path, old.ModTime(), old.ModTime()); e != nil {
		t.Fatal(e)
	}
	st, e := os.Stat(path)
	if e != nil || !st.ModTime().Equal(old.ModTime()) || st.Size() != old.Size() {
		t.Fatal("cannot simulate preserved size/mtime", e)
	}
	stamp, e := r.leader.observeIdle(t.Context(), r.lp)
	if e != nil {
		t.Fatal(e)
	}
	r.leader.rememberIdle(stamp, at)
}

func TestBackgroundExplicitAndDueScrubCatchHiddenSameSizeChange(t *testing.T) {
	r := newAutoRig(t)
	for _, dir := range []string{r.ld, r.pd} {
		syncWrite(t, dir, "note.txt", "aaaa")
	}
	r.link()
	r.set("review", "review")
	count := countBackgroundRoutes(r)
	first := r.check()
	if first.State != "up-to-date" || first.FullDue.IsZero() {
		t.Fatal(first)
	}
	seedCoarseMetadata(t, r, first.LastVerified, "bbbb")
	s := r.check()
	if s.State != "metadata-unchanged" || s.Changes != 0 || count.full.Load() != 1 {
		t.Fatal("fixture did not model the bounded stat-hint blind spot", s, count.full.Load())
	}
	r.lw.action(map[string]any{"action": "checkAuto", "profileId": r.lp.ID}, nil)
	forced := waitAutoStatus(t, r.leader, r.lp, 7*time.Second, func(s AutoStatus) bool {
		return s.State == "review" && s.Changes == 1 && s.LastVerified.After(first.LastVerified)
	})
	if count.full.Load() != 2 || forced.Manual != 1 || !forced.FullDue.IsZero() || syncRead(t, r.pd, "note.txt") != "aaaa" {
		t.Fatal("forced full didn't detect the same-size write without transferring", forced, count.full.Load())
	}
	// A new equal basis after matching explicit local edits. Schedule its
	// mandatory scrub with a near-deadline verification timestamp, so the
	// normal two-minute interval MUST be shortened by the idle scheduler.
	syncWrite(t, r.pd, "note.txt", "bbbb")
	first = r.check()
	if first.State != "up-to-date" {
		t.Fatal(first)
	}
	// Advancing the common ancestry can legitimately rotate generation and
	// token during the compare, preventing that operation from establishing
	// a negative hint. A second stable no-action compare may warm it.
	if first.FullDue.IsZero() {
		first = r.check()
	}
	if first.State != "up-to-date" || first.FullDue.IsZero() {
		t.Fatal(first)
	}
	fullBeforeDeadline := count.full.Load()
	fullDue := time.Now().Add(10 * time.Second)
	seedCoarseMetadata(t, r, fullDue.Add(-idleFullInterval(r.leader.cfg.Platform)), "cccc")
	nextRealTick(r.leader, r.lp)
	nearlyDue := waitAutoStatus(t, r.leader, r.lp, 8*time.Second, func(s AutoStatus) bool { return s.State == "metadata-unchanged" && s.FullDue.Equal(fullDue) })
	if !nearlyDue.NextCheck.Equal(fullDue) || count.full.Load() != fullBeforeDeadline {
		t.Fatal("adaptive check interval exceeded mandatory full recheck deadline", nearlyDue, count.full.Load())
	}
	// No further scheduling or user intervention. The real tick reaches the
	// bounded full-scrub deadline and must discard the same reported stamp.
	scrub := waitAutoStatus(t, r.leader, r.lp, 16*time.Second, func(s AutoStatus) bool {
		return s.State == "review" && s.Changes == 1 && s.LastVerified.After(first.LastVerified)
	})
	if count.full.Load() != fullBeforeDeadline+1 || scrub.Manual != 1 || syncRead(t, r.pd, "note.txt") != "bbbb" {
		t.Fatal("mandatory scrub was not a genuine hash verification without write", scrub, count.full.Load())
	}
	for _, a := range []*App{r.leader, r.peer} {
		j, o := jobsAndOffers(a)
		if j != 0 || o != 0 {
			t.Fatal("review-only scrub moved content", j, o)
		}
	}
}

func TestBackgroundIdleConsentGenerationAndOff(t *testing.T) {
	r := newAutoRig(t)
	for _, dir := range []string{r.ld, r.pd} {
		syncWrite(t, dir, "note", "unchanged")
	}
	r.link()
	r.set("safe", "safe")
	count := countBackgroundRoutes(r)
	first := r.check()
	if first.State != "up-to-date" || first.FullDue.IsZero() {
		t.Fatal(first)
	}
	if s := r.check(); s.State != "metadata-unchanged" {
		t.Fatal(s)
	}
	prev := sessionSet(r.leader)
	oldTargetEpoch := r.pp.AutoEpoch
	// Remote epoch changes without a content change. Never retain the old
	// Safe token as permission for the newly review-only endpoint.
	r.set("safe", "review")
	r.leader.mu.Lock()
	addr := r.leader.disk.Addresses[r.lp.PeerID]
	r.leader.mu.Unlock()
	c := r.leader.peerClient(r.lp.PeerID)
	defer c.CloseIdleConnections()
	var stale idleReply
	e := peerJSON(t.Context(), c, addr, "POST", "/v1/sync/idle", idleWire{Name: r.lp.Name, GrantID: r.pp.ID, SourceGrantID: r.lp.ID, SourceEpoch: r.lp.AutoEpoch, TargetEpoch: oldTargetEpoch}, &stale)
	var peerErr *peerHTTPError
	if !errors.As(e, &peerErr) || peerErr.Code != 403 || stale.Token != "" {
		t.Fatal("stale consent generation got a metadata hint", e, stale)
	}
	s := r.check()
	if s.State != "waiting" || count.full.Load() != 2 || s.LastVerified.Equal(first.LastVerified) || !strings.Contains(s.Message, "has not enabled safe") {
		t.Fatal("old remote consent survived", s, count.full.Load())
	}
	if sessionSet(r.leader) != prev {
		t.Fatal("disclosed review-only metadata minted a fresh automatic session")
	}
	r.set("safe", "off")
	nHint, nFull := count.hint.Load(), count.full.Load()
	s = r.check()
	if s.State != "waiting" || !strings.Contains(s.Message, "No file lists shared") || !s.LastVerified.IsZero() || !s.FullDue.IsZero() || count.hint.Load() != nHint || count.full.Load() != nFull {
		t.Fatal("off consent returned hint or metadata", s)
	}
	r.leader.idle.Lock()
	_, cached := r.leader.idle.pairs[r.lp.ID]
	r.leader.idle.Unlock()
	if cached {
		t.Fatal("Off response preserved obsolete negative evidence")
	}
	for _, a := range []*App{r.leader, r.peer} {
		j, o := jobsAndOffers(a)
		if j != 0 || o != 0 {
			t.Fatal("metadata-only permission triggered offers", j, o)
		}
	}
}
