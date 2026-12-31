package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"offlinebridge/internal/syncplan"
	"offlinebridge/internal/transfer"
)

// Opt-in reproducible benchmark of the real application, not a substitute
// for phone/desktop Wi-Fi and storage measurements. Normal test runs skip it.
// OBS: both peer TLS handlers, servers, clients, disk journals and hashing run
// in the measured process. UI staging and final independent verification are
// timed separately, not silently included in "network throughput".
func TestPerformanceTwoPeer(t *testing.T) {
	if os.Getenv("OFFLINEBRIDGE_PERF") != "1" {
		t.Skip("opt-in; set OFFLINEBRIDGE_PERF=1")
	}
	for _, tc := range []struct {
		name     string
		count    int
		fileSize int64
	}{
		{"one_64MiB", 1, 64 << 20},
		{"one_256MiB", 1, 256 << 20},
		{"256_small_files", 256, 4096},
	} {
		t.Run(tc.name, func(t *testing.T) { runPerfCase(t, tc.count, tc.fileSize) })
	}
}

type perfCounts struct {
	gets     atomic.Int64
	chunks   atomic.Int64
	finishes atomic.Int64
	offers   atomic.Int64
	controls atomic.Int64
	first    atomic.Int64
	last     atomic.Int64
}
type countingRW struct {
	http.ResponseWriter
	b *atomic.Int64
}

func (w countingRW) Write(p []byte) (int, error) {
	n, e := w.ResponseWriter.Write(p)
	w.b.Add(int64(n))
	return n, e
}
func (w countingRW) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func countedPeerServer(t *testing.T, a *App, change func(w http.ResponseWriter, r *http.Request) bool) (string, *perfCounts) {
	t.Helper()
	count := &perfCounts{}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PUT" && strings.HasSuffix(r.URL.Path, "/chunk") {
			count.chunks.Add(1)
			count.first.CompareAndSwap(0, time.Now().UnixNano())
		}
		if r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/finish") {
			count.finishes.Add(1)
			count.first.CompareAndSwap(0, time.Now().UnixNano())
		}
		if r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/v1/offer/") {
			count.gets.Add(1)
		}
		if r.Method == "POST" && r.URL.Path == "/v1/offer" {
			count.offers.Add(1)
		}
		ww := countingRW{w, &count.controls}
		if change != nil && change(ww, r) {
			return
		}
		a.handlePeer(ww, r)
		if r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/finish") {
			count.last.Store(time.Now().UnixNano())
		}
	}))
	server.TLS = a.id.ServerTLS()
	server.StartTLS()
	t.Cleanup(server.Close)
	return strings.TrimPrefix(server.URL, "https://"), count
}

// Repeated single byte block fed through io.LimitReader; test memory is not
// inflated with an in-memory copy of the large source, even for 256 MiB.
type patternReader struct {
	pattern []byte
	offset  int
}

func (r *patternReader) Read(p []byte) (int, error) {
	n := 0
	for n < len(p) {
		m := copy(p[n:], r.pattern[r.offset:])
		n += m
		r.offset = (r.offset + m) % len(r.pattern)
	}
	return n, nil
}
func stagePattern(b *browserAPI, name string, size int64, seed int) Stage {
	b.t.Helper()
	buf := make([]byte, 32*1024)
	for i := range buf {
		buf[i] = byte((i*37 + i/113 + seed*19) % 251)
	}
	hash := sha256.New()
	u := url.Values{"name": {name}, "size": {strconv.FormatInt(size, 10)}, "group": {"perf-fixture"}}
	req, err := http.NewRequest("POST", b.a.localOrigin+"/api/stage?"+u.Encode(), io.TeeReader(io.LimitReader(&patternReader{pattern: buf}, size), hash))
	if err != nil {
		b.t.Fatal(err)
	}
	req.ContentLength = size
	req.Header.Set("Origin", b.a.localOrigin)
	req.Header.Set("Content-Type", "application/octet-stream")
	r, err := b.client.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer r.Body.Close()
	if r.StatusCode != 201 {
		raw, _ := io.ReadAll(r.Body)
		b.t.Fatalf("stage %d: %s", r.StatusCode, raw)
	}
	var st Stage
	if err = json.NewDecoder(r.Body).Decode(&st); err != nil {
		b.t.Fatal(err)
	}
	if st.SHA256 != hex.EncodeToString(hash.Sum(nil)) {
		b.t.Fatal("fixture staging hash mismatch")
	}
	return st
}

type memoryProbe struct {
	mu                sync.Mutex
	peakRSS, peakHeap uint64
}

