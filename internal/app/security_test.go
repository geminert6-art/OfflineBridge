package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"offlinebridge/internal/identity"
	"offlinebridge/internal/syncplan"
	"offlinebridge/internal/transfer"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Exercise the exact local handler (not a mock) with isolated ephemeral auth state.
func authFixture() *App {
	return &App{
		localOrigin: "http://127.0.0.1:43210",
		boot:        map[string]time.Time{},
		sessions:    map[string]time.Time{},
	}
}

func localRequest(a *App, verb, path, host, origin string, cookie *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(verb, a.localOrigin+path, nil)
	if host != "" {
		req.Host = host
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	a.handleLocal(w, req)
	return w
}

func TestLocalSecurityBootstrapHostOrigin(t *testing.T) {
	a := authFixture()
	if w := localRequest(a, "GET", "/api/state", "", "", nil); w.Code != 401 {
		t.Fatal("unauthed state", w.Code)
	}
	path := strings.TrimPrefix(a.URL(), a.localOrigin)
	if w := localRequest(a, "GET", path, "hostile.lan:43210", "", nil); w.Code != 403 {
		t.Fatal("DNS rebinding Host accepted", w.Code)
	}
	got := localRequest(a, "GET", path, "", "", nil)
	if got.Code != http.StatusSeeOther || got.Header().Get("Location") != "/" {
		t.Fatal("bootstrap redirect", got.Code)
	}
	cookies := got.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("bootstrap cookies: %v", cookies)
	}
	c := cookies[0]
	if c.Name != a.cookieName() || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" {
		t.Fatal("session cookie attributes", c)
	}
	if got.Header().Get("Referrer-Policy") != "no-referrer" || got.Header().Get("Cache-Control") != "no-store" || got.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatal("bootstrap security headers missing", got.Header())
	}
	if w := localRequest(a, "GET", path, "", "", nil); w.Code != 403 {
		t.Fatal("bootstrap replay accepted", w.Code)
	}
	if w := localRequest(a, "POST", "/api/action", "", "https://evil.example", c); w.Code != 403 {
		t.Fatal("cross-site mutation not denied", w.Code)
	}
	if w := localRequest(a, "POST", "/api/action", "", "http://127.0.0.1:8000", c); w.Code != 403 {
		t.Fatal("wrong loopback port origin not denied", w.Code)
	}
	if w := localRequest(a, "POST", "/api/action", "", "", c); w.Code != 403 {
		t.Fatal("originless mutation not denied", w.Code)
	}
	if w := localRequest(a, "POST", "/api/unknown", "", a.localOrigin, c); w.Code != 404 {
		t.Fatal("valid origin session rejected", w.Code)
	}
	if w := localRequest(a, "GET", "/api/unknown", "evil.example", a.localOrigin, c); w.Code != 403 {
		t.Fatal("host spoof with session accepted", w.Code)
	}
	a.mu.Lock()
	a.sessions[c.Value] = time.Now().Add(-time.Second)
	a.mu.Unlock()
	if w := localRequest(a, "POST", "/api/action", "", a.localOrigin, c); w.Code != 401 {
		t.Fatal("expired session accepted", w.Code)
	}
}

func TestLocalSecurityConcurrentBootstrapAndExpiredLaunch(t *testing.T) {
	a := authFixture()
	path := strings.TrimPrefix(a.URL(), a.localOrigin)
	var wins atomic.Int32
	var wg sync.WaitGroup
	for range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if w := localRequest(a, "GET", path, "", "", nil); w.Code == http.StatusSeeOther {
				wins.Add(1)
			}
		}()
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("bootstrap replay under concurrency accepted %d times", wins.Load())
	}
	expired := strings.TrimPrefix(a.URL(), a.localOrigin)
	token := strings.TrimPrefix(expired, "/?open=")
	a.mu.Lock()
	a.boot[token] = time.Now().Add(-time.Minute)
	a.mu.Unlock()
	if w := localRequest(a, "GET", expired, "", "", nil); w.Code != 403 {
		t.Fatal("expired launch token accepted", w.Code)
	}
}

func TestLocalSecurityRejectsMethodOnAPI(t *testing.T) {
	a := authFixture()
	path := strings.TrimPrefix(a.URL(), a.localOrigin)
	c := localRequest(a, "GET", path, "", "", nil).Result().Cookies()[0]
	if w := localRequest(a, "GET", "/api/action", "", "", c); w.Code != 405 {
		t.Fatal("GET mutation accepted", w.Code)
	}
	if w := localRequest(a, "GET", "/api/stage", "", "", c); w.Code != 405 {
		t.Fatal("GET staging accepted", w.Code)
	}
}

