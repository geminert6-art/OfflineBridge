package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"offlinebridge/internal/identity"
	"offlinebridge/internal/syncplan"
	"offlinebridge/internal/transfer"
)

// Use an actual receiver App and authenticated HTTPS client. Pick the lower
// certificate fingerprint as the synthetic initiator, so coordinator election
// is deterministic. The fixture's source grant represents the user's bound
// remote folder; no network discovery or arbitrary filesystem access is used.
type autoSecurityFixture struct {
	a                                         *App
	peer                                      *identity.Store
	outsider                                  *identity.Store
	client                                    *http.Client
	base, dir, root, sourceGrant, sourceEpoch string
	p                                         Profile
}

func autoFixture(t *testing.T) *autoSecurityFixture {
	t.Helper()
	d1, d2 := t.TempDir(), t.TempDir()
	i1, e := identity.Open(filepath.Join(d1, "identity"), "First")
	if e != nil {
		t.Fatal(e)
	}
	i2, e := identity.Open(filepath.Join(d2, "identity"), "Second")
	if e != nil {
		t.Fatal(e)
	}
	receiverDir, source := d1, i2
	if i1.Local().ID < i2.Local().ID {
		receiverDir, source = d2, i1
	}
	a := startTestApp(t, "Auto receiver", receiverDir, "")
	if source.Local().ID >= a.id.Local().ID {
		t.Fatal("bad deterministic coordinator fixture")
	}
	outsider, e := identity.Open(filepath.Join(t.TempDir(), "identity"), "Other peer")
	if e != nil {
		t.Fatal(e)
	}
	for _, d := range []identity.Device{source.Local(), outsider.Local()} {
		if e = a.id.Trust(d); e != nil {
			t.Fatal(e)
		}
	}
	root := t.TempDir()
	syncWrite(t, root, "story.txt", "original")
	p, e := a.addProfile(source.Local().ID, "Documents", root)
	if e != nil {
		t.Fatal(e)
	}
	c := peerTestClient(source, a.id.Local().ID)
	t.Cleanup(c.CloseIdleConnections)
	f := &autoSecurityFixture{a: a, peer: source, outsider: outsider, client: c, base: "https://" + a.PeerAddress(), dir: receiverDir, root: root, p: p, sourceGrant: randomID(), sourceEpoch: randomID()}
	return f
}
func (f *autoSecurityFixture) bind(t *testing.T) {
	t.Helper()
	var answer compareAnswer
	initial := compareWire{Name: f.p.Name, SourceGrantID: f.sourceGrant, Files: syncplan.Snapshot{"story.txt": syncF("story.txt", "original")}}
	status := peerTestRequest(t, f.client, f.base, "POST", "/v1/sync/compare", initial, &answer, "")
	if status != 200 || answer.GrantID != f.p.ID {
		t.Fatalf("manual compare %d %+v", status, answer)
	}
	var ok bool
	f.p, ok = f.a.getProfile(f.p.ID)
	if !ok || f.p.RemoteGrantID != f.sourceGrant {
		t.Fatal("lineage not bound")
	}
}
func (f *autoSecurityFixture) setMode(t *testing.T, mode string) {
	t.Helper()
	web := browser(t, f.a)
	web.action(map[string]any{"action": "setAutoMode", "profileId": f.p.ID, "autoMode": mode, "confirmAuto": true}, nil)
	var ok bool
	f.p, ok = f.a.getProfile(f.p.ID)
	if !ok || modeOf(f.p) != mode {
		t.Fatal("local consent not changed", f.p)
	}
}
func (f *autoSecurityFixture) bgProbe() backgroundProbe {
	return backgroundProbe{Name: f.p.Name, GrantID: f.p.ID, SourceGrantID: f.sourceGrant}
}
func (f *autoSecurityFixture) bgCompare(epoch string, wantSafe bool) compareWire {
	files := syncplan.Snapshot{"story.txt": syncF("story.txt", "remote revision"), "new.txt": syncF("new.txt", "new remote bytes")}
	request := compareWire{Name: f.p.Name, GrantID: f.p.ID, SourceGrantID: f.sourceGrant, Files: files, Background: true, TargetEpoch: epoch}
	if wantSafe {
		request.Auto = &AutoCompareRequest{SourceGrantID: f.sourceGrant, SourceEpoch: f.sourceEpoch}
	}
	return request
}
func (f *autoSecurityFixture) compare(t *testing.T) AutoCompareAnswer {
	t.Helper()
	var proof backgroundProof
	if status := peerTestRequest(t, f.client, f.base, "POST", "/v1/sync/background", f.bgProbe(), &proof, ""); status != 200 || proof.GrantID != f.p.ID || proof.Epoch != f.p.AutoEpoch {
		t.Fatalf("background consent proof %d %+v", status, proof)
	}
	var answer compareAnswer
	request := f.bgCompare(proof.Epoch, modeOf(f.p) == "safe")
	if status := peerTestRequest(t, f.client, f.base, "POST", "/v1/sync/compare", request, &answer, ""); status != 200 || answer.Auto == nil || answer.GrantID != f.p.ID {
		t.Fatalf("auto compare %d %+v", status, answer)
	}
	return *answer.Auto
}
func asTransfer(f syncplan.File) transfer.File {
	return transfer.File{Path: f.Path, Size: f.Size, SHA256: f.SHA256}
}
func (f *autoSecurityFixture) offer(answer AutoCompareAnswer, files ...syncplan.File) offerWire {
	o := offerWire{Profile: f.p.Name, GrantID: f.p.ID, SourceGrantID: f.sourceGrant, ClientID: randomID(), Auto: &AutoSendPermit{SessionID: answer.SessionID, SourceEpoch: f.sourceEpoch, TargetEpoch: answer.Epoch}}
	o.Ancestors = map[string]*syncplan.File{}
	for _, x := range files {
		o.Files = append(o.Files, asTransfer(x))
		if x.Path == "story.txt" {
			base := syncF("story.txt", "original")
			o.Ancestors[x.Path] = &base
		} else {
			o.Ancestors[x.Path] = nil
		}
	}
	return o
}
func (f *autoSecurityFixture) admit(t *testing.T, answer AutoCompareAnswer, x syncplan.File) (transfer.Offer, AutoOfferPermit, offerWire) {
	t.Helper()
	in := f.offer(answer, x)
	var out transfer.Offer
	if status := peerTestRequest(t, f.client, f.base, "POST", "/v1/offer", in, &out, ""); status != 201 || out.ID == "" {
		t.Fatalf("authorized offer %d %+v", status, out)
	}
	permit, ok := f.a.autoOffer(out.ID)
	if !ok {
		t.Fatal("authorized auto offer lacks persisted permit")
	}
	return out, permit, in
}
func (f *autoSecurityFixture) complete(t *testing.T, o transfer.Offer, permit AutoOfferPermit, data string) {
	t.Helper()
	// Background receiver processing may already have approved this verified
	// receipt. Either path must still require the same live session.
	current, ok := f.a.rx.Get(o.ID)
	if !ok {
		t.Fatal("offer missing")
	}
	if current.Status == transfer.StatusPending {
		if e := f.a.approveReceiveAuto(o.ID, permit); e != nil {
			current, _ = f.a.rx.Get(o.ID)
			if current.Status != transfer.StatusApproved {
				t.Fatal(e)
			}
		}
	}
	file := o.Files[0]
	req, e := http.NewRequest("PUT", f.base+chunkURL(o.ID, file.Path, 0), strings.NewReader(data))
	if e != nil {
		t.Fatal(e)
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, e := f.client.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("chunk %d %s", resp.StatusCode, body)
	}
	if status := peerTestRequest(t, f.client, f.base, "POST", "/v1/offer/"+o.ID+"/finish", map[string]string{"path": file.Path}, nil, ""); status != 200 {
		t.Fatal("finish", status)
	}
}