func linuxRSS() uint64 {
	data, _ := os.ReadFile("/proc/self/status")
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "VmRSS:") {
			f := strings.Fields(line)
			if len(f) >= 2 {
				n, _ := strconv.ParseUint(f[1], 10, 64)
				return n * 1024
			}
		}
	}
	return 0
}
func (p *memoryProbe) sample() {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	rss := linuxRSS()
	p.mu.Lock()
	if p.peakRSS < rss {
		p.peakRSS = rss
	}
	if p.peakHeap < m.HeapAlloc {
		p.peakHeap = m.HeapAlloc
	}
	p.mu.Unlock()
}
func processTicks() uint64 {
	// /proc/self/stat utime and stime fields are 14,15. Comm may contain spaces.
	b, e := os.ReadFile("/proc/self/stat")
	if e != nil {
		return 0
	}
	p := strings.LastIndex(string(b), ") ")
	if p < 0 {
		return 0
	}
	fields := strings.Fields(string(b[p+2:]))
	if len(fields) < 13 {
		return 0
	}
	u, _ := strconv.ParseUint(fields[11], 10, 64)
	s, _ := strconv.ParseUint(fields[12], 10, 64)
	return u + s
}
func runPerfCase(t *testing.T, files int, size int64) {
	t.Helper()
	a := startTestApp(t, "Perf sender", "", "")
	b := startTestApp(t, "Perf receiver", "", "")
	aa, bb := browser(t, a), browser(t, b)
	pairApps(t, a, b, aa, bb)
	addr, counts := countedPeerServer(t, b, nil)
	aa.action(map[string]any{"action": "updateAddress", "peerId": b.id.Local().ID, "address": addr}, nil)
	aa.client.Timeout = 3 * time.Minute
	bb.client.Timeout = 3 * time.Minute
	stagingStart := time.Now()
	ids := make([]string, 0, files)
	staged := make([]Stage, 0, files)
	for i := 0; i < files; i++ {
		s := stagePattern(aa, fmt.Sprintf("bench/%04d.bin", i), size, i)
		ids = append(ids, s.ID)
		staged = append(staged, s)
	}
	stagingSeconds := time.Since(stagingStart).Seconds()
	var j SendJob
	aa.action(map[string]any{"action": "send", "peerId": b.id.Local().ID, "files": ids}, &j)
	var rid string
	waitFor(t, 12*time.Second, func() bool {
		for _, r := range b.rx.List() {
			if r.Status == "pending" {
				rid = r.ID
				return true
			}
		}
		return false
	}, "bench pending")
	runtime.GC()
	var memStart, memEnd runtime.MemStats
	runtime.ReadMemStats(&memStart)
	rssStart := linuxRSS()
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	m := memoryProbe{}
	go func() {
		defer close(done)
		tick := time.NewTicker(15 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				m.sample()
			}
		}
	}()
	defer func() { stop(); <-done }()
	ticksHz := float64(0)
	if s, e := exec.Command("getconf", "CLK_TCK").Output(); e == nil {
		n, _ := strconv.Atoi(strings.TrimSpace(string(s)))
		ticksHz = float64(n)
	}
	ticksStart := processTicks()
	accepted := time.Now()
	bb.action(map[string]any{"action": "accept", "id": rid}, nil)
	waitFor(t, 4*time.Minute, func() bool {
		job, _, _ := a.getJob(j.ID)
		if job.Status == "paused" || job.Status == "cancelled" || job.Status == "rejected" {
			t.Fatalf("send became %s: %s", job.Status, job.Error)
		}
		return job.Status == "completed"
	}, "performance transfer completion")
	elapsed := time.Since(accepted).Seconds()
	stop()
	<-done
	m.sample()
	runtime.ReadMemStats(&memEnd)
	ticksEnd := processTicks()
	active := float64(counts.last.Load()-counts.first.Load()) / 1e9
	totalBytes := int64(files) * size
	for _, s := range staged {
		f, e := os.Open(filepath.Join(b.cfg.ReceiveRoot, filepath.FromSlash(s.Path)))
		if e != nil {
			t.Fatal(e)
		}
		h := sha256.New()
		n, e := io.Copy(h, f)
		f.Close()
		if e != nil || n != s.Size || hex.EncodeToString(h.Sum(nil)) != s.SHA256 {
			t.Fatalf("stored hash mismatch for %s", s.Path)
		}
	}
	ms := 1. / (1 << 20)
	result := map[string]any{
		"files": files, "bytes": totalBytes, "staging_s": stagingSeconds, "approve_to_complete_s": elapsed, "active_s": active, "wire_MiB_s": float64(totalBytes) * ms / active,
		"status_GETs": counts.gets.Load(), "offer_POSTs": counts.offers.Load(), "chunk_PUTs": counts.chunks.Load(), "finish_POSTs": counts.finishes.Load(), "control_body_bytes": counts.controls.Load(),
		"process_RSS_baseline_MiB": float64(rssStart) * ms, "process_RSS_peak_MiB": float64(m.peakRSS) * ms, "go_heap_peak_MiB": float64(m.peakHeap) * ms, "go_total_alloc_delta_MiB": float64(memEnd.TotalAlloc-memStart.TotalAlloc) * ms,
		"go_GC_count": memEnd.NumGC - memStart.NumGC, "runtime": runtime.Version(), "gomaxprocs": runtime.GOMAXPROCS(0), "platform": runtime.GOOS + "/" + runtime.GOARCH, "verified_after_transfer": files,
	}
	if ticksHz > 0 {
		result["process_CPU_s"] = float64(ticksEnd-ticksStart) / ticksHz
	}
	raw, _ := json.Marshal(result)
	t.Logf("PERF %s", raw)
}