// Test actual TLS certificates against the production handler over a real
// loopback TCP connection. No fake TLS state or disclosure of private files.
func peerFixture(t *testing.T) (*App, *httptest.Server, *identity.Store, *identity.Store) {
	t.Helper()
	dir := t.TempDir()
	server, err := identity.Open(filepath.Join(dir, "server-id"), "Receiver")
	if err != nil {
		t.Fatal(err)
	}
	first, err := identity.Open(filepath.Join(dir, "first-id"), "First sender")
	if err != nil {
		t.Fatal(err)
	}
	other, err := identity.Open(filepath.Join(dir, "other-id"), "Other sender")
	if err != nil {
		t.Fatal(err)
	}
	rx, err := transfer.Open(filepath.Join(dir, "receiving"))
	if err != nil {
		t.Fatal(err)
	}
	a := &App{cfg: Config{StateDir: dir}, id: server, rx: rx,
		disk:    diskState{Version: 1, Addresses: map[string]string{}, SyncOffers: map[string]string{}, OfferKeys: map[string]string{}, Profiles: map[string]Profile{}},
		pairing: map[string]PairRequest{}, seen: map[string]time.Time{}, previews: map[string]syncPreview{},
	}
	ts := httptest.NewUnstartedServer(http.HandlerFunc(a.handlePeer))
	ts.TLS = a.id.ServerTLS()
	ts.StartTLS()
	t.Cleanup(func() { ts.Close(); _ = rx.Close() })
	return a, ts, first, other
}

func peerTestClient(device *identity.Store, pin string) *http.Client {
	return &http.Client{Transport: &http.Transport{TLSClientConfig: device.ClientTLS(pin)}, Timeout: 5 * time.Second}
}
func peerTestRequest(t *testing.T, c *http.Client, base, method, path string, input, output any, claimed string) int {
	t.Helper()
	var body io.Reader
	if input != nil {
		b, e := json.Marshal(input)
		if e != nil {
			t.Fatal(e)
		}
		body = bytes.NewReader(b)
	}
	req, e := http.NewRequest(method, base+path, body)
	if e != nil {
		t.Fatal(e)
	}
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if claimed != "" {
		req.Header.Set("X-Peer-ID", claimed)
	}
	resp, e := c.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	defer resp.Body.Close()
	if output != nil {
		if e = json.NewDecoder(resp.Body).Decode(output); e != nil {
			t.Fatalf("response JSON failed %d: %v", resp.StatusCode, e)
		}
	} else {
		_, e = io.Copy(io.Discard, resp.Body)
		if e != nil {
			t.Fatal(e)
		}
	}
	return resp.StatusCode
}

func TestPeerSecurityUntrustedPairApprovalAndRevokedSession(t *testing.T) {
	a, server, first, other := peerFixture(t)
	pin := a.id.Local().ID
	c := peerTestClient(first, pin)
	defer c.CloseIdleConnections()
	outsider := peerTestClient(other, pin)
	defer outsider.CloseIdleConnections()
	token, err := a.id.CreateInvitation(strings.TrimPrefix(server.URL, "https://"))
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range []string{"/v1/ping", "/v1/offer/guessed-id", "/v1/sync/manifest"} {
		if status := peerTestRequest(t, c, server.URL, "GET", route, nil, nil, ""); status != 403 {
			t.Fatalf("unpaired %s returned %d", route, status)
		}
	}
	// Token authorizes only asking for explicit approval.
	var pair pairResponse
	wire := pairWire{Token: token.Token, Name: first.Local().Name, Address: "127.0.0.1:44221"}
	if status := peerTestRequest(t, c, server.URL, "POST", "/v1/pair", wire, &pair, ""); status != 202 || pair.Status != "pending" || pair.ID == "" {
		t.Fatalf("pair admission: %d %+v", status, pair)
	}
	if _, ok := a.id.Peer(first.Local().ID); ok {
		t.Fatal("pair request trusted without approval")
	}
	if status := peerTestRequest(t, c, server.URL, "GET", "/v1/ping", nil, nil, ""); status != 403 {
		t.Fatal("pending peer had transfer access", status)
	}
	if status := peerTestRequest(t, outsider, server.URL, "POST", "/v1/pair/status", map[string]string{"id": pair.ID}, nil, first.Local().ID); status != 404 {
		t.Fatal("other identity read pending request", status)
	}
	if status := peerTestRequest(t, outsider, server.URL, "POST", "/v1/pair", wire, nil, ""); status != 403 {
		t.Fatal("replayed invitation", status)
	}
	if err = a.approvePair(first.Local().ID, true); err != nil {
		t.Fatal(err)
	}
	if status := peerTestRequest(t, c, server.URL, "GET", "/v1/ping", nil, nil, ""); status != 200 {
		t.Fatal("approved peer rejected", status)
	}
	if status := peerTestRequest(t, outsider, server.URL, "GET", "/v1/ping", nil, nil, first.Local().ID); status != 403 {
		t.Fatal("spoofed peer header granted access", status)
	}
	if err = a.id.Revoke(first.Local().ID); err != nil {
		t.Fatal(err)
	}
	// Same HTTP client reuses the authenticated connection, but the trust gate
	// must consult current authorization, not cache the original approval.
	if status := peerTestRequest(t, c, server.URL, "GET", "/v1/ping", nil, nil, ""); status != 403 {
		t.Fatal("revoked existing TLS connection accepted", status)
	}
}