func TestAutoSecurityBilateralConsentAndForgedAutomaticOffers(t *testing.T) {
	f := autoFixture(t)
	// Peer auto claim must not bind an unlinked grant or change receiver mode.
	noBind := f.bgCompare(f.p.AutoEpoch, true)
	if status := peerTestRequest(t, f.client, f.base, "POST", "/v1/sync/compare", noBind, nil, ""); status != 403 {
		t.Fatal("automatic compare silently linked", status)
	}
	if e := f.a.setAutoMode(f.p.ID, "safe", true); e == nil {
		t.Fatal("safe mode enabled before manual lineage")
	}
	f.bind(t)
	if e := f.a.setAutoMode(f.p.ID, "safe", false); e == nil {
		t.Fatal("safe mode enabled without explicit confirmation")
	}
	if status := peerTestRequest(t, f.client, f.base, "POST", "/api/action", map[string]any{"action": "setAutoMode", "profileId": f.p.ID, "autoMode": "safe", "confirmAuto": true}, nil, ""); status != 404 {
		t.Fatal("peer reached local control action", status)
	}
	if status := peerTestRequest(t, f.client, f.base, "POST", "/v1/sync/background", f.bgProbe(), nil, ""); status != 403 {
		t.Fatal("Off mode leaked background consent", status)
	}
	if status := peerTestRequest(t, f.client, f.base, "POST", "/v1/sync/compare", f.bgCompare(f.p.AutoEpoch, true), nil, ""); status != 403 {
		t.Fatal("Off mode allowed background manifest exchange", status)
	}
	manualSpoof := f.bgCompare("", true)
	manualSpoof.Background = false
	if status := peerTestRequest(t, f.client, f.base, "POST", "/v1/sync/compare", manualSpoof, nil, ""); status != 400 {
		t.Fatal("Auto request tunneled through manual compare", status)
	}
	f.setMode(t, "review")
	review := f.compare(t)
	if review.Mode != "review" || review.SessionID != "" {
		t.Fatal("review mode granted automatic permission", review)
	}
	fake := f.offer(AutoCompareAnswer{SessionID: randomID(), Epoch: f.p.AutoEpoch}, syncF("new.txt", "new remote bytes"))
	if status := peerTestRequest(t, f.client, f.base, "POST", "/v1/offer", fake, nil, ""); status != 403 {
		t.Fatal("forged auto flag bypassed review mode", status)
	}
	f.setMode(t, "safe")
	var metadataOnly compareAnswer
	if status := peerTestRequest(t, f.client, f.base, "POST", "/v1/sync/compare", f.bgCompare(f.p.AutoEpoch, false), &metadataOnly, ""); status != 200 || metadataOnly.Auto == nil || metadataOnly.Auto.SessionID != "" || len(metadataOnly.Auto.AllowReceive) != 0 {
		t.Fatal("review-only caller was issued file capability on safe receiver", status, metadataOnly)
	}
	answer := f.compare(t)
	if answer.Mode != "safe" || !validGrantWire(answer.SessionID) || answer.Epoch != f.p.AutoEpoch || len(answer.AllowReceive) != 2 {
		t.Fatal("valid safe compare did not grant exact changes", answer)
	}
	allowed := syncF("new.txt", "new remote bytes")
	mutateCases := []func(*offerWire){
		func(o *offerWire) { o.Auto.SessionID = randomID() },
		func(o *offerWire) { o.Auto.TargetEpoch = randomID() },
		func(o *offerWire) { o.Auto.SourceEpoch = randomID() },
		func(o *offerWire) { o.GrantID = randomID() },
		func(o *offerWire) { o.SourceGrantID = randomID() },
		func(o *offerWire) {
			delete(o.Ancestors, o.Files[0].Path)
			o.Files[0].Path = "unapproved.txt"
			o.Ancestors["unapproved.txt"] = nil
		},
		func(o *offerWire) { o.Files[0].SHA256 = syncF("new.txt", "evil").SHA256 },
		func(o *offerWire) { o.Files[0].Size++ },
		func(o *offerWire) { o.Files = append(o.Files, o.Files[0]) },
	}
	for i, mutate := range mutateCases {
		in := f.offer(answer, allowed)
		mutate(&in)
		expected := 403
		if i == len(mutateCases)-1 {
			expected = 400
		}
		if status := peerTestRequest(t, f.client, f.base, "POST", "/v1/offer", in, nil, ""); status != expected {
			t.Fatalf("forgery %d expected %d got %d", i, expected, status)
		}
	}
	ordinary := f.offer(answer, allowed)
	ordinary.Profile = ""
	ordinary.GrantID = ""
	ordinary.SourceGrantID = ""
	if status := peerTestRequest(t, f.client, f.base, "POST", "/v1/offer", ordinary, nil, ""); status != 400 {
		t.Fatal("direct ordinary auto flag admitted", status)
	}
	outsider := peerTestClient(f.outside(), f.a.id.Local().ID)
	defer outsider.CloseIdleConnections()
	in := f.offer(answer, allowed)
	if status := peerTestRequest(t, outsider, f.base, "POST", "/v1/offer", in, nil, f.peer.Local().ID); status != 403 {
		t.Fatal("other cert reused auto session", status)
	}
	if len(f.a.rx.List()) != 0 {
		t.Fatal("invalid requests created receiver records")
	}
	o, permit, original := f.admit(t, answer, allowed)
	var duplicate transfer.Offer
	if status := peerTestRequest(t, f.client, f.base, "POST", "/v1/offer", original, &duplicate, ""); status != 200 || duplicate.ID != o.ID {
		t.Fatal("exact retry not idempotent", status)
	}
	samePath := f.offer(answer, allowed)
	if status := peerTestRequest(t, f.client, f.base, "POST", "/v1/offer", samePath, nil, ""); status != 403 {
		t.Fatal("path claimed twice under new client ID", status)
	}
	if permit.ClientID != original.ClientID || permit.SourceGrantID != f.sourceGrant || permit.LocalEpoch != f.p.AutoEpoch {
		t.Fatal("persisted permit lineage mismatch")
	}
}
func (f *autoSecurityFixture) outside() *identity.Store { return f.outsider }