// A peer may commit data and lose the reply. Simulate lost offer, chunk and
// finish ACKs *after* executing the real receiver handler. Recovery must ask
// for authoritative state, never duplicate an offer or replay whole files.
func TestSenderRecoversLostAcknowledgments(t *testing.T) {
	a := startTestApp(t, "Sender", "", "")
	b := startTestApp(t, "Receiver", "", "")
	aa, bb := browser(t, a), browser(t, b)
	pairApps(t, a, b, aa, bb)
	var lostOffer, lostChunk, lostFinish atomic.Bool
	addr, counts := countedPeerServer(t, b, func(w http.ResponseWriter, r *http.Request) bool {
		lost := false
		switch {
		case r.Method == "POST" && r.URL.Path == "/v1/offer":
			lost = lostOffer.CompareAndSwap(false, true)
		case r.Method == "PUT" && strings.HasSuffix(r.URL.Path, "/chunk"):
			lost = lostChunk.CompareAndSwap(false, true)
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/finish"):
			lost = lostFinish.CompareAndSwap(false, true)
		}
		if !lost {
			return false
		}
		rr := httptest.NewRecorder()
		b.handlePeer(rr, r)
		if rr.Code < 200 || rr.Code >= 300 {
			t.Errorf("receiver did not commit before lost ACK: %s %d", r.URL.Path, rr.Code)
		}
		http.Error(w, "temporary lost response", 503)
		return true
	})
	aa.action(map[string]any{"action": "updateAddress", "peerId": b.id.Local().ID, "address": addr}, nil)
	st := stagePattern(aa, "lost-ack.bin", int64(chunkSize*2+317), 3)
	var j SendJob
	aa.action(map[string]any{"action": "send", "peerId": b.id.Local().ID, "files": []string{st.ID}}, &j)
	var rid string
	waitFor(t, 5*time.Second, func() bool {
		rs := b.rx.List()
		if len(rs) == 0 {
			return false
		}
		rid = rs[0].ID
		return true
	}, "first committed offer")
	bb.action(map[string]any{"action": "accept", "id": rid}, nil)
	waitFor(t, 12*time.Second, func() bool { j, _, _ := a.getJob(j.ID); return j.Status == "completed" }, "retry completion")
	if len(b.rx.List()) != 1 || counts.offers.Load() != 2 {
		t.Fatalf("retry created duplicate offer: count=%d attempts=%d", len(b.rx.List()), counts.offers.Load())
	}
	if counts.chunks.Load() != 3 || counts.finishes.Load() != 1 {
		t.Fatalf("unnecessary payload replay: chunks=%d finish=%d", counts.chunks.Load(), counts.finishes.Load())
	}
	if !lostOffer.Load() || !lostChunk.Load() || !lostFinish.Load() {
		t.Fatal("fixture did not intercept all acknowledgments")
	}
	independentFileHash(t, filepath.Join(b.cfg.ReceiveRoot, "lost-ack.bin"), st)
}
func independentFileHash(t *testing.T, path string, expected Stage) {
	t.Helper()
	f, e := os.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	h := sha256.New()
	n, e := io.Copy(h, f)
	if e != nil || n != expected.Size || hex.EncodeToString(h.Sum(nil)) != expected.SHA256 {
		t.Fatalf("received bytes mismatch for %s", expected.Path)
	}
}
func TestSenderProcessRestartFromReceiverOffset(t *testing.T) {
	dir := t.TempDir()
	a := startTestApp(t, "Sender", dir, "")
	b := startTestApp(t, "Receiver", "", "")
	aa, bb := browser(t, a), browser(t, b)
	pairApps(t, a, b, aa, bb)
	second := make(chan struct{})
	gate := make(chan struct{})
	var once, unblock sync.Once
	release := func() { unblock.Do(func() { close(gate) }) }
	defer release()
	addr, counts := countedPeerServer(t, b, func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method == "PUT" && r.URL.Query().Get("offset") == strconv.Itoa(chunkSize) {
			stall := false
			once.Do(func() { close(second); stall = true })
			if stall {
				select {
				case <-r.Context().Done():
					return true
				case <-gate:
					return false
				}
			}
		}
		return false
	})
	aa.action(map[string]any{"action": "updateAddress", "peerId": b.id.Local().ID, "address": addr}, nil)
	st := stagePattern(aa, "restart.bin", int64(chunkSize*3+29), 5)
	var send SendJob
	aa.action(map[string]any{"action": "send", "peerId": b.id.Local().ID, "files": []string{st.ID}}, &send)
	var rid string
	waitFor(t, 5*time.Second, func() bool {
		o := b.rx.List()
		if len(o) == 1 {
			rid = o[0].ID
			return true
		}
		return false
	}, "offer")
	bb.action(map[string]any{"action": "accept", "id": rid}, nil)
	select {
	case <-second:
	case <-time.After(6 * time.Second):
		t.Fatal("sender did not reach second chunk")
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	release()
	p, _ := b.rx.Get(rid)
	if p.Progress["restart.bin"].Offset != chunkSize {
		t.Fatalf("expected one durable chunk, got %d", p.Progress["restart.bin"].Offset)
	}
	restarted := startTestApp(t, "Sender", dir, "")
	ra := browser(t, restarted)
	j, _, ok := restarted.getJob(send.ID)
	if !ok || j.Status != "paused" || j.RemoteID != rid {
		t.Fatalf("sender did not recover paused job: %+v", j)
	}
	ra.action(map[string]any{"action": "retry", "id": send.ID}, nil)
	waitFor(t, 12*time.Second, func() bool { j, _, _ := restarted.getJob(send.ID); return j.Status == "completed" }, "sender restart")
	if counts.offers.Load() != 1 || len(b.rx.List()) != 1 {
		t.Fatal("duplicate offer after sender restart")
	}
	if counts.chunks.Load() != 5 {
		t.Fatalf("unexpected number of chunks after reconnect, got %d want 5", counts.chunks.Load())
	}
	independentFileHash(t, filepath.Join(b.cfg.ReceiveRoot, st.Path), st)
}
func TestSenderRateAndConfirmation(t *testing.T) {
	a := startTestApp(t, "Capped", "", "")
	b := startTestApp(t, "Receiver", "", "")
	aa, bb := browser(t, a), browser(t, b)
	pairApps(t, a, b, aa, bb)
	addr, counts := countedPeerServer(t, b, nil)
	aa.action(map[string]any{"action": "updateAddress", "peerId": b.id.Local().ID, "address": addr}, nil)
	aa.action(map[string]any{"action": "settings", "sendLimitKiB": 256}, nil)
	st := stagePattern(aa, "capped", 512<<10, 12)
	var job SendJob
	aa.action(map[string]any{"action": "send", "peerId": b.id.Local().ID, "files": []string{st.ID}}, &job)
	var rid string
	waitFor(t, 4*time.Second, func() bool {
		rs := b.rx.List()
		if len(rs) > 0 {
			rid = rs[0].ID
			return true
		}
		return false
	}, "rate offer")
	bb.action(map[string]any{"action": "accept", "id": rid}, nil)
	waitFor(t, 10*time.Second, func() bool { j, _, _ := a.getJob(job.ID); return j.Status == "completed" }, "capped transfer")
	duration := time.Duration(counts.last.Load() - counts.first.Load())
	if duration < 1850*time.Millisecond {
		t.Fatalf("rate cap not effective: 512KiB at 256KiB/s finished in %v", duration)
	}
	independentFileHash(t, filepath.Join(b.cfg.ReceiveRoot, st.Path), st)
}
func TestSenderQueuePerPeerAndCancel(t *testing.T) {
	a := startTestApp(t, "Sender", "", "")
	b := startTestApp(t, "Receiver", "", "")
	aa, bb := browser(t, a), browser(t, b)
	pairApps(t, a, b, aa, bb)
	ids := []string{}
	for i := 0; i < 4; i++ {
		s := aa.stage(fmt.Sprintf("wait_%d", i), []byte{byte(i)})
		var j SendJob
		aa.action(map[string]any{"action": "send", "peerId": b.id.Local().ID, "files": []string{s.ID}}, &j)
		ids = append(ids, j.ID)
	}
	// The receiver persists its offer before its HTTP response can make the
	// sender transition from queued to waiting. Observe both sides, not that
	// harmless intermediate state. Still reject any oversubscription immediately.
	waitFor(t, 5*time.Second, func() bool {
		offered := len(b.rx.List())
		a.mu.Lock()
		queued, waiting := 0, 0
		for _, j := range a.disk.Jobs {
			switch j.Status {
			case "queued":
				queued++
			case "waiting":
				waiting++
			}
		}
		running := len(a.running)
		a.mu.Unlock()
		if offered > 2 || running > 2 {
			t.Fatalf("per-peer admission limit exceeded: offers=%d running=%d", offered, running)
		}
		return offered == 2 && running == 2 && queued == 2 && waiting == 2
	}, "two offers acknowledged by the sender and two still queued")
	aa.action(map[string]any{"action": "cancel", "id": ids[0]}, nil)
	waitFor(t, 5*time.Second, func() bool { return len(b.rx.List()) >= 3 }, "third job advances")
	j, _, _ := a.getJob(ids[0])
	if j.Status != "cancelled" {
		t.Fatal("terminal cancellation overwritten")
	}
	for _, id := range ids[1:] {
		aa.action(map[string]any{"action": "cancel", "id": id}, nil)
	}
}
func TestSenderRejectsFalseCompletion(t *testing.T) {
	f := transfer.File{Path: "note", Size: 3, SHA256: strings.Repeat("a", 64)}
	j := diskJob{SendJob: SendJob{Files: []transfer.File{f}}}
	o := transfer.Offer{ID: strings.Repeat("c", 32), Status: "completed", Files: []transfer.File{f}, Progress: map[string]transfer.Progress{"note": {Offset: 3, Done: false}}}
	if validateRemoteOffer(j, o) == nil {
		t.Fatal("accepted completion without verified file receipt")
	}
	o.Progress["note"] = transfer.Progress{Offset: 2, Done: true}
	if validateRemoteOffer(j, o) == nil {
		t.Fatal("accepted incomplete byte count")
	}
	o.Progress["note"] = transfer.Progress{Offset: 3, Done: true}
	if validateRemoteOffer(j, o) != nil {
		t.Fatal("rejected consistent final receipt")
	}
}
func TestSenderSafeStagingCleanup(t *testing.T) {
	a := startTestApp(t, "Stage", "", "")
	aa := browser(t, a)
	draft := aa.stage("draft.txt", []byte("draft"))
	done := aa.stage("done.txt", []byte("done"))
	active := aa.stage("active.txt", []byte("active"))
	// Synthetic job references exercise cleanup independent of peer acceptance.
	a.mu.Lock()
	a.disk.Jobs["done"] = diskJob{SendJob: SendJob{ID: "done", Status: "completed"}, StageIDs: []string{done.ID, active.ID}}
	a.disk.Jobs["paused"] = diskJob{SendJob: SendJob{ID: "paused", Status: "paused"}, StageIDs: []string{active.ID}}
	a.mu.Unlock()
	n, size, err := a.clearFinishedStaging()
	if err != nil || n != 1 || size != 4 {
		t.Fatalf("unexpected cleanup: n=%d bytes=%d err=%v", n, size, err)
	}
	root := filepath.Join(a.cfg.StateDir, "staging")
	for _, id := range []string{draft.ID, active.ID} {
		if _, err := os.Stat(filepath.Join(root, id)); err != nil {
			t.Fatal("draft or resumable copy deleted")
		}
	}
	if _, err := os.Stat(filepath.Join(root, done.ID)); !os.IsNotExist(err) {
		t.Fatal("finished private copy not removed")
	}
	foreign := randomID()
	if err := os.WriteFile(filepath.Join(root, foreign), []byte("unknown"), 0600); err != nil {
		t.Fatal(err)
	}
	orphan := randomID()
	rr, err := a.stageRoot()
	if err != nil {
		t.Fatal(err)
	}
	if err = createStageMarker(rr, orphan, false); err != nil {
		rr.Close()
		t.Fatal(err)
	}
	f, err := rr.OpenFile(orphan, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		rr.Close()
		t.Fatal(err)
	}
	if _, err = f.WriteString("interrupted"); err != nil {
		t.Fatal(err)
	}
	f.Close()
	rr.Close()
	// Simulate crash after payload+index publication, before journal removal.
	r, err := a.stageRoot()
	if err != nil {
		t.Fatal(err)
	}
	if err = createStageMarker(r, draft.ID, false); err != nil {
		t.Fatal(err)
	}
	r.Close()
	if err = a.cleanStagingAfterRestart(); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(root, orphan)); !os.IsNotExist(err) {
		t.Fatal("registered orphan not cleaned")
	}
	if _, err = os.Stat(filepath.Join(root, foreign)); err != nil {
		t.Fatal("unowned file was deleted")
	}
	if _, err = os.Stat(filepath.Join(root, draft.ID)); err != nil {
		t.Fatal("indexed draft removed after partial commit")
	}
	if err = a.reserveStage(maxStagedBytes, 1); err == nil {
		a.releaseStage(maxStagedBytes, 1)
		t.Fatal("impossible disk reservation accepted")
	}
}