func TestPeerSecurityRejectsWrongCertificateAndCrossPeerOffer(t *testing.T) {
	a, server, first, other := peerFixture(t)
	pin := a.id.Local().ID
	wrongPin := peerTestClient(first, other.Local().ID)
	defer wrongPin.CloseIdleConnections()
	if resp, err := wrongPin.Get(server.URL + "/v1/ping"); err == nil {
		resp.Body.Close()
		t.Fatal("wrong pinned server certificate established TLS")
	}
	for _, d := range []identity.Device{first.Local(), other.Local()} {
		if err := a.id.Trust(d); err != nil {
			t.Fatal(err)
		}
	}
	c := peerTestClient(first, pin)
	defer c.CloseIdleConnections()
	outsider := peerTestClient(other, pin)
	defer outsider.CloseIdleConnections()
	sum := sha256.Sum256([]byte("abc"))
	offer, err := a.rx.CreateOffer(first.Local().ID, []transfer.File{{Path: "safe.txt", Size: 3, SHA256: fmt.Sprintf("%x", sum)}})
	if err != nil {
		t.Fatal(err)
	}
	path := "/v1/offer/" + offer.ID
	if status := peerTestRequest(t, c, server.URL, "GET", path, nil, nil, ""); status != 200 {
		t.Fatal("owner cannot read offer", status)
	}
	if status := peerTestRequest(t, outsider, server.URL, "GET", path, nil, nil, first.Local().ID); status != 404 {
		t.Fatal("cross-peer offer status disclosed", status)
	}
	if status := peerTestRequest(t, outsider, server.URL, "POST", path+"/cancel", nil, nil, first.Local().ID); status != 404 {
		t.Fatal("cross-peer cancel accepted", status)
	}
	if after, ok := a.rx.Get(offer.ID); !ok || after.Status != offer.Status {
		t.Fatal("cross-peer request mutated offer")
	}
}

func TestPeerSecurityMalformedPathRejected(t *testing.T) {
	a, server, first, _ := peerFixture(t)
	if err := a.id.Trust(first.Local()); err != nil {
		t.Fatal(err)
	}
	c := peerTestClient(first, a.id.Local().ID)
	defer c.CloseIdleConnections()
	sum := sha256.Sum256([]byte("abc"))
	for _, path := range []string{"../outside.txt", "C:/private.txt", "safe/../../outside.txt", "name.txt:stream", "AUX.txt"} {
		in := offerWire{ClientID: randomID(), Files: []transfer.File{{Path: path, Size: 3, SHA256: fmt.Sprintf("%x", sum)}}}
		if status := peerTestRequest(t, c, server.URL, "POST", "/v1/offer", in, nil, ""); status != 400 {
			t.Fatal("unsafe path admitted", path, status)
		}
	}
}

func TestPeerSecurityIdempotentOfferAndClientIDOwnership(t *testing.T) {
	a, server, first, other := peerFixture(t)
	for _, d := range []identity.Device{first.Local(), other.Local()} {
		if err := a.id.Trust(d); err != nil {
			t.Fatal(err)
		}
	}
	c := peerTestClient(first, a.id.Local().ID)
	defer c.CloseIdleConnections()
	otherC := peerTestClient(other, a.id.Local().ID)
	defer otherC.CloseIdleConnections()
	sum := sha256.Sum256([]byte("abc"))
	in := offerWire{ClientID: randomID(), Files: []transfer.File{{Path: "safe.txt", Size: 3, SHA256: fmt.Sprintf("%x", sum)}}}
	var initial, duplicate, otherOffer transfer.Offer
	if status := peerTestRequest(t, c, server.URL, "POST", "/v1/offer", in, &initial, ""); status != 201 || initial.ID == "" {
		t.Fatal("initial offer", status, initial)
	}
	if status := peerTestRequest(t, c, server.URL, "POST", "/v1/offer", in, &duplicate, ""); status != 200 || duplicate.ID != initial.ID {
		t.Fatal("offer not idempotent", status, duplicate)
	}
	if status := peerTestRequest(t, otherC, server.URL, "POST", "/v1/offer", in, &otherOffer, first.Local().ID); status != 201 || otherOffer.ID == initial.ID || otherOffer.PeerID != other.Local().ID {
		t.Fatal("sender ID escaped authenticated peer scope", status, otherOffer)
	}
	in.Files[0].Path = "different.txt"
	if status := peerTestRequest(t, c, server.URL, "POST", "/v1/offer", in, nil, ""); status != 409 {
		t.Fatal("same client ID with altered manifest accepted", status)
	}
}