func TestAutoSecurityModeChangeAndSessionExpiryFence(t *testing.T) {
	f := autoFixture(t)
	f.bind(t)
	f.setMode(t, "safe")
	answer := f.compare(t)
	o, permit, _ := f.admit(t, answer, syncF("new.txt", "new remote bytes"))
	// Simulate a genuinely elapsed local monotonic authorization deadline.
	f.a.autoMu.Lock()
	s := f.a.autoSessions[answer.SessionID]
	if s == nil {
		f.a.autoMu.Unlock()
		t.Fatal("missing session")
	}
	s.Expiry = time.Now().Add(-time.Second)
	f.a.autoMu.Unlock()
	late := f.offer(answer, syncF("story.txt", "remote revision"))
	if status := peerTestRequest(t, f.client, f.base, "POST", "/v1/offer", late, nil, ""); status != 403 {
		t.Fatal("expired session admitted new offer", status)
	}
	if f.a.autoPermitCurrent(f.p, o.ID, permit) {
		t.Fatal("expired in-memory session still live")
	}
	oldEpoch := f.p.AutoEpoch
	f.setMode(t, "review")
	if f.p.AutoEpoch == oldEpoch {
		t.Fatal("mode change did not rotate consent epoch")
	}
	if status := peerTestRequest(t, f.client, f.base, "POST", "/v1/sync/compare", f.bgCompare(oldEpoch, false), nil, ""); status != 403 {
		t.Fatal("stale background consent epoch disclosed manifest", status)
	}
	f.a.autoMu.Lock()
	_, still := f.a.autoSessions[answer.SessionID]
	f.a.autoMu.Unlock()
	if still {
		t.Fatal("mode change retained prior auto session")
	}
	if record, ok := f.a.rx.Get(o.ID); !ok || record.Status != "cancelled" {
		t.Fatal("old pending automatic transfer not cancelled", record.Status)
	}
	f.setMode(t, "safe")
	if status := peerTestRequest(t, f.client, f.base, "POST", "/v1/offer", late, nil, ""); status != 403 {
		t.Fatal("re-enabling revived prior session", status)
	}
}