func TestSenderCorruptSnapshotStopsBeforeRepeatingFile(t *testing.T) {
	a := startTestApp(t, "Sender", "", "")
	b := startTestApp(t, "Receiver", "", "")
	aa, bb := browser(t, a), browser(t, b)
	pairApps(t, a, b, aa, bb)
	addr, count := countedPeerServer(t, b, nil)
	aa.action(map[string]any{"action": "updateAddress", "peerId": b.id.Local().ID, "address": addr}, nil)
	st := aa.stage("scratch.txt", []byte("original"))
	// Controlled media-corruption fixture of the application's own private
	// staged copy, not the selected source or the receiver's user folder.
	if e := os.WriteFile(filepath.Join(a.cfg.StateDir, "staging", st.ID), []byte("damaged!"), 0600); e != nil {
		t.Fatal(e)
	}
	j, e := a.newSend(b.id.Local().ID, []string{st.ID}, "", "", nil)
	if e != nil {
		t.Fatal(e)
	}
	var id string
	waitFor(t, 5*time.Second, func() bool {
		os := b.rx.List()
		if len(os) == 1 {
			id = os[0].ID
			return true
		}
		return false
	}, "staged offer")
	bb.action(map[string]any{"action": "accept", "id": id}, nil)
	waitFor(t, 8*time.Second, func() bool {
		j, _, _ := a.getJob(j.ID)
		return j.Status == "paused" && strings.Contains(j.Error, "select the original")
	}, "safe stop on private snapshot corruption")
	if count.chunks.Load() != 1 || count.finishes.Load() != 1 {
		t.Fatalf("corrupt snapshot retransmitted: chunks=%d finishes=%d", count.chunks.Load(), count.finishes.Load())
	}
	if _, e := os.Stat(filepath.Join(b.cfg.ReceiveRoot, st.Path)); !os.IsNotExist(e) {
		t.Fatal("receiver published corrupt bytes", e)
	}
}
func TestSenderCompactPendingNeverImpliedApproval(t *testing.T) {
	a := startTestApp(t, "Sender", "", "")
	b := startTestApp(t, "Receiver", "", "")
	aa, bb := browser(t, a), browser(t, b)
	pairApps(t, a, b, aa, bb)
	var compact atomic.Int64
	var bad atomic.Bool
	var approvalStarted, earlyData atomic.Bool
	var staged []Stage
	addr, count := countedPeerServer(t, b, func(w http.ResponseWriter, q *http.Request) bool {
		if (q.Method == "PUT" && strings.HasSuffix(q.URL.Path, "/chunk")) ||
			(q.Method == "POST" && strings.HasSuffix(q.URL.Path, "/finish")) {
			offerID, _, _ := strings.Cut(strings.TrimPrefix(q.URL.Path, "/v1/offer/"), "/")
			receipt, exists := b.rx.Get(offerID)
			if !approvalStarted.Load() || !exists || receipt.Status != transfer.StatusApproved && receipt.Status != transfer.StatusCompleted {
				earlyData.Store(true)
			}
		}
		if q.Method != "GET" || q.URL.Query().Get("wait") != "pending" {
			return false
		}
		res := httptest.NewRecorder()
		b.handlePeer(res, q)
		var fields map[string]any
		if e := json.Unmarshal(res.Body.Bytes(), &fields); e != nil {
			bad.Store(true)
		}
		if fields["status"] == "pending" {
			compact.Add(1)
			if len(fields) != 3 || fields["peerId"] != a.id.Local().ID || len(res.Body.Bytes()) > 200 {
				bad.Store(true)
			}
		}
		w.WriteHeader(res.Code)
		_, _ = w.Write(res.Body.Bytes())
		return true
	})
	aa.action(map[string]any{"action": "updateAddress", "peerId": b.id.Local().ID, "address": addr}, nil)
	var ids []string
	for i := 0; i < 32; i++ {
		st := aa.stage(fmt.Sprintf("report/%02d-%s.txt", i, strings.Repeat("a", 70)), []byte("a"))
		ids = append(ids, st.ID)
		staged = append(staged, st)
	}
	j, e := a.newSend(b.id.Local().ID, ids, "", "", nil)
	if e != nil {
		t.Fatal(e)
	}
	waitFor(t, 5*time.Second, func() bool { return compact.Load() >= 2 }, "two sub-200-byte verified still-pending replies")
	if bad.Load() || earlyData.Load() || count.chunks.Load() != 0 || count.finishes.Load() != 0 {
		t.Fatalf("conditional preview transmitted bytes or disclosed manifest: bad=%v early=%v chunks=%d finishes=%d", bad.Load(), earlyData.Load(), count.chunks.Load(), count.finishes.Load())
	}
	offers := b.rx.List()
	if len(offers) != 1 || offers[0].Status != transfer.StatusPending {
		t.Fatal("receiver should have exactly one unapproved offer")
	}
	offerID := offers[0].ID
	for _, st := range staged {
		if p := offers[0].Progress[st.Path]; p.Offset != 0 || p.Done {
			t.Fatal("receiver recorded data before approval")
		}
		if _, err := os.Lstat(filepath.Join(b.cfg.ReceiveRoot, filepath.FromSlash(st.Path))); !os.IsNotExist(err) {
			t.Fatal("receiver published a file before approval", err)
		}
	}
	approvalStarted.Store(true)
	bb.action(map[string]any{"action": "accept", "id": offerID}, nil)

	// This is an approval/integrity test, not the throughput benchmark:
	// the 32 files each require durable offset, publication intent and
	// receipt commits, plus their data/parent-directory syncs. The old 9s
	// total was unreliable on native Intel macOS CI. Bound the complete
	// approved transfer and also fail a stalled transfer
	// after 12s without newly committed receiver progress.
	approvedAt := time.Now()
	deadline := approvedAt.Add(45 * time.Second)
	lastAdvance := approvedAt
	var highWater int64
	for {
		x, _, exists := a.getJob(j.ID)
		rec, found := b.rx.Get(offerID)
		var committedBytes int64
		var finalized int
		for _, p := range rec.Progress {
			committedBytes += p.Offset
			if p.Done {
				finalized++
			}
		}
		progress := committedBytes + int64(finalized)
		if progress > highWater {
			highWater = progress
			lastAdvance = time.Now()
		}
		if bad.Load() || earlyData.Load() || progress < highWater ||
			count.chunks.Load() > int64(len(staged)) || count.finishes.Load() > int64(len(staged)) {
			t.Fatalf("approval/transfer invariant violated: bad=%v early=%v bytes=%d finalized=%d chunks=%d finishes=%d", bad.Load(), earlyData.Load(), committedBytes, finalized, count.chunks.Load(), count.finishes.Load())
		}
		if !found || !exists || x.Status == "paused" || x.Status == "cancelled" || x.Status == "rejected" ||
			rec.Status == transfer.StatusCancelled || rec.Status == transfer.StatusRejected {
			t.Fatalf("approved transfer failed: sender=%q error=%q receiver=%q bytes=%d finalized=%d chunks=%d finishes=%d", x.Status, x.Error, rec.Status, committedBytes, finalized, count.chunks.Load(), count.finishes.Load())
		}
		if x.Status == "completed" {
			if rec.Status != transfer.StatusCompleted || finalized != len(staged) || committedBytes != int64(len(staged)) {
				t.Fatalf("false completion: receiver=%q bytes=%d finalized=%d", rec.Status, committedBytes, finalized)
			}
			for _, st := range staged {
				sp, rp := x.Progress[st.Path], rec.Progress[st.Path]
				if !sp.Done || !rp.Done || sp.Offset != st.Size || rp.Offset != st.Size || rp.PublishedPath != st.Path {
					t.Fatalf("missing or incorrect authoritative receipt for %q", st.Path)
				}
				independentFileHash(t, filepath.Join(b.cfg.ReceiveRoot, filepath.FromSlash(st.Path)), st)
			}
			break
		}
		now := time.Now()
		if !now.Before(deadline) || now.Sub(lastAdvance) >= 12*time.Second {
			t.Fatalf("approved transfer did not progress and confirm: elapsed=%v idle=%v sender=%q error=%q receiver=%q bytes=%d finalized=%d chunks=%d finishes=%d gets=%d", now.Sub(approvedAt), now.Sub(lastAdvance), x.Status, x.Error, rec.Status, committedBytes, finalized, count.chunks.Load(), count.finishes.Load(), count.gets.Load())
		}
		time.Sleep(30 * time.Millisecond)
	}
	if bad.Load() || earlyData.Load() || count.chunks.Load() != int64(len(staged)) || count.finishes.Load() != int64(len(staged)) || len(b.rx.List()) != 1 {
		t.Fatalf("missing, unapproved or duplicate file requests: bad=%v early=%v chunks=%d finishes=%d", bad.Load(), earlyData.Load(), count.chunks.Load(), count.finishes.Load())
	}
	t.Logf("all %d individually durable files confirmed after approval in %v", len(staged), time.Since(approvedAt))
}