// Force a real TLS pair-status response to arrive after the initiator has
// cancelled its local enrollment. This covers the time-of-check race, rather
// than merely cancelling before the next poll begins.
func TestPeerSecurityPairCancellationDuringApprovedResponse(t *testing.T) {
	receiver, _, senderID, _ := peerFixture(t)
	entered, release := make(chan struct{}), make(chan struct{})
	var enterOnce, releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/pair/status" {
			enterOnce.Do(func() { close(entered) })
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		receiver.handlePeer(w, r)
	}))
	ts.TLS = receiver.id.ServerTLS()
	ts.StartTLS()
	defer func() { unblock(); ts.Close() }()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sender := authFixture()
	sender.cfg.StateDir = t.TempDir()
	sender.id = senderID
	sender.ctx = ctx
	sender.cancel = cancel
	sender.lanListener = listener
	sender.lanPort = listener.Addr().(*net.TCPAddr).Port
	sender.pairing = map[string]PairRequest{}
	sender.seen = map[string]time.Time{}
	sender.disk = diskState{Version: 1, Settings: Settings{DeviceName: senderID.Local().Name}, Addresses: map[string]string{}}
	inv, err := receiver.id.CreateInvitation(strings.TrimPrefix(ts.URL, "https://"))
	if err != nil {
		t.Fatal(err)
	}
	if err = sender.startPair(inv); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); unblock(); sender.wg.Wait() }()
	select {
	case <-entered:
	case <-time.After(6 * time.Second):
		t.Fatal("status poll did not enter")
	}
	// Authenticated local UI explicitly cancels the outgoing pairing.
	path := strings.TrimPrefix(sender.URL(), sender.localOrigin)
	c := localRequest(sender, "GET", path, "", "", nil).Result().Cookies()[0]
	data, err := json.Marshal(actionInput{Action: "rejectPair", ID: receiver.id.Local().ID})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", sender.localOrigin+"/api/action", bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", sender.localOrigin)
	req.AddCookie(c)
	w := httptest.NewRecorder()
	sender.handleLocal(w, req)
	if w.Code != 200 {
		t.Fatalf("cancel action failed: %d %s", w.Code, w.Body.String())
	}
	// The receiver can still approve its own pending record, but the cancelled
	// initiator must ignore that late approval and never repopulate its trust.
	if err = receiver.approvePair(senderID.Local().ID, true); err != nil {
		t.Fatal(err)
	}
	unblock()
	done := make(chan struct{})
	go func() { sender.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(6 * time.Second):
		t.Fatal("cancelled pairing worker did not exit")
	}
	if _, ok := sender.id.Peer(receiver.id.Local().ID); ok {
		t.Fatal("late approval bypassed explicit local cancellation")
	}
	sender.mu.Lock()
	_, pending := sender.pairing[receiver.id.Local().ID]
	sender.mu.Unlock()
	if pending {
		t.Fatal("cancelled pairing was restored")
	}
}

func TestPeerSecurityActualRevokeCancelsOfferAndDisablesProfile(t *testing.T) {
	a, server, first, _ := peerFixture(t)
	if err := a.id.Trust(first.Local()); err != nil {
		t.Fatal(err)
	}
	profile, err := a.addProfile(first.Local().ID, "Authorized", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("abc"))
	offer, err := a.rx.CreateOffer(first.Local().ID, []transfer.File{{Path: "safe.txt", Size: 3, SHA256: fmt.Sprintf("%x", sum)}})
	if err != nil {
		t.Fatal(err)
	}
	c := peerTestClient(first, a.id.Local().ID)
	defer c.CloseIdleConnections()
	if status := peerTestRequest(t, c, server.URL, "GET", "/v1/offer/"+offer.ID, nil, nil, ""); status != 200 {
		t.Fatal(status)
	}
	if err = a.revoke(first.Local().ID); err != nil {
		t.Fatal(err)
	}
	if status := peerTestRequest(t, c, server.URL, "GET", "/v1/offer/"+offer.ID, nil, nil, ""); status != 403 {
		t.Fatal("revoked peer could access offer", status)
	}
	if record, ok := a.rx.Get(offer.ID); !ok || record.Status != "cancelled" {
		t.Fatal("revoked offer not cancelled", record.Status)
	}
	if p, ok := a.getProfile(profile.ID); !ok || p.Enabled {
		t.Fatal("revoked profile still enabled")
	}
}