func TestAutoSecurityNoOverwriteAfterLocalChangeAndReceiptReplay(t *testing.T) {
	f := autoFixture(t)
	f.bind(t)
	f.setMode(t, "safe")
	answer := f.compare(t)
	o, permit, _ := f.admit(t, answer, syncF("story.txt", "remote revision"))
	// Hold the app's scheduler out of the live-root effect for a moment by
	// making the independent edit BEFORE the final transfer publishes. Even
	// an active scheduler must detect that the agreed old hash changed.
	syncWrite(t, f.root, "story.txt", "independent local change")
	f.complete(t, o, permit, "remote revision")
	preview, e := f.a.reviewIncoming(o.ID)
	if e != nil {
		t.Fatal("completed staged data unavailable for manual review", e)
	}
	if len(preview.Incoming) != 1 || preview.Incoming[0].Kind != "conflict" {
		t.Fatalf("local edit not identified as conflict: %+v", preview.Incoming)
	}
	if _, e = f.a.commitIncomingAuto(f.p.ID, preview.ID, permit); e == nil {
		t.Fatal("automatic conflict publication accepted")
	}
	if got := syncRead(t, f.root, "story.txt"); got != "independent local change" {
		t.Fatal("automatic overwrite changed independent file", got)
	}
	if !f.a.rx.IsPinned(o.ID) {
		t.Fatal("unapplied verified receipt was not retained for review")
	}
	manual, e := f.a.reviewIncoming(o.ID)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = f.a.commitIncoming(f.p.ID, manual.ID); e != nil {
		t.Fatal("manual conflict preservation failed", e)
	}
	if got := syncRead(t, f.root, "story.txt"); got != "independent local change" {
		t.Fatal("manual conflict overwrote primary", got)
	}
	if target := manual.Incoming[0].Target; target == "story.txt" || syncRead(t, f.root, target) != "remote revision" {
		t.Fatal("conflict copy not preserved", target)
	}
	if _, e = f.a.commitIncoming(f.p.ID, manual.ID); e == nil {
		t.Fatal("single-use review replay accepted")
	}
	repeated, e := f.a.reviewIncoming(o.ID)
	if e != nil {
		t.Fatal(e)
	}
	if len(repeated.Incoming) != 1 || repeated.Incoming[0].Kind != "already-applied" {
		t.Fatal("receipt replay would create another copy", repeated.Incoming)
	}
}