func TestSenderExactAncestorsAndLegacyPause(t *testing.T) {
	a := syncF("old.md", "base")
	fs := []transfer.File{{Path: a.Path, Size: a.Size, SHA256: a.SHA256}, {Path: "new.md", Size: 3, SHA256: strings.Repeat("a", 64)}}
	correct := map[string]*syncplan.File{a.Path: &a, "new.md": nil}
	if e := validateSendAncestors(fs, correct); e != nil {
		t.Fatal(e)
	}
	mismatch := a
	mismatch.Path = "unrelated"
	upper := a
	upper.SHA256 = strings.ToUpper(a.SHA256)
	badSize := a
	badSize.Size = -1
	cases := []map[string]*syncplan.File{
		nil, {}, {"old.md": &a}, {"old.md": &a, "other.md": nil}, {"old.md": nil, "new.md": nil, "extra.md": nil}, {"old.md": &mismatch, "new.md": nil}, {"old.md": &upper, "new.md": nil}, {"old.md": &badSize, "new.md": nil},
	}
	for i, test := range cases {
		if e := validateSendAncestors(fs, test); e == nil {
			t.Fatalf("invalid lineage passed case %d", i)
		}
	}
	if e := validateSendAncestors([]transfer.File{fs[0], fs[0]}, correct); e == nil {
		t.Fatal("duplicate selected path allowed an unused ancestor map entry")
	}
	absent := cloneSendAncestors(correct)
	correct[a.Path].SHA256 = strings.Repeat("b", 64)
	if absent[a.Path].SHA256 == correct[a.Path].SHA256 {
		t.Fatal("ancestor copy shares values")
	}
	if v, ok := absent["new.md"]; !ok || v != nil {
		t.Fatal("explicit absent ancestor changed")
	}
	r := newAutoRig(t)
	r.link()
	st := r.lw.stage("old.md", []byte("content"))
	if _, e := r.leader.newSendSync(r.peer.id.Local().ID, []string{st.ID}, "", r.lp.Name, nil, r.pp.ID, nil, nil); e == nil {
		t.Fatal("sync offer admitted without ancestry")
	}
	if _, e := r.leader.newSend(r.peer.id.Local().ID, []string{st.ID}, "", r.lp.Name, nil, r.pp.ID); e == nil {
		t.Fatal("ordinary API bypassed ancestry requirement")
	}
	j := SendJob{ID: randomID(), PeerID: r.lp.PeerID, Profile: r.lp.Name, ProfileID: r.lp.ID, RemoteGrantID: r.pp.ID, Status: "paused", Direction: "outgoing", CreatedAt: time.Now(), UpdatedAt: time.Now(), Files: []transfer.File{{Path: st.Path, Size: st.Size, SHA256: st.SHA256}}, Progress: map[string]transfer.Progress{}}
	r.leader.mu.Lock()
	r.leader.disk.Jobs[j.ID] = diskJob{SendJob: j, StageIDs: []string{st.ID}}
	e := r.leader.saveLocked()
	r.leader.mu.Unlock()
	if e != nil {
		t.Fatal(e)
	}
	if e = r.leader.retrySend(j.ID); e == nil || !strings.Contains(e.Error(), "legacy folder transfer lacks exact offered ancestry") {
		t.Fatal("legacy job not safely paused", e)
	}
	if offers := r.peer.rx.List(); len(offers) != 0 {
		t.Fatal("invalid old job was silently resent")
	}
}

