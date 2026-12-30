package app

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"offlinebridge/internal/syncplan"
	"offlinebridge/internal/transfer"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestFilterMismatchBeforeEitherFolderIndexOrManifest(t *testing.T) {
	a, b, aa, bb := syncPair(t)
	left, right := t.TempDir(), t.TempDir()
	syncWrite(t, left, "credentials.env", "left secret")
	syncWrite(t, right, "credentials.env", "right secret")
	p, e := a.addProfile(b.id.Local().ID, "Project", left, []string{"credentials.env"})
	if e != nil {
		t.Fatal(e)
	}
	q, e := b.addProfile(a.id.Local().ID, "Project", right)
	if e != nil {
		t.Fatal(e)
	}
	var probes, lists atomic.Int32
	hook := func(w http.ResponseWriter, r *http.Request) bool {
		switch r.URL.Path {
		case "/v1/sync/policy":
			probes.Add(1)
		case "/v1/sync/compare", "/v1/sync/manifest", "/v1/sync/pull":
			lists.Add(1)
		}
		return false
	}
	ad, _ := countedPeerServer(t, a, hook)
	bd, _ := countedPeerServer(t, b, hook)
	aa.action(map[string]any{"action": "updateAddress", "peerId": b.id.Local().ID, "address": bd}, nil)
	bb.action(map[string]any{"action": "updateAddress", "peerId": a.id.Local().ID, "address": ad}, nil)
	doneA, okA := a.admitIndex(p.ID)
	doneB, okB := b.admitIndex(q.ID)
	if !okA || !okB {
		t.Fatal("fixture busy")
	}
	defer doneA()
	defer doneB()
	for _, x := range []struct {
		a *App
		p Profile
	}{{a, p}, {b, q}} {
		if _, e = x.a.previewSync(x.p.ID); e == nil || !strings.Contains(e.Error(), "exclusions differ") {
			t.Fatal(e)
		}
		live, _ := x.a.getProfile(x.p.ID)
		if live.RemoteGrantID != "" {
			t.Fatal("mismatch bound")
		}
	}
	if probes.Load() != 2 || lists.Load() != 0 {
		t.Fatal(probes.Load(), lists.Load())
	}
}
func TestFilteredFolderRealTransferAndNoLocalOrRemoteDeletion(t *testing.T) {
	a, b, aa, bb := syncPair(t)
	left, right := t.TempDir(), t.TempDir()
	for _, d := range []string{left, right} {
		syncWrite(t, d, "docs/shared.md", "ancestor")
	}
	for _, x := range []struct{ dir, content string }{{left, "left secret"}, {right, "right secret"}} {
		syncWrite(t, x.dir, ".env", x.content)
		syncWrite(t, x.dir, "private/token", x.content)
	}
	var p, q Profile
	aa.action(map[string]any{"action": "addProfile", "peerId": b.id.Local().ID, "name": "Project", "root": left, "exclusions": []string{"private", ".env"}}, &p)
	bb.action(map[string]any{"action": "addProfile", "peerId": a.id.Local().ID, "name": "Project", "root": right, "exclusions": []string{".ENV", "Private", "private/cache"}}, &q)
	if p.FilterDigest == "" || p.FilterDigest != q.FilterDigest || len(q.Exclusions) != 2 {
		t.Fatal(p, q)
	}
	v, e := a.previewSync(p.ID)
	if e != nil || len(v.Actions) != 0 || len(v.Local) != 1 || len(v.Remote) != 1 {
		t.Fatal(v, e)
	}
	p, _ = a.getProfile(p.ID)
	q, _ = b.getProfile(q.ID)
	if e = os.Remove(filepath.Join(right, ".env")); e != nil {
		t.Fatal(e)
	}
	syncWrite(t, left, "docs/shared.md", "included left edit")
	syncWrite(t, right, "docs/new.md", "included right file")
	syncWrite(t, left, "private/token", "changed local secret")
	v, e = a.previewSync(p.ID)
	if e != nil || len(v.Actions) != 2 {
		t.Fatal(v.Actions, e)
	}
	for _, act := range v.Actions {
		if act.Path != "docs/shared.md" && act.Path != "docs/new.md" {
			t.Fatal(act)
		}
	}
	if _, e = a.archiveLocal(p.ID, v.ID, ".env", true); !errors.Is(e, syncplan.ErrExcluded) {
		t.Fatal(e)
	}
	if _, e = a.applySync(p.ID, v.ID); e != nil {
		t.Fatal(e)
	}
	oa := pendingOffer(t, a, p.ID)
	ob := pendingOffer(t, b, q.ID)
	if len(oa.Files) != 1 || len(ob.Files) != 1 {
		t.Fatal(oa.Files, ob.Files)
	}
	va := receiveReview(t, a, aa, p, oa)
	vb := receiveReview(t, b, bb, q, ob)
	commitReview(t, aa, p, va)
	commitReview(t, bb, q, vb)
	for _, d := range []string{left, right} {
		if syncRead(t, d, "docs/shared.md") != "included left edit" || syncRead(t, d, "docs/new.md") != "included right file" {
			t.Fatal(d)
		}
	}
	if syncRead(t, left, ".env") != "left secret" || syncRead(t, left, "private/token") != "changed local secret" || syncRead(t, right, "private/token") != "right secret" {
		t.Fatal("excluded source changed")
	}
	if _, e = os.Lstat(filepath.Join(right, ".env")); !os.IsNotExist(e) {
		t.Fatal(e)
	}
	v, e = a.previewSync(p.ID)
	if e != nil || len(v.Actions) != 0 || len(v.Base) != 2 {
		t.Fatal(v, e)
	}
	if e = a.setAutoMode(p.ID, "safe", true); e != nil {
		t.Fatal(e)
	}
	if e = b.setAutoMode(q.ID, "safe", true); e != nil {
		t.Fatal(e)
	}
	p, _ = a.getProfile(p.ID)
	q, _ = b.getProfile(q.ID)
	leader, lp := a, p
	if b.id.Local().ID < a.id.Local().ID {
		leader, lp = b, q
	}
	syncWrite(t, right, "private/token", "another excluded edit")
	auto, ans, e := leader.previewBackground(t.Context(), lp, true)
	if e != nil || len(auto.Actions) != 0 || len(ans.AllowSend) != 0 || len(ans.AllowReceive) != 0 {
		t.Fatal(auto, ans, e)
	}
	want := syncF("private/token", "changed local secret")
	if e = a.saveBaseline(p, syncplan.Snapshot{want.Path: want}); !errors.Is(e, syncplan.ErrExcluded) {
		t.Fatal("excluded common history", e)
	}
}
func TestFilteredPeerRoutesFailClosedWithCorrectGuessOfPrivateHash(t *testing.T) {
	a, server, source, other := peerFixture(t)
	if e := a.id.Trust(source.Local()); e != nil {
		t.Fatal(e)
	}
	if e := a.id.Trust(other.Local()); e != nil {
		t.Fatal(e)
	}
	root := t.TempDir()
	syncWrite(t, root, "Private/Token", "known private bytes")
	syncWrite(t, root, "public/readme", "permitted")
	p, e := a.addProfile(source.Local().ID, "Project", root, []string{"PRIVATE"})
	if e != nil {
		t.Fatal(e)
	}
	grant := randomID()
	c := peerTestClient(source, a.id.Local().ID)
	defer c.CloseIdleConnections()
	o := peerTestClient(other, a.id.Local().ID)
	defer o.CloseIdleConnections()
	policy := syncPolicyWire{Name: p.Name, SourceGrantID: grant, FilterDigest: p.FilterDigest}
	var pa syncPolicyAnswer
	if code := peerTestRequest(t, c, server.URL, "POST", "/v1/sync/policy", policy, &pa, ""); code != 200 || pa.GrantID != p.ID || pa.FilterDigest != p.FilterDigest {
		t.Fatal(code, pa)
	}
	if live, _ := a.getProfile(p.ID); live.RemoteGrantID != "" {
		t.Fatal(live)
	}
	if code := peerTestRequest(t, o, server.URL, "POST", "/v1/sync/policy", policy, nil, ""); code != 403 {
		t.Fatal(code)
	}
	secret := syncF("Private/Token", "known private bytes")
	compare := compareWire{Name: p.Name, GrantID: p.ID, SourceGrantID: grant, FilterDigest: p.FilterDigest, Files: syncplan.Snapshot{secret.Path: secret}}
	if code := peerTestRequest(t, c, server.URL, "POST", "/v1/sync/compare", compare, nil, ""); code != 400 {
		t.Fatal(code)
	}
	if live, _ := a.getProfile(p.ID); live.RemoteGrantID != "" {
		t.Fatal(live)
	}
	compare.Files = syncplan.Snapshot{}
	compare.FilterDigest = ""
	if code := peerTestRequest(t, c, server.URL, "POST", "/v1/sync/compare", compare, nil, ""); code != 403 {
		t.Fatal(code)
	}
	compare.FilterDigest = p.FilterDigest
	var answer compareAnswer
	if code := peerTestRequest(t, c, server.URL, "POST", "/v1/sync/compare", compare, &answer, ""); code != 200 || len(answer.Files) != 1 || answer.Files["public/readme"].Path == "" {
		t.Fatal(code, answer)
	}
	path := "/v1/sync/manifest?name=" + url.QueryEscape(p.Name) + "&grantId=" + p.ID + "&sourceGrantId=" + grant
	if code := peerTestRequest(t, c, server.URL, "GET", path, nil, nil, ""); code != 403 {
		t.Fatal(code)
	}
	var manifest syncplan.Snapshot
	if code := peerTestRequest(t, c, server.URL, "GET", path+"&filterDigest="+p.FilterDigest, nil, &manifest, ""); code != 200 || len(manifest) != 1 {
		t.Fatal(code, manifest)
	}
	for _, path := range []string{secret.Path, "pRiVaTe/ToKeN"} {
		f := secret
		f.Path = path
		pull := pullWire{Name: p.Name, GrantID: p.ID, ReturnGrantID: grant, FilterDigest: p.FilterDigest, Paths: []syncplan.File{f}}
		if code := peerTestRequest(t, c, server.URL, "POST", "/v1/sync/pull", pull, nil, ""); code == 200 || code == 202 {
			t.Fatal(code)
		}
		presence := presenceWire{Name: p.Name, GrantID: p.ID, SourceGrantID: grant, FilterDigest: p.FilterDigest, Path: path}
		if code := peerTestRequest(t, c, server.URL, "POST", "/v1/sync/presence", presence, nil, ""); code != 403 {
			t.Fatal(code)
		}
		of := transfer.File{Path: path, SHA256: f.SHA256, Size: f.Size}
		offer := offerWire{Profile: p.Name, GrantID: p.ID, SourceGrantID: grant, FilterDigest: p.FilterDigest, ClientID: randomID(), Files: []transfer.File{of}, Ancestors: map[string]*syncplan.File{path: nil}}
		if code := peerTestRequest(t, c, server.URL, "POST", "/v1/offer", offer, nil, ""); code != 403 {
			t.Fatal(code)
		}
	}
	if e = a.setAutoMode(p.ID, "review", false); e != nil {
		t.Fatal(e)
	}
	p, _ = a.getProfile(p.ID)
	probe := backgroundProbe{Name: p.Name, GrantID: p.ID, SourceGrantID: grant}
	if code := peerTestRequest(t, c, server.URL, "POST", "/v1/sync/background", probe, nil, ""); code != 403 {
		t.Fatal(code)
	}
	probe.FilterDigest = p.FilterDigest
	var proof backgroundProof
	if code := peerTestRequest(t, c, server.URL, "POST", "/v1/sync/background", probe, &proof, ""); code != 200 || proof.FilterDigest != p.FilterDigest {
		t.Fatal(code, proof)
	}
	idle := idleWire{Name: p.Name, GrantID: p.ID, SourceGrantID: grant, SourceEpoch: randomID(), TargetEpoch: proof.Epoch}
	if code := peerTestRequest(t, c, server.URL, "POST", "/v1/sync/idle", idle, nil, ""); code != 403 {
		t.Fatal(code)
	}
	idle.FilterDigest = p.FilterDigest
	var hint idleReply
	if code := peerTestRequest(t, c, server.URL, "POST", "/v1/sync/idle", idle, &hint, ""); code != 200 || hint.Token == "" || hint.FilterDigest != p.FilterDigest {
		t.Fatal(code, hint)
	}
	if len(a.rx.List()) != 0 || syncRead(t, root, secret.Path) != "known private bytes" {
		t.Fatal("excluded receipt/effect")
	}
}
func TestFilterDigestEnvelopeRejectsDuplicatesAndNull(t *testing.T) {
	prefix := "{\"name\":\"Test\",\"sourceGrantId\":\"" + strings.Repeat("x", 32) + "\",\"files\":{},"
	for _, tail := range []string{"\"filterDigest\":null}", "\"filterDigest\":\"\",\"filterDigest\":\"\"}", "\"filterDigest\":5}"} {
		var v compareWire
		if e := json.Unmarshal([]byte(prefix+tail), &v); e == nil {
			t.Fatal(tail)
		}
	}
}
func TestMalformedPersistedFilterDoesNotOpenFolder(t *testing.T) {
	a, p, root := fixtureGrant(t)
	p.Exclusions = []string{"private"}
	p.FilterDigest = ""
	a.mu.Lock()
	a.disk.Profiles[p.ID] = p
	a.mu.Unlock()
	if _, e := a.activeGrant(p.ID); e == nil || !strings.Contains(e.Error(), "invalid stored folder exclusions") {
		t.Fatal(e)
	}
	syncWrite(t, root, "private/Token", "secret")
	if _, e := scanGranted(t.Context(), p); e == nil {
		t.Fatal("bad filter scan")
	}
	if e := profileAllowsSyncPaths(p, "private/Token"); e == nil {
		t.Fatal("bad filter allowed")
	}
}
func TestFilteredConflictAlternateDoesNotOverwriteExcludedTarget(t *testing.T) {
	a, b, aa, bb := syncPair(t)
	left, right := t.TempDir(), t.TempDir()
	original := syncF("note.txt", "left edit")
	blocked, e := syncplan.SuggestConflictPath(original.Path, original, syncplan.Snapshot{original.Path: original})
	if e != nil {
		t.Fatal(e)
	}
	for _, d := range []string{left, right} {
		syncWrite(t, d, "note.txt", "ancestor")
		syncWrite(t, d, blocked, "not part of this linked folder")
	}
	p, e := a.addProfile(b.id.Local().ID, "Notes", left, []string{blocked})
	if e != nil {
		t.Fatal(e)
	}
	q, e := b.addProfile(a.id.Local().ID, "Notes", right, []string{strings.ToUpper(blocked)})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = a.previewSync(p.ID); e != nil {
		t.Fatal(e)
	}
	p, _ = a.getProfile(p.ID)
	q, _ = b.getProfile(q.ID)
	syncWrite(t, left, original.Path, "left edit")
	syncWrite(t, right, original.Path, "right edit")
	v, e := a.previewSync(p.ID)
	if e != nil || len(v.Actions) != 1 || v.Actions[0].Kind != syncplan.KindConflict {
		t.Fatal(v.Actions, e)
	}
	if _, e = a.applySync(p.ID, v.ID); e != nil {
		t.Fatal(e)
	}
	oa := pendingOffer(t, a, p.ID)
	ob := pendingOffer(t, b, q.ID)
	va := receiveReview(t, a, aa, p, oa)
	vb := receiveReview(t, b, bb, q, ob)
	if len(vb.Incoming) != 1 || vb.Incoming[0].Kind != "conflict" || strings.EqualFold(vb.Incoming[0].Target, blocked) {
		t.Fatal(vb.Incoming)
	}
	commitReview(t, aa, p, va)
	commitReview(t, bb, q, vb)
	if syncRead(t, right, "note.txt") != "right edit" || syncRead(t, right, vb.Incoming[0].Target) != "left edit" {
		t.Fatal("wrong conflict bytes")
	}
	for _, d := range []string{left, right} {
		if syncRead(t, d, blocked) != "not part of this linked folder" {
			t.Fatal("excluded collision overwritten", d)
		}
	}
}