func TestAutoSecurityRestartRequiresManualFallbackForCompletedReceipt(t *testing.T) {
	f := autoFixture(t)
	f.bind(t)
	f.setMode(t, "safe")
	answer := f.compare(t)
	o, permit, _ := f.admit(t, answer, syncF("story.txt", "remote revision"))
	// Make auto commit unsafe independent of scheduler timing. Keep verified
	// staged bytes by completing after the compared local state changed.
	syncWrite(t, f.root, "story.txt", "local edit before shutdown")
	f.complete(t, o, permit, "remote revision")
	if e := f.a.Close(); e != nil {
		t.Fatal(e)
	}
	restarted := startTestApp(t, "Auto receiver", f.dir, "")
	p, ok := restarted.getProfile(f.p.ID)
	if !ok || modeOf(p) != "safe" {
		t.Fatal("user's mode lost across restart")
	}
	if restarted.autoPermitCurrent(p, o.ID, permit) {
		t.Fatal("persisted receipt resurrected volatile automatic session")
	}
	if got := syncRead(t, f.root, "story.txt"); got != "local edit before shutdown" {
		t.Fatal("restart silently applied old auto receipt", got)
	}
	v, e := restarted.reviewIncoming(o.ID)
	if e != nil {
		t.Fatal("completed receipt was not retained", e)
	}
	if _, e = restarted.commitIncomingAuto(p.ID, v.ID, permit); e == nil {
		t.Fatal("restarted app accepted old automatic permit")
	}
	v, e = restarted.reviewIncoming(o.ID)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = restarted.commitIncoming(p.ID, v.ID); e != nil {
		t.Fatal("manual fallback failed", e)
	}
	if syncRead(t, f.root, "story.txt") != "local edit before shutdown" {
		t.Fatal("manual fallback overwrote independent primary")
	}
}