func TestPeerSecurityManifestAndPullScopedToProfile(t *testing.T) {
	a, server, first, other := peerFixture(t)
	for _, d := range []identity.Device{first.Local(), other.Local()} {
		if err := a.id.Trust(d); err != nil {
			t.Fatal(err)
		}
	}
	local := t.TempDir()
	share := filepath.Join(local, "share")
	if err := os.Mkdir(share, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(share, "visible.txt"), []byte("visible"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(local, "private.txt"), []byte("not shared"), 0600); err != nil {
		t.Fatal(err)
	}
	profile, err := a.addProfile(first.Local().ID, "Shared", share)
	if err != nil {
		t.Fatal(err)
	}
	c := peerTestClient(first, a.id.Local().ID)
	defer c.CloseIdleConnections()
	o := peerTestClient(other, a.id.Local().ID)
	defer o.CloseIdleConnections()
	baseRoute := "/v1/sync/manifest?name=" + url.QueryEscape(profile.Name)
	if status := peerTestRequest(t, c, server.URL, "GET", baseRoute, nil, nil, ""); status != 403 {
		t.Fatal("unbound named manifest was disclosed", status)
	}
	returnGrant := randomID()
	var answer compareAnswer
	if status := peerTestRequest(t, c, server.URL, "POST", "/v1/sync/compare", compareWire{Name: profile.Name, SourceGrantID: returnGrant, Files: syncplan.Snapshot{}}, &answer, ""); status != 200 || answer.GrantID != profile.ID {
		t.Fatal("manual first comparison failed", status, answer)
	}
	route := baseRoute + "&grantId=" + profile.ID + "&sourceGrantId=" + returnGrant
	var manifest syncplan.Snapshot
	if status := peerTestRequest(t, c, server.URL, "GET", route, nil, &manifest, ""); status != 200 {
		t.Fatal("matching authorized manifest refused", status)
	}
	if len(manifest) != 1 || manifest["visible.txt"].Path != "visible.txt" {
		t.Fatal("manifest escaped selected root", manifest)
	}
	if status := peerTestRequest(t, o, server.URL, "GET", route, nil, nil, first.Local().ID); status != 404 {
		t.Fatal("other paired device saw profile manifest", status)
	}
	pull := pullWire{Name: profile.Name, GrantID: profile.ID, ReturnGrantID: returnGrant, Paths: []syncplan.File{manifest["visible.txt"]}}
	if status := peerTestRequest(t, o, server.URL, "POST", "/v1/sync/pull", pull, nil, first.Local().ID); status != 403 {
		t.Fatal("other paired device requested shared bytes", status)
	}
	sum := sha256.Sum256([]byte("not shared"))
	pull.Paths = []syncplan.File{{Path: "../private.txt", Size: 10, SHA256: fmt.Sprintf("%x", sum)}}
	if status := peerTestRequest(t, c, server.URL, "POST", "/v1/sync/pull", pull, nil, ""); status != 400 {
		t.Fatal("traversal pull accepted", status)
	}
	pull.Paths = []syncplan.File{{Path: "visible.txt", Size: 7, SHA256: fmt.Sprintf("%x", sum)}}
	if status := peerTestRequest(t, c, server.URL, "POST", "/v1/sync/pull", pull, nil, ""); status != 409 {
		t.Fatal("hash mismatch pull accepted", status)
	}
	if err = a.removeProfile(profile.ID); err != nil {
		t.Fatal(err)
	}
	if status := peerTestRequest(t, c, server.URL, "GET", route, nil, nil, ""); status != 404 {
		t.Fatal("removed profile still readable", status)
	}
}

func TestLocalSecurityAndroidDestinationAndProfileConfinement(t *testing.T) {
	a, _, first, _ := peerFixture(t)
	a.cfg.Platform = "android"
	a.cfg.ReceiveRoot = filepath.Join(a.cfg.StateDir, "Inbox")
	a.cfg.SyncRoot = filepath.Join(a.cfg.StateDir, "AndroidSync")
	for _, dir := range []string{a.cfg.ReceiveRoot, a.cfg.SyncRoot} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	a.disk.Settings.ReceiveRoot = a.cfg.ReceiveRoot
	if err := a.id.Trust(first.Local()); err != nil {
		t.Fatal(err)
	}
	hostile := t.TempDir() // stand-in for any path not granted by the native Android picker
	if err := a.updateSettings(actionInput{ReceiveRoot: &hostile}); err != nil {
		t.Fatal(err)
	}
	if a.disk.Settings.ReceiveRoot != a.cfg.ReceiveRoot {
		t.Fatal("Android settings allowed arbitrary receive path")
	}
	profile, err := a.addProfile(first.Local().ID, "Safe Android mirror", hostile)
	if err != nil {
		t.Fatal(err)
	}
	if profile.Root != a.cfg.SyncRoot {
		t.Fatal("Android profile escaped private mirror", profile.Root)
	}
	blob := []byte("abc")
	sum := sha256.Sum256(blob)
	offer, err := a.rx.CreateOffer(first.Local().ID, []transfer.File{{Path: "safe.txt", Size: 3, SHA256: fmt.Sprintf("%x", sum)}})
	if err != nil {
		t.Fatal(err)
	}
	if err = a.approveReceive(offer.ID, hostile); err != nil {
		t.Fatal(err)
	}
	if _, err = a.rx.WriteChunk(first.Local().ID, offer.ID, "safe.txt", 0, bytes.NewReader(blob), 3); err != nil {
		t.Fatal(err)
	}
	if err = a.rx.Finish(first.Local().ID, offer.ID, "safe.txt"); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(a.cfg.ReceiveRoot, "safe.txt")); err != nil || !bytes.Equal(b, blob) {
		t.Fatal("not stored in Android private inbox", err)
	}
	if _, err := os.Stat(filepath.Join(hostile, "safe.txt")); !os.IsNotExist(err) {
		t.Fatal("wrote outside Android private inbox", err)
	}
}

