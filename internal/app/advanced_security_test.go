package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"offlinebridge/internal/syncplan"
	"offlinebridge/internal/transfer"
)

// A deliberately stalled real TLS upload must be interrupted by withdrawing
// automatic consent, not by the request's normal five-second client timeout
// or the server's two-minute read timeout. No partial bytes may be published.
func TestAutoSecuritySlowInFlightChunkCancelledOnOff(t *testing.T) {
	f := autoFixture(t)
	f.bind(t)
	f.setMode(t, "safe")
	answer := f.compare(t)
	o, permit, _ := f.admit(t, answer, syncF("new.txt", "new remote bytes"))
	current, _ := f.a.rx.Get(o.ID)
	if current.Status == transfer.StatusPending {
		if e := f.a.approveReceiveAuto(o.ID, permit); e != nil {
			current, _ = f.a.rx.Get(o.ID)
			if current.Status != transfer.StatusApproved {
				t.Fatal(e)
			}
		}
	}
	web := browser(t, f.a)
	reader, writer := io.Pipe()
	defer writer.Close()
	req, e := http.NewRequest("PUT", f.base+chunkURL(o.ID, "new.txt", 0), reader)
	if e != nil {
		t.Fatal(e)
	}
	req.ContentLength = int64(len("new remote bytes"))
	req.Header.Set("Content-Type", "application/octet-stream")
	requestDone := make(chan int, 1)
	go func() {
		resp, e := f.client.Do(req)
		if e != nil {
			requestDone <- 0
			return
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		requestDone <- resp.StatusCode
	}()
	sent := make(chan struct{})
	go func() { _, _ = writer.Write([]byte("n")); close(sent) }()
	select {
	case <-sent:
	case <-time.After(2 * time.Second):
		t.Fatal("slow request never started")
	}
	waitFor(t, 2*time.Second, func() bool {
		f.a.requestMu.Lock()
		defer f.a.requestMu.Unlock()
		for _, r := range f.a.profileRequests[f.p.ID] {
			if r.automatic {
				return true
			}
		}
		return false
	}, "actual automatic profile request admitted")
	// Withdraw via the exact authenticated local UI route while the peer's
	// transport body remains unfinished. The writer is NOT closed yet.
	offBody, _ := json.Marshal(actionInput{Action: "setAutoMode", ProfileID: f.p.ID, AutoMode: "off"})
	offReq, e := http.NewRequest("POST", f.a.localOrigin+"/api/action", bytes.NewReader(offBody))
	if e != nil {
		t.Fatal(e)
	}
	offReq.Header.Set("Content-Type", "application/json")
	offReq.Header.Set("Origin", f.a.localOrigin)
	began := time.Now()
	offDone := make(chan string, 1)
	go func() {
		resp, e := web.client.Do(offReq)
		if e != nil {
			offDone <- e.Error()
			return
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 {
			offDone <- fmt.Sprintf("%d %s", resp.StatusCode, b)
			return
		}
		offDone <- ""
	}()
	select {
	case errText := <-offDone:
		if errText != "" {
			t.Fatal("Off failed", errText)
		}
	case <-time.After(2500 * time.Millisecond):
		_ = writer.Close()
		t.Fatal("Off waited on deliberately stalled body")
	}
	elapsed := time.Since(began)
	_ = writer.Close()
	select {
	case status := <-requestDone:
		if status >= 200 && status < 300 {
			t.Fatal("stalled chunk falsely acknowledged", status)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("cancelled transport did not unwind")
	}
	result, ok := f.a.rx.Get(o.ID)
	if !ok || result.Status != transfer.StatusCancelled || result.Progress["new.txt"].Offset != 0 || result.Progress["new.txt"].Done {
		t.Fatal("withdrawn upload published or acknowledged bytes", result)
	}
	if _, e = os.Stat(filepath.Join(f.root, "new.txt")); !os.IsNotExist(e) {
		t.Fatal("withdrawn upload reached live folder", e)
	}
	f.a.requestMu.Lock()
	remaining := len(f.a.profileRequests[f.p.ID])
	f.a.requestMu.Unlock()
	if remaining != 0 {
		t.Fatal("cancelled profile request leaked admission")
	}
	t.Logf("Off interrupted admitted slow TLS upload in %s; zero acknowledged/published bytes", elapsed)
}

func TestPeerSecurityOldOfferAfterCommonConvergencePreservesPrimary(t *testing.T) {
	f := autoFixture(t)
	f.bind(t)
	// A delayed, explicitly reviewed manual receipt was assembled against
	// the original shared version. Both sides later agree on newer bytes.
	in := f.offer(AutoCompareAnswer{}, syncF("story.txt", "older pending edit"))
	in.Auto = nil
	var offer transfer.Offer
	if status := peerTestRequest(t, f.client, f.base, "POST", "/v1/offer", in, &offer, ""); status != 201 {
		t.Fatal("original offer admission", status)
	}
	if e := f.a.approveReceive(offer.ID, ""); e != nil {
		t.Fatal(e)
	}
	body := []byte("older pending edit")
	req, e := http.NewRequest("PUT", f.base+chunkURL(offer.ID, "story.txt", 0), bytes.NewReader(body))
	if e != nil {
		t.Fatal(e)
	}
	resp, e := f.client.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatal("staged chunk", resp.StatusCode)
	}
	if status := peerTestRequest(t, f.client, f.base, "POST", "/v1/offer/"+offer.ID+"/finish", map[string]string{"path": "story.txt"}, nil, ""); status != 200 {
		t.Fatal("finish", status)
	}
	syncWrite(t, f.root, "story.txt", "converged newer version")
	converged := syncF("story.txt", "converged newer version")
	var answer compareAnswer
	compare := compareWire{Name: f.p.Name, GrantID: f.p.ID, SourceGrantID: f.sourceGrant, Files: syncplan.Snapshot{"story.txt": converged}}
	if status := peerTestRequest(t, f.client, f.base, "POST", "/v1/sync/compare", compare, &answer, ""); status != 200 {
		t.Fatal("new common compare", status)
	}
	b, e := f.a.readBaseline(f.p)
	if e != nil || b["story.txt"] != converged {
		t.Fatal("baseline did not converge", b, e)
	}
	// New common history does NOT reinterpret an old transfer as a safe edit.
	v, e := f.a.reviewIncoming(offer.ID)
	if e != nil {
		t.Fatal(e)
	}
	if len(v.Incoming) != 1 || v.Incoming[0].Kind != "conflict" || v.Incoming[0].Target == "story.txt" {
		t.Fatal("stale ancestry promoted to primary", v.Incoming)
	}
	if _, e = f.a.commitIncoming(f.p.ID, v.ID); e != nil {
		t.Fatal("manual keep-both review", e)
	}
	if syncRead(t, f.root, "story.txt") != "converged newer version" || syncRead(t, f.root, v.Incoming[0].Target) != "older pending edit" {
		t.Fatal("old receipt did not preserve both versions")
	}
	// Idempotent retry identity includes exact original sender ancestry even
	// after the receiver baseline moved and completed ancestry was compacted.
	var duplicate transfer.Offer
	if status := peerTestRequest(t, f.client, f.base, "POST", "/v1/offer", in, &duplicate, ""); status != 200 || duplicate.ID != offer.ID {
		t.Fatal("original retry created different receipt", status, duplicate)
	}
	in.Ancestors["story.txt"] = &converged
	if status := peerTestRequest(t, f.client, f.base, "POST", "/v1/offer", in, nil, ""); status != 409 {
		t.Fatal("same sender ID with rewritten ancestry accepted", status)
	}
}

func TestPeerSecurityRetiredOfferClientIDStaysTombstonedAcrossRestart(t *testing.T) {
	f := autoFixture(t)
	file := asTransfer(syncF("empty.txt", ""))
	in := offerWire{ClientID: randomID(), Files: []transfer.File{file}}
	var retired transfer.Offer
	if status := peerTestRequest(t, f.client, f.base, "POST", "/v1/offer", in, &retired, ""); status != 201 {
		t.Fatal(status)
	}
	if e := f.a.rx.Reject(retired.ID); e != nil {
		t.Fatal(e)
	}
	// Actual bounded receiver history churn, not a manually deleted record.
	for i := 0; i < transfer.MaxHistory+2; i++ {
		o, e := f.a.rx.CreateOffer(f.peer.Local().ID, []transfer.File{file})
		if e != nil {
			t.Fatal(i, e)
		}
		if e = f.a.rx.Reject(o.ID); e != nil {
			t.Fatal(i, e)
		}
	}
	if _, ok := f.a.rx.Get(retired.ID); ok {
		t.Fatal("test did not retire original history record")
	}
	fresh := offerWire{ClientID: randomID(), Files: []transfer.File{file}}
	if status := peerTestRequest(t, f.client, f.base, "POST", "/v1/offer", fresh, nil, ""); status != 201 {
		t.Fatal("new offer after history churn", status)
	}
	f.a.mu.Lock()
	_, tombstone := f.a.disk.RetiredOfferKeys[f.peer.Local().ID+":"+in.ClientID]
	f.a.mu.Unlock()
	if !tombstone {
		t.Fatal("no durable retired key recorded")
	}
	if status := peerTestRequest(t, f.client, f.base, "POST", "/v1/offer", in, nil, ""); status != 409 {
		t.Fatal("retired client ID re-admitted", status)
	}
	if e := f.a.Close(); e != nil {
		t.Fatal(e)
	}
	restarted := startTestApp(t, "Auto receiver", f.dir, "")
	c := peerTestClient(f.peer, restarted.id.Local().ID)
	defer c.CloseIdleConnections()
	if status := peerTestRequest(t, c, "https://"+restarted.PeerAddress(), "POST", "/v1/offer", in, nil, ""); status != 409 {
		t.Fatal("retired tombstone lost across restart", status)
	}
	if _, e := restarted.transferDetails(retired.ID, "incoming"); e == nil {
		t.Fatal("retired receipt details unexpectedly available")
	}
}

func TestPeerSecurityIdleTokenNotTransferAuthorityOrCheckpointMutation(t *testing.T) {
	f := autoFixture(t)
	f.bind(t)
	f.setMode(t, "safe")
	cp, e := f.a.checkpointPath(f.p)
	if e != nil {
		t.Fatal(e)
	}
	before, e := os.ReadFile(cp)
	if e != nil {
		t.Fatal(e)
	}
	st, e := os.Stat(cp)
	if e != nil {
		t.Fatal(e)
	}
	in := idleWire{Name: f.p.Name, GrantID: f.p.ID, SourceGrantID: f.sourceGrant, SourceEpoch: f.sourceEpoch, TargetEpoch: f.p.AutoEpoch}
	var first, second idleReply
	if status := peerTestRequest(t, f.client, f.base, "POST", "/v1/sync/idle", in, &first, ""); status != 200 || !validGrantWire(first.Token) {
		t.Fatal("idle probe failed", status, first)
	}
	if status := peerTestRequest(t, f.client, f.base, "POST", "/v1/sync/idle", in, &second, ""); status != 200 || second != first {
		t.Fatal("unchanged metadata token not stable", status, second)
	}
	fake := f.offer(AutoCompareAnswer{SessionID: first.Token, Epoch: first.Epoch}, syncF("new.txt", "new remote bytes"))
	if status := peerTestRequest(t, f.client, f.base, "POST", "/v1/offer", fake, nil, ""); status != 403 {
		t.Fatal("idle token accepted as file authorization", status)
	}
	fakePull := pullWire{Name: f.p.Name, GrantID: f.p.ID, ReturnGrantID: f.sourceGrant, Paths: []syncplan.File{syncF("story.txt", "original")}, Auto: &AutoSendPermit{SessionID: first.Token, SourceEpoch: f.sourceEpoch, TargetEpoch: first.Epoch}}
	if status := peerTestRequest(t, f.client, f.base, "POST", "/v1/sync/pull", fakePull, nil, ""); status != 403 {
		t.Fatal("idle token accepted as pull permission", status)
	}
	raw, _ := json.Marshal(in)
	req, e := http.NewRequest("POST", f.base+"/v1/sync/idle", bytes.NewReader(raw))
	if e != nil {
		t.Fatal(e)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, e := f.client.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	got, e := io.ReadAll(resp.Body)
	resp.Body.Close()
	if e != nil {
		t.Fatal(e)
	}
	var wire map[string]json.RawMessage
	if e = json.Unmarshal(got, &wire); e != nil {
		t.Fatal(e)
	}
	if len(wire) != 3 || wire["token"] == nil || wire["epoch"] == nil || wire["grantId"] == nil || bytes.Contains(got, []byte("story.txt")) || bytes.Contains(got, []byte(f.root)) {
		t.Fatal("idle response exceeded permitted opaque fields", string(got))
	}
	after, e := os.ReadFile(cp)
	if e != nil {
		t.Fatal(e)
	}
	now, e := os.Stat(cp)
	if e != nil {
		t.Fatal(e)
	}
	if !bytes.Equal(before, after) || !os.SameFile(st, now) || !st.ModTime().Equal(now.ModTime()) {
		t.Fatal("idle probe mutated common checkpoint")
	}
	f.a.autoMu.Lock()
	sessions := len(f.a.autoSessions)
	f.a.autoMu.Unlock()
	if sessions != 0 || len(f.a.rx.List()) != 0 {
		t.Fatal("negative idle evidence minted a write capability")
	}
}

func TestPeerSecurityCompactStateAndLazyDetailKeepPermitsPrivate(t *testing.T) {
	f := autoFixture(t)
	f.bind(t)
	f.setMode(t, "safe")
	answer := f.compare(t)
	o, permit, _ := f.admit(t, answer, syncF("new.txt", "new remote bytes"))
	// Include a deliberately sensitive sender session + ancestry in stored
	// outgoing state, without starting networking. The local projection may
	// show only whether it was automatic, never these internals.
	secret := randomID()
	marker := syncF("sensitive.txt", "ancestry value")
	jid := randomID()
	f.a.mu.Lock()
	f.a.disk.Jobs[jid] = diskJob{SendJob: SendJob{ID: jid, Direction: "outgoing", PeerID: f.peer.Local().ID, Status: "paused", Files: []transfer.File{asTransfer(syncF("first", "a")), asTransfer(syncF("second", "b")), asTransfer(syncF("hidden-search-name", "c"))}, Auto: &AutoSendPermit{SessionID: secret, SourceEpoch: randomID(), TargetEpoch: randomID()}, Ancestors: map[string]*syncplan.File{"first": &marker}}}
	f.a.mu.Unlock()
	web := browser(t, f.a)
	retrieve := func(path, method string, payload any, origin bool, client *http.Client) (int, []byte) {
		var body io.Reader
		if payload != nil {
			b, _ := json.Marshal(payload)
			body = bytes.NewReader(b)
		}
		req, e := http.NewRequest(method, f.a.localOrigin+path, body)
		if e != nil {
			t.Fatal(e)
		}
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if origin {
			req.Header.Set("Origin", f.a.localOrigin)
		}
		resp, e := client.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		b, e := io.ReadAll(resp.Body)
		resp.Body.Close()
		if e != nil {
			t.Fatal(e)
		}
		return resp.StatusCode, b
	}
	statePath := "/api/state?compact=1"
	for _, path := range []string{statePath, "/api/state"} {
		status, raw := retrieve(path, "GET", nil, false, web.client)
		if status != 200 || bytes.Contains(raw, []byte(secret)) || bytes.Contains(raw, []byte(permit.SessionID)) || bytes.Contains(raw, []byte("sourceEpoch")) || bytes.Contains(raw, []byte("targetEpoch")) || bytes.Contains(raw, []byte("ancestors")) {
			t.Fatalf("state leaked opaque permit/ancestry on %s (%d)", path, status)
		}
	}
	detail := actionInput{Action: "transferDetails", ID: jid, Direction: "outgoing"}
	status, raw := retrieve("/api/action", "POST", detail, true, web.client)
	if status != 200 || !bytes.Contains(raw, []byte("hidden-search-name")) || bytes.Contains(raw, []byte(secret)) || bytes.Contains(raw, []byte("sourceEpoch")) || bytes.Contains(raw, []byte("ancestors")) {
		t.Fatal("lazy details missing private projection", status, string(raw))
	}
	incoming := actionInput{Action: "transferDetails", ID: o.ID, Direction: "incoming"}
	status, raw = retrieve("/api/action", "POST", incoming, true, web.client)
	if status != 200 || bytes.Contains(raw, []byte(permit.SessionID)) {
		t.Fatal("incoming detail leaked permit", status)
	}
	search := actionInput{Action: "activitySearch", Query: "hidden-search-name"}
	status, raw = retrieve("/api/action", "POST", search, true, web.client)
	if status != 200 || !bytes.Contains(raw, []byte("outgoing:"+jid)) {
		t.Fatal("local search lost hidden manifest data", status, string(raw))
	}
	if status, _ = retrieve(statePath, "GET", nil, false, &http.Client{Timeout: 3 * time.Second}); status != 401 {
		t.Fatal("unauthed compact state", status)
	}
	if status, _ = retrieve("/api/action", "POST", detail, false, web.client); status != 403 {
		t.Fatal("originless lazy detail accepted", status)
	}
	for _, p := range []actionInput{detail, incoming, search} {
		if status = peerTestRequest(t, f.client, f.base, "POST", "/api/action", p, nil, ""); status != 404 {
			t.Fatal("peer accessed local details/search", status)
		}
	}
}

func TestPeerSecurityArchiveActionNotReachableOverPairedTLS(t *testing.T) {
	a, b, aa, bb := syncPair(t)
	left, right := t.TempDir(), t.TempDir()
	syncWrite(t, left, "retained.txt", "shared baseline")
	syncWrite(t, right, "retained.txt", "shared baseline")
	var pa, pb Profile
	aa.action(map[string]any{"action": "addProfile", "peerId": b.id.Local().ID, "name": "Archive grant", "root": left}, &pa)
	bb.action(map[string]any{"action": "addProfile", "peerId": a.id.Local().ID, "name": "Archive grant", "root": right}, &pb)
	aa.action(map[string]any{"action": "previewSync", "id": pa.ID}, nil)
	if e := os.Remove(filepath.Join(right, "retained.txt")); e != nil {
		t.Fatal(e)
	}
	var v syncPreview
	aa.action(map[string]any{"action": "previewSync", "id": pa.ID}, &v)
	command := actionInput{Action: "archiveLocal", ProfileID: pa.ID, PlanID: v.ID, Path: "retained.txt", ConfirmArchive: true}
	bc := peerTestClient(b.id, a.id.Local().ID)
	defer bc.CloseIdleConnections()
	base := "https://" + a.PeerAddress()
	for _, route := range []string{"/api/action", "/v1/archive", "/v1/sync/archive", "/v1/sync/archiveLocal"} {
		if status := peerTestRequest(t, bc, base, "POST", route, command, nil, ""); status != 404 {
			t.Fatal("peer reached local archive action", route, status)
		}
	}
	if syncRead(t, left, "retained.txt") != "shared baseline" {
		t.Fatal("remote request removed local file")
	}
	// A valid bound point lookup discloses only existence, and cannot perform
	// the archive. Out-of-grant source identity or traversal is rejected.
	var presence presenceAnswer
	p := presenceWire{Name: "Archive grant", GrantID: pa.ID, SourceGrantID: pb.ID, Path: "retained.txt"}
	if status := peerTestRequest(t, bc, base, "POST", "/v1/sync/presence", p, &presence, ""); status != 200 || presence.Present == nil || !*presence.Present {
		t.Fatal("valid point presence", status, presence)
	}
	p.Path = "../private.txt"
	if status := peerTestRequest(t, bc, base, "POST", "/v1/sync/presence", p, nil, ""); status != 400 {
		t.Fatal("presence traversal accepted", status)
	}
	p.Path = "retained.txt"
	p.SourceGrantID = randomID()
	if status := peerTestRequest(t, bc, base, "POST", "/v1/sync/presence", p, nil, ""); status != 403 {
		t.Fatal("forged presence grant accepted", status)
	}
	// Reappearance invalidates the very same pending archive review.
	syncWrite(t, right, "retained.txt", "recreated by peer")
	if _, e := a.archiveLocal(pa.ID, v.ID, "retained.txt", true); e == nil {
		t.Fatal("stale peer absence authorized archive")
	}
	if syncRead(t, left, "retained.txt") != "shared baseline" {
		t.Fatal("stale archive removed local primary")
	}
}