func TestAutoSecurityPullPermitOnlyExactOnce(t *testing.T) {
	f := autoFixture(t)
	f.bind(t)
	f.setMode(t, "safe")
	syncWrite(t, f.root, "local.txt", "new local bytes")
	answer := f.compare(t)
	local := syncF("local.txt", "new local bytes")
	if len(answer.AllowSend) != 1 || answer.AllowSend[0] != local {
		t.Fatal("unexpected automatic outgoing selection", answer)
	}
	permit := &AutoSendPermit{SessionID: answer.SessionID, SourceEpoch: f.sourceEpoch, TargetEpoch: answer.Epoch}
	bad := pullWire{Name: f.p.Name, GrantID: f.p.ID, ReturnGrantID: f.sourceGrant, Auto: permit, Paths: []syncplan.File{syncF("private.txt", "not selected")}}
	if status := peerTestRequest(t, f.client, f.base, "POST", "/v1/sync/pull", bad, nil, ""); status != 403 {
		t.Fatal("claimed path not in session was sent", status)
	}
	bad.Paths = []syncplan.File{local}
	bad.Paths[0].SHA256 = syncF("local.txt", "wrong hash").SHA256
	if status := peerTestRequest(t, f.client, f.base, "POST", "/v1/sync/pull", bad, nil, ""); status != 403 {
		t.Fatal("wrong content under approved name admitted", status)
	}
	// Admission claim is deliberately isolated from outgoing network transport.
	actual, e := f.a.authorizeAutoPull(f.p, f.peer.Local().ID, f.sourceGrant, permit, []syncplan.File{local})
	if e != nil || actual.SourceEpoch != f.p.AutoEpoch || actual.TargetEpoch != f.sourceEpoch {
		t.Fatal("exact pull denied", actual, e)
	}
	if _, e = f.a.authorizeAutoPull(f.p, f.peer.Local().ID, f.sourceGrant, permit, []syncplan.File{local}); e == nil {
		t.Fatal("pull capability used twice")
	}
}

func TestAutoSecurityCompareMalformedAndGrantRecreation(t *testing.T) {
	f := autoFixture(t)
	f.bind(t)
	rawCases := []string{
		fmt.Sprintf("{\"name\":%q,\"sourceGrantId\":%q,\"files\":null}", f.p.Name, f.sourceGrant),
		fmt.Sprintf("{\"name\":%q,\"name\":%q,\"sourceGrantId\":%q,\"files\":{}}", f.p.Name, f.p.Name, f.sourceGrant),
		fmt.Sprintf("{\"name\":%q,\"sourceGrantId\":%q,\"files\":{},\"files\":{}}", f.p.Name, f.sourceGrant),
		fmt.Sprintf("{\"name\":%q,\"sourceGrantId\":%q,\"files\":{\"x\":{\"path\":\"x\",\"size\":0,\"sha256\":%q},\"x\":{\"path\":\"x\",\"size\":0,\"sha256\":%q}}}", f.p.Name, f.sourceGrant, syncF("x", "").SHA256, syncF("x", "").SHA256),
	}
	for _, raw := range rawCases {
		req, e := http.NewRequest("POST", f.base+"/v1/sync/compare", strings.NewReader(raw))
		if e != nil {
			t.Fatal(e)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, e := f.client.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode < 400 {
			t.Fatalf("malformed compare accepted: %d %s", resp.StatusCode, body)
		}
	}
	f.setMode(t, "safe")
	answer := f.compare(t)
	old := f.p
	oldOffer := f.offer(answer, syncF("new.txt", "new remote bytes"))
	if e := f.a.removeProfile(old.ID); e != nil {
		t.Fatal(e)
	}
	newRoot := t.TempDir()
	syncWrite(t, newRoot, "private.txt", "different folder")
	replacement, e := f.a.addProfile(f.peer.Local().ID, old.Name, newRoot)
	if e != nil {
		t.Fatal(e)
	}
	if replacement.ID == old.ID {
		t.Fatal("grant ID was reused")
	}
	if status := peerTestRequest(t, f.client, f.base, "POST", "/v1/offer", oldOffer, nil, ""); status != 403 {
		t.Fatal("old grant accepted after recreated name", status)
	}
	oldRoute := "/v1/sync/manifest?name=" + old.Name + "&grantId=" + old.ID + "&sourceGrantId=" + f.sourceGrant
	if status := peerTestRequest(t, f.client, f.base, "GET", oldRoute, nil, nil, ""); status != 403 {
		t.Fatal("old grant read new same-name root", status)
	}
	oldCompare := compareWire{Name: old.Name, GrantID: old.ID, SourceGrantID: f.sourceGrant, Files: syncplan.Snapshot{}, Background: true, TargetEpoch: old.AutoEpoch, Auto: &AutoCompareRequest{SourceGrantID: f.sourceGrant, SourceEpoch: f.sourceEpoch}}
	if status := peerTestRequest(t, f.client, f.base, "POST", "/v1/sync/compare", oldCompare, nil, ""); status != 403 {
		t.Fatal("old auto grant compared new root", status)
	}
}

func TestPeerSecurityBoundRootReplacementRefused(t *testing.T) {
	f := autoFixture(t)
	f.bind(t)
	original := f.root
	old := original + "-old"
	if e := os.Rename(original, old); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = os.Rename(old, original+"-retained") })
	if e := os.Mkdir(original, 0700); e != nil {
		t.Fatal(e)
	}
	syncWrite(t, original, "not-shared.txt", "entirely different folder")
	route := "/v1/sync/manifest?name=" + f.p.Name + "&grantId=" + f.p.ID + "&sourceGrantId=" + f.sourceGrant
	req, e := http.NewRequest("GET", f.base+route, nil)
	if e != nil {
		t.Fatal(e)
	}
	resp, e := f.client.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 409 || bytes.Contains(body, []byte("not-shared.txt")) {
		t.Fatalf("replaced directory contents escaped grant: %d %s", resp.StatusCode, body)
	}
	in := compareWire{Name: f.p.Name, GrantID: f.p.ID, SourceGrantID: f.sourceGrant, Files: syncplan.Snapshot{}}
	if status := peerTestRequest(t, f.client, f.base, "POST", "/v1/sync/compare", in, nil, ""); status != 409 {
		t.Fatal("replacement compared despite root identity change", status)
	}
}