// A new pair attempt for the same certificate must not inherit responses from
// an earlier attempt, even if the old initial POST had not yet returned.
func TestPeerSecurityCancelledPairCannotOverwriteNewAttempt(t *testing.T) {
	receiver, _, senderID, _ := peerFixture(t)
	oldEntered, newEntered := make(chan struct{}), make(chan struct{})
	oldRelease, newRelease := make(chan struct{}), make(chan struct{})
	var oldOnce, newOnce, oldFree, newFree sync.Once
	releaseOld := func() { oldFree.Do(func() { close(oldRelease) }) }
	releaseNew := func() { newFree.Do(func() { close(newRelease) }) }
	defer releaseOld()
	defer releaseNew()
	// A real authenticated TLS endpoint with delayed pair messages. The only
	// fake behavior is deterministic timing and specific remote request IDs.
	var firstToken, secondToken string
	var tokenMu sync.Mutex
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.TLS.PeerCertificates) != 1 || identity.FingerprintDER(r.TLS.PeerCertificates[0].Raw) != senderID.Local().ID {
			w.WriteHeader(403)
			return
		}
		if r.URL.Path == "/v1/pair" {
			var body pairWire
			if json.NewDecoder(r.Body).Decode(&body) != nil {
				w.WriteHeader(400)
				return
			}
			tokenMu.Lock()
			old, newToken := firstToken, secondToken
			tokenMu.Unlock()
			if body.Token == old {
				oldOnce.Do(func() { close(oldEntered) })
				select {
				case <-oldRelease:
				case <-r.Context().Done():
					return
				}
				writeJSON(w, 202, pairResponse{ID: "old-remote-attempt", Status: "pending"})
				return
			}
			if body.Token == newToken && newToken != "" {
				newOnce.Do(func() { close(newEntered) })
				select {
				case <-newRelease:
				case <-r.Context().Done():
					return
				}
				writeJSON(w, 202, pairResponse{ID: "new-remote-attempt", Status: "pending"})
				return
			}
		} else if r.URL.Path == "/v1/pair/status" {
			var body struct{ ID string }
			if json.NewDecoder(r.Body).Decode(&body) != nil {
				w.WriteHeader(400)
				return
			}
			status := "pending"
			if body.ID == "old-remote-attempt" {
				status = "approved"
			}
			writeJSON(w, 200, pairResponse{ID: body.ID, Status: status})
			return
		}
		w.WriteHeader(404)
	}))
	ts.TLS = receiver.id.ServerTLS()
	ts.StartTLS()
	defer func() { releaseOld(); releaseNew(); ts.Close() }()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	ctx, cancel := context.WithCancel(context.Background())
	sender := authFixture()
	sender.cfg.StateDir = t.TempDir()
	sender.id = senderID
	sender.ctx = ctx
	sender.cancel = cancel
	sender.lanListener = listener
	sender.lanPort = listener.Addr().(*net.TCPAddr).Port
	sender.pairing = map[string]PairRequest{}
	sender.seen = map[string]time.Time{}
	sender.disk = diskState{Version: 1, Settings: Settings{DeviceName: senderID.Local().Name}, Addresses: map[string]string{}}
	defer func() { cancel(); releaseOld(); releaseNew(); sender.wg.Wait() }()
	address := strings.TrimPrefix(ts.URL, "https://")
	first, err := receiver.id.CreateInvitation(address)
	if err != nil {
		t.Fatal(err)
	}
	tokenMu.Lock()
	firstToken = first.Token
	tokenMu.Unlock()
	if err = sender.startPair(first); err != nil {
		t.Fatal(err)
	}
	select {
	case <-oldEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("old pair request not received")
	}
	// Same authenticated local cancellation action as the application UI.
	cancelAction := func() {
		path := strings.TrimPrefix(sender.URL(), sender.localOrigin)
		c := localRequest(sender, "GET", path, "", "", nil).Result().Cookies()[0]
		data, _ := json.Marshal(actionInput{Action: "rejectPair", ID: receiver.id.Local().ID})
		req := httptest.NewRequest("POST", sender.localOrigin+"/api/action", bytes.NewReader(data))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", sender.localOrigin)
		req.AddCookie(c)
		w := httptest.NewRecorder()
		sender.handleLocal(w, req)
		if w.Code != 200 {
			t.Fatalf("cancel pair: %d %s", w.Code, w.Body.String())
		}
	}
	cancelAction()
	second, err := receiver.id.CreateInvitation(address)
	if err != nil {
		t.Fatal(err)
	}
	tokenMu.Lock()
	secondToken = second.Token
	tokenMu.Unlock()
	if err = sender.startPair(second); err != nil {
		t.Fatal(err)
	}
	select {
	case <-newEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("new pair request not received")
	}
	releaseOld()
	// Old status poll uses a 1s tick; give the obsolete goroutine time to
	// receive its pending result and then the synthetic approved response.
	time.Sleep(1500 * time.Millisecond)
	if _, ok := sender.id.Peer(receiver.id.Local().ID); ok {
		t.Fatal("cancelled attempt was able to trust through a newer attempt")
	}
	sender.mu.Lock()
	current, exists := sender.pairing[receiver.id.Local().ID]
	sender.mu.Unlock()
	if !exists || current.RequestID == "old-remote-attempt" {
		t.Fatalf("new attempt overwritten by late initial response: %+v", current)
	}
	cancelAction()
	releaseNew()
}

