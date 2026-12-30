package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"offlinebridge/internal/identity"
	"offlinebridge/internal/transfer"
)

type browserAPI struct {
	a      *App
	client *http.Client
	t      *testing.T
}

func startTestApp(t *testing.T, name string, dir string, listen string) *App {
	t.Helper()
	if dir == "" {
		dir = t.TempDir()
	}
	if listen == "" {
		listen = "127.0.0.1:0"
	}
	a, err := Start(Config{StateDir: dir, Name: name, ReceiveRoot: filepath.Join(dir, "Inbox"), ListenAddr: listen, DisableDiscovery: true, Platform: "linux"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close() })
	return a
}
func browser(t *testing.T, a *App) *browserAPI {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar, Timeout: 15 * time.Second}
	r, err := c.Get(a.URL())
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != 200 {
		t.Fatalf("bootstrap %d", r.StatusCode)
	}
	return &browserAPI{a: a, client: c, t: t}
}
func (b *browserAPI) req(method, path string, body io.Reader, ct string, out any) int {
	b.t.Helper()
	req, err := http.NewRequest(method, b.a.localOrigin+path, body)
	if err != nil {
		b.t.Fatal(err)
	}
	if method != "GET" {
		req.Header.Set("Origin", b.a.localOrigin)
	}
	if ct != "" {
		req.Header.Set("Content-Type", ct)
	}
	res, err := b.client.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		b.t.Fatal(err)
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		b.t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, raw)
	}
	if out != nil {
		if err = json.Unmarshal(raw, out); err != nil {
			b.t.Fatalf("decode %s: %v", path, err)
		}
	}
	return res.StatusCode
}
func (b *browserAPI) action(in map[string]any, out any) {
	b.t.Helper()
	raw, _ := json.Marshal(in)
	b.req("POST", "/api/action", bytes.NewReader(raw), "application/json", out)
}
func (b *browserAPI) stage(name string, data []byte) Stage {
	b.t.Helper()
	q := url.Values{"name": {name}, "size": {fmt.Sprint(len(data))}, "group": {"e2e"}}
	var st Stage
	b.req("POST", "/api/stage?"+q.Encode(), bytes.NewReader(data), "application/octet-stream", &st)
	return st
}
func waitFor(t *testing.T, d time.Duration, fn func() bool, why string) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatalf("timed out: %s", why)
}
func pairApps(t *testing.T, left, right *App, lb, rb *browserAPI) {
	t.Helper()
	var response struct {
		Invitation identity.Invitation `json:"invitation"`
		QR         string              `json:"qr"`
	}
	lb.action(map[string]any{"action": "createInvite"}, &response)
	if !strings.HasPrefix(response.QR, "data:image/png;base64,") {
		t.Fatal("missing locally produced QR")
	}
	rb.action(map[string]any{"action": "pair", "invitation": response.Invitation}, nil)
	waitFor(t, 5*time.Second, func() bool {
		left.mu.Lock()
		defer left.mu.Unlock()
		p, ok := left.pairing[right.id.Local().ID]
		return ok && p.Status == "pending"
	}, "incoming pairing")
	lb.action(map[string]any{"action": "approvePair", "id": right.id.Local().ID}, nil)
	waitFor(t, 5*time.Second, func() bool {
		_, a := left.id.Peer(right.id.Local().ID)
		_, b := right.id.Peer(left.id.Local().ID)
		return a && b
	}, "mutual approval")
}
func TestE2ERealBrowserAPITransfer(t *testing.T) {
	a := startTestApp(t, "Cebu laptop", "", "")
	b := startTestApp(t, "Phone", "", "")
	aa, bb := browser(t, a), browser(t, b)
	pairApps(t, a, b, aa, bb)
	files := map[string][]byte{"notes/你好.txt": []byte("hello from offlinebridge\n"), "empty.dat": {}, "archive.bin": bytes.Repeat([]byte{0, 1, 17, 255, 8, 6, 9}, 900000)}
	ids := []string{}
	for name, data := range files {
		stage := aa.stage(name, data)
		h := sha256.Sum256(data)
		if stage.SHA256 != hex.EncodeToString(h[:]) {
			t.Fatal("staging hash mismatch")
		}
		ids = append(ids, stage.ID)
	}
	var job SendJob
	aa.action(map[string]any{"action": "send", "peerId": b.id.Local().ID, "files": ids}, &job)
	var incoming transfer.Offer
	waitFor(t, 5*time.Second, func() bool {
		for _, o := range b.rx.List() {
			if o.PeerID == a.id.Local().ID && o.Status == "pending" {
				incoming = o
				return true
			}
		}
		return false
	}, "incoming offer")
	for name := range files {
		if _, err := os.Stat(filepath.Join(b.cfg.ReceiveRoot, filepath.FromSlash(name))); !os.IsNotExist(err) {
			t.Fatal("file appeared before accept")
		}
	}
	bb.action(map[string]any{"action": "accept", "id": incoming.ID}, nil)
	waitFor(t, 25*time.Second, func() bool { j, _, _ := a.getJob(job.ID); return j.Status == "completed" }, "finished send")
	for name, data := range files {
		got, err := os.ReadFile(filepath.Join(b.cfg.ReceiveRoot, filepath.FromSlash(name)))
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("received %s: error %v hash differs", name, err)
		}
	}
	if o, _ := b.rx.Get(incoming.ID); o.Status != "completed" {
		t.Fatal("receiver not complete")
	}
	// Existing unrelated file must remain unchanged: second send gets a conflict copy.
	old := []byte("do not overwrite")
	path := filepath.Join(b.cfg.ReceiveRoot, "conflict.txt")
	if err := os.WriteFile(path, old, 0600); err != nil {
		t.Fatal(err)
	}
	stage := aa.stage("conflict.txt", []byte("new bytes"))
	aa.action(map[string]any{"action": "send", "peerId": b.id.Local().ID, "files": []string{stage.ID}}, &job)
	waitFor(t, 5*time.Second, func() bool {
		for _, o := range b.rx.List() {
			if o.Status == "pending" {
				incoming = o
				return true
			}
		}
		return false
	}, "second incoming")
	bb.action(map[string]any{"action": "accept", "id": incoming.ID}, nil)
	waitFor(t, 10*time.Second, func() bool { j, _, _ := a.getJob(job.ID); return j.Status == "completed" }, "conflict transfer")
	offer, _ := b.rx.Get(incoming.ID)
	copyName := offer.Progress["conflict.txt"].PublishedPath
	got, _ := os.ReadFile(path)
	copyGot, _ := os.ReadFile(filepath.Join(b.cfg.ReceiveRoot, copyName))
	if !bytes.Equal(got, old) || copyName == "conflict.txt" || string(copyGot) != "new bytes" {
		t.Fatalf("conflict file was not preserved: %q", copyName)
	}
}
func TestE2EInterruptedPeerReceiverRestart(t *testing.T) {
	a := startTestApp(t, "Sender", "", "")
	dir := t.TempDir()
	b := startTestApp(t, "Receiver", dir, "")
	aa, bb := browser(t, a), browser(t, b)
	pairApps(t, a, b, aa, bb)
	data := bytes.Repeat([]byte("recoverable chunk"), 600000)
	stage := aa.stage("resume.bin", data)
	// Direct peer wire test exercises durable chunk state independently of the worker loop.
	c := a.peerClient(b.id.Local().ID)
	defer c.CloseIdleConnections()
	target := b.PeerAddress()
	var offer transfer.Offer
	wire := offerWire{Files: []transfer.File{{Path: stage.Path, Size: stage.Size, SHA256: stage.SHA256}}, ClientID: "stable-test-sender-id-123"}
	if err := peerJSON(a.ctx, c, target, "POST", "/v1/offer", wire, &offer); err != nil {
		t.Fatal(err)
	}
	bb.action(map[string]any{"action": "accept", "id": offer.ID}, nil)
	first := int64(chunkSize)
	req := func(address string, offset int64, chunk []byte) {
		t.Helper()
		rq, err := http.NewRequest("PUT", "https://"+address+chunkURL(offer.ID, "resume.bin", offset), bytes.NewReader(chunk))
		if err != nil {
			t.Fatal(err)
		}
		rq.ContentLength = int64(len(chunk))
		res, err := c.Do(rq)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != 200 {
			raw, _ := io.ReadAll(res.Body)
			t.Fatalf("chunk %d %s", res.StatusCode, raw)
		}
	}
	req(target, 0, data[:first])
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	c.CloseIdleConnections()
	resumed := startTestApp(t, "Receiver", dir, "")
	target = resumed.PeerAddress()
	if resumed.id.Local().ID != b.id.Local().ID {
		t.Fatal("receiver identity changed")
	}
	var same transfer.Offer
	if err := peerJSON(a.ctx, c, target, "POST", "/v1/offer", wire, &same); err != nil {
		t.Fatal(err)
	}
	if same.ID != offer.ID || same.Progress["resume.bin"].Offset != first {
		t.Fatalf("offer not durable: %+v", same)
	}
	offset := first
	for offset < int64(len(data)) {
		end := offset + chunkSize
		if end > int64(len(data)) {
			end = int64(len(data))
		}
		req(target, offset, data[offset:end])
		offset = end
	}
	if err := peerJSON(a.ctx, c, target, "POST", "/v1/offer/"+offer.ID+"/finish", map[string]string{"path": "resume.bin"}, &same); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(resumed.cfg.ReceiveRoot, "resume.bin"))
	if err != nil || !bytes.Equal(got, data) || same.Status != "completed" {
		t.Fatal("resumed transfer mismatch", err)
	}
}