// Compile-time use of JSON here also documents that real wire structures are
// serialized by the standard encoder, independently of JS/browser rendering.
var _ = json.Valid

func TestPeerSecurityCompletedOldGrantReceiptCannotRetarget(t *testing.T) {
	f := autoFixture(t)
	f.bind(t)
	f.setMode(t, "safe")
	answer := f.compare(t)
	o, permit, _ := f.admit(t, answer, syncF("story.txt", "remote revision"))
	syncWrite(t, f.root, "story.txt", "independent edit")
	f.complete(t, o, permit, "remote revision")
	stale, e := f.a.reviewIncoming(o.ID)
	if e != nil {
		t.Fatal(e)
	}
	old := f.p
	if e = f.a.removeProfile(old.ID); e != nil {
		t.Fatal(e)
	}
	freshRoot := t.TempDir()
	syncWrite(t, freshRoot, "story.txt", "unrelated folder")
	fresh, e := f.a.addProfile(f.peer.Local().ID, old.Name, freshRoot)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = f.a.reviewIncoming(o.ID); e == nil {
		t.Fatal("old receipt review retargeted by same-name new grant")
	}
	if _, e = f.a.commitIncoming(fresh.ID, stale.ID); e == nil {
		t.Fatal("old preview applied to new grant")
	}
	if _, e = f.a.commitIncomingAuto(old.ID, stale.ID, permit); e == nil {
		t.Fatal("old auto commit survived removed grant")
	}
	if syncRead(t, freshRoot, "story.txt") != "unrelated folder" {
		t.Fatal("stale receipt exposed/overwrote unrelated root")
	}
	if syncRead(t, f.root, "story.txt") != "independent edit" {
		t.Fatal("removed grant wrote original root")
	}
	if !f.a.rx.IsPinned(o.ID) {
		t.Fatal("unapplied stale receipt silently lost")
	}
	if e = f.a.discardSyncReceipt(o.ID); e != nil {
		t.Fatal("explicit local receipt cleanup failed", e)
	}
	if f.a.rx.IsPinned(o.ID) {
		t.Fatal("explicit discard failed to free pin")
	}
	if syncRead(t, freshRoot, "story.txt") != "unrelated folder" || syncRead(t, f.root, "story.txt") != "independent edit" {
		t.Fatal("receipt cleanup touched user data")
	}
}