func TestPeerSecurityOverlappingIncomingPairPreservesExistingAttempt(t *testing.T) {
	a, server, first, _ := peerFixture(t)
	outgoing := PairRequest{ID: first.Local().ID, Name: first.Local().Name, Direction: "outgoing", Status: "connecting", Attempt: randomID(), Expiry: time.Now().Add(time.Minute)}
	a.pairing[first.Local().ID] = outgoing
	inv, err := a.id.CreateInvitation(strings.TrimPrefix(server.URL, "https://"))
	if err != nil {
		t.Fatal(err)
	}
	c := peerTestClient(first, a.id.Local().ID)
	defer c.CloseIdleConnections()
	wire := pairWire{Token: inv.Token, Name: first.Local().Name, Address: "127.0.0.1:34567"}
	if status := peerTestRequest(t, c, server.URL, "POST", "/v1/pair", wire, nil, ""); status != 409 {
		t.Fatal("incoming overwrote outgoing attempt", status)
	}
	a.mu.Lock()
	current := a.pairing[first.Local().ID]
	delete(a.pairing, first.Local().ID)
	a.mu.Unlock()
	if current.Attempt != outgoing.Attempt || current.Direction != "outgoing" {
		t.Fatal("outgoing record corrupted", current)
	}
	// The refused collision should not consume an otherwise valid invite.
	if status := peerTestRequest(t, c, server.URL, "POST", "/v1/pair", wire, nil, ""); status != 202 {
		t.Fatal("invitation consumed by rejected collision", status)
	}
}