// The remote committed the very first offer but its acknowledgement was lost.
// A legitimate later common checkpoint changes while the offer is outstanding;
// retries, including an actual app shutdown/start, must NOT rebase its metadata.
func TestSenderAncestryImmutableAcrossRetryAndRestart(t *testing.T) {
	r := newAutoRig(t)
	for _, root := range []string{r.ld, r.pd} {
		syncWrite(t, root, "old.md", "initial common bytes")
	}
	r.link()
	base := syncF("old.md", "initial common bytes")
	st1 := r.lw.stage("old.md", []byte("old queued revision"))
	st2 := r.lw.stage("new.md", []byte("new queued file"))
	anc := map[string]*syncplan.File{"old.md": &base, "new.md": nil}
	want := cloneSendAncestors(anc)
	var n atomic.Int64
	var resume atomic.Bool
	var malformed atomic.Bool
	addr, counts := countedPeerServer(t, r.peer, func(w http.ResponseWriter, q *http.Request) bool {
		if q.Method != "POST" || q.URL.Path != "/v1/offer" {
			return false
		}
		raw, e := io.ReadAll(io.LimitReader(q.Body, maxJSON+1))
		if e != nil {
			malformed.Store(true)
			return false
		}
		q.Body = io.NopCloser(strings.NewReader(string(raw)))
		var in offerWire
		if e = json.Unmarshal(raw, &in); e != nil || !sameTestAncestors(in.Ancestors, want) {
			malformed.Store(true)
		}
		res := httptest.NewRecorder()
		r.peer.handlePeer(res, q)
		if res.Code != 200 && res.Code != 201 {
			malformed.Store(true)
		}
		n.Add(1)
		if !resume.Load() {
			http.Error(w, "fixture lost offer acknowledgement", 503)
			return true
		}
		w.WriteHeader(res.Code)
		_, _ = w.Write(res.Body.Bytes())
		return true
	})
	r.lw.action(map[string]any{"action": "updateAddress", "peerId": r.peer.id.Local().ID, "address": addr}, nil)
	j, e := r.leader.newSendSync(r.peer.id.Local().ID, []string{st1.ID, st2.ID}, "", r.lp.Name, nil, r.pp.ID, anc, nil)
	if e != nil {
		t.Fatal(e)
	}
	// The input map and returned view are not the authoritative copy.
	anc["old.md"].SHA256 = strings.Repeat("c", 64)
	delete(anc, "new.md")
	j.Ancestors["old.md"].Size = 99
	delete(j.Ancestors, "new.md")
	waitFor(t, 6*time.Second, func() bool { return n.Load() >= 1 && len(r.peer.rx.List()) == 1 }, "first committed pinned offer with missing ACK")
	if e = r.leader.Close(); e != nil {
		t.Fatal(e)
	}
	received := r.peer.rx.List()
	if len(received) != 1 {
		t.Fatal("unexpected offer count", len(received))
	}
	o := received[0]
	if malformed.Load() {
		t.Fatal("outbound immutable ancestry or admission was invalid")
	}
	// Legitimately advanced common state; it may not reinterpret the old offer.
	advanced := syncF("old.md", "mutually confirmed later bytes")
	for _, dir := range []string{r.ld, r.pd} {
		syncWrite(t, dir, "old.md", "mutually confirmed later bytes")
	}
	shared := syncplan.Snapshot{advanced.Path: advanced}
	if e = r.peer.saveBaseline(r.pp, shared); e != nil {
		t.Fatal(e)
	}
	restarted := startTestApp(t, "Sender restarts", r.leader.cfg.StateDir, "")
	local, _ := restarted.getProfile(r.lp.ID)
	if e = restarted.saveBaseline(local, shared); e != nil {
		t.Fatal(e)
	}
	got, _, ok := restarted.getJob(j.ID)
	if !ok || got.Status != "paused" || got.RemoteID != "" || !sameTestAncestors(got.Ancestors, want) {
		t.Fatalf("lost frozen job on restart: %+v", got)
	}
	resume.Store(true)
	if e = restarted.retrySend(j.ID); e != nil {
		t.Fatal(e)
	}
	waitFor(t, 5*time.Second, func() bool { x, _, _ := restarted.getJob(j.ID); return x.RemoteID == o.ID }, "same remote offer ID recovered, not a new offer")
	if e = r.peer.approveReceive(o.ID, ""); e != nil {
		t.Fatal(e)
	}
	waitFor(t, 7*time.Second, func() bool { x, _, _ := restarted.getJob(j.ID); return x.Status == "completed" }, "verified transfer after restart")
	if malformed.Load() || len(r.peer.rx.List()) != 1 || counts.offers.Load() < 2 {
		t.Fatal("restart altered ancestry or duplicated receiver offer")
	}
	r.peer.mu.Lock()
	pair, ok := r.peer.disk.SyncAncestors[o.ID]["old.md"]
	r.peer.mu.Unlock()
	if !ok || pair.Sender == nil || pair.Receiver == nil || *pair.Sender != *want["old.md"] || *pair.Receiver != *want["old.md"] {
		t.Fatalf("receiver silently recomputed admitted ancestor after baseline advance: %+v", pair)
	}
}
func sameTestAncestors(a, b map[string]*syncplan.File) bool {
	if len(a) != len(b) || (a == nil) != (b == nil) {
		return false
	}
	for p, f := range a {
		y, ok := b[p]
		if !ok || !fileEqual(f, y) {
			return false
		}
	}
	return true
}