func TestPeerSecurityStartupCrashGapOrphanReceiptReconciliation(t *testing.T) {
	f := autoFixture(t)
	data := []byte("retained private receipt")
	file := asTransfer(syncF("private.txt", string(data)))
	// Emulate a killed process after receiver journaling succeeded, before the
	// app journal recorded immutable folder grant and auto-source metadata.
	pending, e := f.a.rx.CreatePinnedOffer(f.peer.Local().ID, []transfer.File{file})
	if e != nil {
		t.Fatal(e)
	}
	approved, e := f.a.rx.CreatePinnedOffer(f.peer.Local().ID, []transfer.File{file})
	if e != nil {
		t.Fatal(e)
	}
	done, e := f.a.rx.CreatePinnedOffer(f.peer.Local().ID, []transfer.File{file})
	if e != nil {
		t.Fatal(e)
	}
	for _, o := range []transfer.Offer{approved, done} {
		dest := filepath.Join(f.dir, "sync-incoming", o.ID)
		if e = os.MkdirAll(dest, 0700); e != nil {
			t.Fatal(e)
		}
		if e = f.a.rx.Approve(o.ID, dest); e != nil {
			t.Fatal(e)
		}
	}
	if _, e = f.a.rx.WriteChunk(f.peer.Local().ID, done.ID, file.Path, 0, bytes.NewReader(data), int64(len(data))); e != nil {
		t.Fatal(e)
	}
	if e = f.a.rx.Finish(f.peer.Local().ID, done.ID, file.Path); e != nil {
		t.Fatal(e)
	}
	if e = f.a.Close(); e != nil {
		t.Fatal(e)
	}
	restarted := startTestApp(t, "Auto receiver", f.dir, "")
	if o, ok := restarted.rx.Get(pending.ID); !ok || o.Status != "rejected" || restarted.rx.IsPinned(pending.ID) {
		t.Fatal("pending orphan not safely rejected and unpinned", o)
	}
	if o, ok := restarted.rx.Get(approved.ID); !ok || o.Status != "cancelled" {
		t.Fatal("approved orphan not safely cancelled", o)
	}
	if o, ok := restarted.rx.Get(done.ID); !ok || o.Status != "completed" || !restarted.rx.IsPinned(done.ID) {
		t.Fatal("completed orphan not preserved", o)
	}
	if got := syncRead(t, filepath.Join(f.dir, "sync-incoming", done.ID), file.Path); got != string(data) {
		t.Fatal("completed orphan bytes lost", got)
	}
	c := peerTestClient(f.peer, restarted.id.Local().ID)
	defer c.CloseIdleConnections()
	if status := peerTestRequest(t, c, "https://"+restarted.PeerAddress(), "GET", "/v1/offer/"+done.ID, nil, nil, ""); status != 403 {
		t.Fatal("orphan protected receipt exposed as ordinary transfer", status)
	}
	web := browser(t, restarted)
	payload, _ := json.Marshal(actionInput{Action: "accept", ID: done.ID})
	req, e := http.NewRequest("POST", restarted.localOrigin+"/api/action", bytes.NewReader(payload))
	if e != nil {
		t.Fatal(e)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", restarted.localOrigin)
	resp, e := web.client.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Fatal("orphan could be accepted as ordinary receive", resp.StatusCode)
	}
	if e = restarted.discardSyncReceipt(done.ID); e != nil {
		t.Fatal("cannot explicitly discard orphan", e)
	}
	if restarted.rx.IsPinned(done.ID) {
		t.Fatal("discarded orphan pin leaked")
	}
	if _, e = os.Stat(filepath.Join(f.dir, "sync-incoming", done.ID)); !os.IsNotExist(e) {
		t.Fatal("orphan private receipt cleanup failed", e)
	}
}