func TestLocalSecurityCancelInviteInvalidatesToken(t *testing.T) {
	a, server, first, _ := peerFixture(t)
	a.localOrigin = "http://127.0.0.1:43210"
	a.boot = map[string]time.Time{}
	a.sessions = map[string]time.Time{}
	inv, err := a.id.CreateInvitation(strings.TrimPrefix(server.URL, "https://"))
	if err != nil {
		t.Fatal(err)
	}
	path := strings.TrimPrefix(a.URL(), a.localOrigin)
	c := localRequest(a, "GET", path, "", "", nil).Result().Cookies()[0]
	payload, _ := json.Marshal(actionInput{Action: "cancelInvite"})
	req := httptest.NewRequest("POST", a.localOrigin+"/api/action", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", a.localOrigin)
	req.AddCookie(c)
	w := httptest.NewRecorder()
	a.handleLocal(w, req)
	if w.Code != 200 {
		t.Fatal("cancel invite", w.Code, w.Body.String())
	}
	pc := peerTestClient(first, a.id.Local().ID)
	defer pc.CloseIdleConnections()
	wire := pairWire{Token: inv.Token, Name: first.Local().Name, Address: "127.0.0.1:34567"}
	if status := peerTestRequest(t, pc, server.URL, "POST", "/v1/pair", wire, nil, ""); status != 403 {
		t.Fatal("cancelled UI invitation accepted", status)
	}
}

func TestPeerSecurityChunkTamperingAndReplayThroughHTTP(t *testing.T) {
	a, server, first, _ := peerFixture(t)
	if err := a.id.Trust(first.Local()); err != nil {
		t.Fatal(err)
	}
	c := peerTestClient(first, a.id.Local().ID)
	defer c.CloseIdleConnections()
	data := []byte("abc")
	sum := sha256.Sum256(data)
	offer, err := a.rx.CreateOffer(first.Local().ID, []transfer.File{{Path: "safe.txt", Size: 3, SHA256: fmt.Sprintf("%x", sum)}})
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err = a.approveReceive(offer.ID, root); err != nil {
		t.Fatal(err)
	}
	chunk := func(path string, offset int64, blob []byte) int {
		req, e := http.NewRequest("PUT", server.URL+chunkURL(offer.ID, path, offset), bytes.NewReader(blob))
		if e != nil {
			t.Fatal(e)
		}
		req.Header.Set("Content-Type", "application/octet-stream")
		resp, e := c.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, resp.Body)
		return resp.StatusCode
	}
	if status := chunk("safe.txt", -1, data); status != 400 {
		t.Fatal("negative offset admitted", status)
	}
	if status := chunk("../outside", 0, data); status != 409 {
		t.Fatal("unoffered path accepted", status)
	}
	if status := chunk("safe.txt", 0, []byte("bad")); status != 200 {
		t.Fatal("initial staged bytes refused", status)
	}
	if status := chunk("safe.txt", 0, data); status != 409 {
		t.Fatal("nonidentical retry admitted", status)
	}
	if status := chunk("safe.txt", 0, []byte("bad")); status != 200 {
		t.Fatal("identical retransmission refused", status)
	}
	finish := "/v1/offer/" + offer.ID + "/finish"
	if status := peerTestRequest(t, c, server.URL, "POST", finish, map[string]string{"path": "safe.txt"}, nil, ""); status != 409 {
		t.Fatal("hash-corrupted file published", status)
	}
	if _, err := os.Stat(filepath.Join(root, "safe.txt")); !os.IsNotExist(err) {
		t.Fatal("data published before integrity check", err)
	}
	if status := chunk("safe.txt", 0, data); status != 200 {
		t.Fatal("recovery chunk not accepted", status)
	}
	if status := peerTestRequest(t, c, server.URL, "POST", finish, map[string]string{"path": "safe.txt"}, nil, ""); status != 200 {
		t.Fatal("valid recovery failed", status)
	}
	got, err := os.ReadFile(filepath.Join(root, "safe.txt"))
	if err != nil || !bytes.Equal(got, data) {
		t.Fatal("recovered file differs", got, err)
	}
	// A peer can inspect its own transfer receipt but must never learn the
	// receiver's absolute selected destination, state directory or marker.
	response, err := c.Get(server.URL + "/v1/offer/" + offer.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(body, []byte(root)) || bytes.Contains(body, []byte(a.cfg.StateDir)) || bytes.Contains(body, []byte("marker")) {
		t.Fatal("private destination data leaked to sender", string(body))
	}
}

func TestPeerSecurityMalformedJSONRequestsRejected(t *testing.T) {
	a, server, first, _ := peerFixture(t)
	if err := a.id.Trust(first.Local()); err != nil {
		t.Fatal(err)
	}
	c := peerTestClient(first, a.id.Local().ID)
	defer c.CloseIdleConnections()
	for _, test := range []struct{ body, ct string }{
		{"{", "application/json"},
		{"{}{}", "application/json"},
		{`{"unknown":true}`, "application/json"},
		{"{}", "text/plain"},
		{strings.Repeat(" ", maxJSON+1), "application/json"},
	} {
		req, err := http.NewRequest("POST", server.URL+"/v1/offer", strings.NewReader(test.body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", test.ct)
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 400 {
			t.Fatal("malformed request was not rejected", resp.StatusCode, string(body))
		}
	}
	if len(a.rx.List()) != 0 {
		t.Fatal("invalid requests created an offer")
	}
}
