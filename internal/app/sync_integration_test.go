package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"offlinebridge/internal/syncplan"
	"offlinebridge/internal/transfer"
)

func syncWrite(t *testing.T, dir, name, value string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(name))
	if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(p, []byte(value), 0600); e != nil {
		t.Fatal(e)
	}
}
func syncRead(t *testing.T, dir, name string) string {
	t.Helper()
	b, e := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
	if e != nil {
		t.Fatal(e)
	}
	return string(b)
}
func syncF(p, v string) syncplan.File {
	h := sha256.Sum256([]byte(v))
	return syncplan.File{Path: p, Size: int64(len(v)), SHA256: fmt.Sprintf("%x", h[:])}
}

func syncPair(t *testing.T) (*App, *App, *browserAPI, *browserAPI) {
	t.Helper()
	a := startTestApp(t, "Left laptop", "", "")
	b := startTestApp(t, "Right phone", "", "")
	aa := browser(t, a)
	bb := browser(t, b)
	pairApps(t, a, b, aa, bb)
	return a, b, aa, bb
}
func pendingOffer(t *testing.T, receiver *App, profile string) transfer.Offer {
	t.Helper()
	var out transfer.Offer
	waitFor(t, 8*time.Second, func() bool {
		for _, o := range receiver.rx.List() {
			receiver.mu.Lock()
			g := receiver.disk.SyncOffers[o.ID]
			receiver.mu.Unlock()
			if g == profile && o.Status == transfer.StatusPending {
				out = o
				return true
			}
		}
		return false
	}, "pending real sync offer")
	return out
}
func receiveReview(t *testing.T, b *App, web *browserAPI, p Profile, o transfer.Offer) syncPreview {
	t.Helper()
	web.action(map[string]any{"action": "accept", "id": o.ID}, nil)
	waitFor(t, 16*time.Second, func() bool { x, ok := b.rx.Get(o.ID); return ok && x.Status == transfer.StatusCompleted }, "real sync file offer complete")
	var v syncPreview
	web.action(map[string]any{"action": "reviewIncoming", "id": o.ID}, &v)
	if v.ProfileID != p.ID || v.OfferID != o.ID {
		t.Fatalf("grant mismatch: %+v", v)
	}
	return v
}
func commitReview(t *testing.T, w *browserAPI, p Profile, v syncPreview) map[string]any {
	t.Helper()
	var out map[string]any
	w.action(map[string]any{"action": "commitIncoming", "profileId": p.ID, "planId": v.ID}, &out)
	return out
}

func TestSyncActualTwoPeerEditedFolderWorkflow(t *testing.T) {
	a, b, aa, bb := syncPair(t)
	left, right := t.TempDir(), t.TempDir()
	for _, d := range []string{left, right} {
		syncWrite(t, d, "work/story.md", "original")
	}
	var pa, pb Profile
	aa.action(map[string]any{"action": "addProfile", "peerId": b.id.Local().ID, "name": "Writing", "root": left}, &pa)
	bb.action(map[string]any{"action": "addProfile", "peerId": a.id.Local().ID, "name": "Writing", "root": right}, &pb)
	var v syncPreview
	aa.action(map[string]any{"action": "previewSync", "id": pa.ID}, &v)
	if len(v.Actions) != 0 {
		t.Fatalf("equal start: %+v", v.Actions)
	}
	pb, _ = b.getProfile(pb.ID)
	pa, _ = a.getProfile(pa.ID)
	if pb.RemoteGrantID != pa.ID || pa.RemoteGrantID != pb.ID {
		t.Fatal("one device preview did not establish bilateral identity", pa, pb)
	}
	common, e := b.readBaseline(pb)
	if e != nil || common["work/story.md"] != syncF("work/story.md", "original") {
		t.Fatal("receiver didn't record both-confirmed baseline", common, e)
	}
	syncWrite(t, left, "work/story.md", "revision by editor")
	syncWrite(t, left, "only-left.txt", "left")
	syncWrite(t, right, "only-right.txt", "right")
	aa.action(map[string]any{"action": "previewSync", "id": pa.ID}, &v)
	if len(v.Actions) != 3 {
		t.Fatal(v.Actions)
	}
	var jobs map[string]any
	aa.action(map[string]any{"action": "applySync", "id": pa.ID, "planId": v.ID}, &jobs)
	oa := pendingOffer(t, a, pa.ID)
	ob := pendingOffer(t, b, pb.ID)
	va := receiveReview(t, a, aa, pa, oa)
	vb := receiveReview(t, b, bb, pb, ob)
	found := false
	for _, x := range vb.Incoming {
		if x.Original == "work/story.md" && x.Kind == "replace" && x.Expected != nil {
			found = true
		}
	}
	if !found {
		t.Fatal("one-sided edit became a first-sync conflict", vb.Incoming)
	}
	_ = commitReview(t, aa, pa, va)
	result := commitReview(t, bb, pb, vb)
	if len(result["versions"].([]any)) != 1 {
		t.Fatal("replacement must create exactly one prior version", result)
	}
	for _, root := range []string{left, right} {
		if syncRead(t, root, "work/story.md") != "revision by editor" || syncRead(t, root, "only-left.txt") != "left" || syncRead(t, root, "only-right.txt") != "right" {
			t.Fatal(root)
		}
	}
	// One offer may be re-opened after a UI disconnect. Its old receipt
	// cannot undo a local edit made after the successful first application.
	syncWrite(t, right, "work/story.md", "later private edit")
	replay, e := b.reviewIncoming(ob.ID)
	if e != nil {
		t.Fatal(e)
	}
	for _, x := range replay.Incoming {
		if x.Kind != "already-applied" {
			t.Fatal("replay not recognized", x)
		}
	}
	if _, e = b.commitIncoming(pb.ID, replay.ID); e != nil || syncRead(t, right, "work/story.md") != "later private edit" {
		t.Fatal(e)
	}
	vs, e := b.listProfileVersions(context.Background(), pb.ID, "work/story.md")
	if e != nil || len(vs) != 1 {
		t.Fatal(vs, e)
	}
	if _, e = b.restoreProfileVersion(context.Background(), pb.ID, "work/story.md", vs[0].ID, "original-safe-copy.md"); e != nil || syncRead(t, right, "original-safe-copy.md") != "original" {
		t.Fatal(e)
	}
}

// Stage a completed fixture through the actual local, bound receiver, not
// by forging transfer manager status. No public or user data are involved.
func fixtureSyncOffer(t *testing.T, receiver *App, p Profile, files map[string]string) transfer.Offer {
	t.Helper()
	fs := []transfer.File{}
	for name, v := range files {
		f := syncF(name, v)
		fs = append(fs, transfer.File{Path: name, Size: f.Size, SHA256: f.SHA256})
	}
	o, e := receiver.rx.CreatePinnedOffer(p.PeerID, fs)
	if e != nil {
		t.Fatal(e)
	}
	sf := make([]syncplan.File, 0, len(fs))
	for _, one := range fs {
		sf = append(sf, syncplan.File{Path: one.Path, Size: one.Size, SHA256: one.SHA256})
	}
	ancestors, er := receiver.senderAncestors(p, sf)
	if er != nil {
		t.Fatal(er)
	}
	pairs, er := receiver.captureOfferAncestors(p, fs, ancestors)
	if er != nil {
		t.Fatal(er)
	}
	receiver.mu.Lock()
	receiver.disk.SyncAncestors[o.ID] = pairs
	receiver.disk.SyncOffers[o.ID] = p.ID
	receiver.disk.SyncSourceGrants[o.ID] = p.RemoteGrantID
	e = receiver.saveLocked()
	receiver.mu.Unlock()
	if e != nil {
		t.Fatal(e)
	}
	if e = receiver.approveReceive(o.ID, ""); e != nil {
		t.Fatal(e)
	}
	for _, f := range fs {
		v := files[f.Path]
		if len(v) > 0 {
			_, e = receiver.rx.WriteChunk(p.PeerID, o.ID, f.Path, 0, strings.NewReader(v), int64(len(v)))
			if e != nil {
				t.Fatal(e)
			}
		}
		if e = receiver.rx.Finish(p.PeerID, o.ID, f.Path); e != nil {
			t.Fatal(e)
		}
	}
	o, _ = receiver.rx.Get(o.ID)
	return o
}
func fixtureGrant(t *testing.T) (*App, Profile, string) {
	t.Helper()
	a := startTestApp(t, "Receiver", "", "")
	b := startTestApp(t, "Sender", "", "")
	if e := a.id.Trust(b.id.Local()); e != nil {
		t.Fatal(e)
	}
	dir := t.TempDir()
	p, e := a.addProfile(b.id.Local().ID, "Notes", dir)
	if e != nil {
		t.Fatal(e)
	}
	p, e = a.bindLineage(p, randomID(), true)
	if e != nil {
		t.Fatal(e)
	}
	return a, p, dir
}
func TestSyncMissingLocalDoesNotResurrectDeleteAndConcurrentEditRetained(t *testing.T) {
	b, p, root := fixtureGrant(t)
	same := syncF("gone/same", "old")
	changed := syncF("gone/changed", "old2")
	base := syncplan.Snapshot{same.Path: same, changed.Path: changed}
	if e := b.saveBaseline(p, base); e != nil {
		t.Fatal(e)
	}
	o := fixtureSyncOffer(t, b, p, map[string]string{same.Path: "old", changed.Path: "peer revision"})
	v, e := b.reviewIncoming(o.ID)
	if e != nil {
		t.Fatal(e)
	}
	var copy string
	for _, act := range v.Incoming {
		switch act.Original {
		case same.Path:
			if act.Kind != "keep-deletion" {
				t.Fatal(act)
			}
		case changed.Path:
			if act.Kind != "conflict" || act.Target == changed.Path {
				t.Fatal(act)
			}
			copy = act.Target
		}
	}
	if _, e = b.commitIncoming(p.ID, v.ID); e != nil {
		t.Fatal(e)
	}
	for _, f := range []string{same.Path, changed.Path} {
		if _, e = os.Lstat(filepath.Join(root, filepath.FromSlash(f))); !errors.Is(e, os.ErrNotExist) {
			t.Fatal("intentionally deleted file resurrected", f, e)
		}
	}
	if syncRead(t, root, copy) != "peer revision" {
		t.Fatal("conflict edit not preserved")
	}
}
func TestSyncConflictsIdempotentAcrossOffersAndRestart(t *testing.T) {
	b, p, root := fixtureGrant(t)
	syncWrite(t, root, "doc.md", "local edit")
	base := syncF("doc.md", "ancestor")
	if e := b.saveBaseline(p, syncplan.Snapshot{base.Path: base}); e != nil {
		t.Fatal(e)
	}
	makeOffer := func() transfer.Offer { return fixtureSyncOffer(t, b, p, map[string]string{"doc.md": "remote edit"}) }
	o := makeOffer()
	v, e := b.reviewIncoming(o.ID)
	if e != nil {
		t.Fatal(e)
	}
	target := v.Incoming[0].Target
	if target == "doc.md" || v.Incoming[0].Kind != "conflict" {
		t.Fatal(v.Incoming)
	}
	if _, e = b.commitIncoming(p.ID, v.ID); e != nil {
		t.Fatal(e)
	}
	if syncRead(t, root, "doc.md") != "local edit" || syncRead(t, root, target) != "remote edit" {
		t.Fatal(target)
	}
	o2 := makeOffer()
	v, e = b.reviewIncoming(o2.ID)
	if e != nil || v.Incoming[0].Kind != "skip" || v.Incoming[0].Target != target {
		t.Fatal("another offer duplicated keep-both", v, e)
	}
	if _, e = b.commitIncoming(p.ID, v.ID); e != nil {
		t.Fatal(e)
	}
	s, e := syncplan.Scan(root)
	if e != nil || len(s) != 2 {
		t.Fatal(s, e)
	}
	cfg := b.cfg
	_ = b.Close()
	cfg.ListenAddr = "127.0.0.1:0"
	again, e := Start(cfg)
	if e != nil {
		t.Fatal(e)
	}
	defer again.Close()
	v, e = again.reviewIncoming(o.ID)
	if e != nil || v.Incoming[0].Kind != "already-applied" {
		t.Fatal("reboot lost durable receipt", v, e)
	}
}
func TestSyncStaleReceiptProfileRemovalAndRootReplacement(t *testing.T) {
	b, p, root := fixtureGrant(t)
	o := fixtureSyncOffer(t, b, p, map[string]string{"proposal": "new"})
	v, e := b.reviewIncoming(o.ID)
	if e != nil {
		t.Fatal(e)
	}
	moved := root + "-renamed"
	if e = os.Rename(root, moved); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = os.RemoveAll(moved) })
	if e = os.Mkdir(root, 0700); e != nil {
		t.Fatal(e)
	}
	if _, e = b.commitIncoming(p.ID, v.ID); !errors.Is(e, syncplan.ErrGrantReplaced) {
		t.Fatal("new path occupant accepted", e)
	}
	if _, e := os.Lstat(filepath.Join(root, "proposal")); !errors.Is(e, os.ErrNotExist) {
		t.Fatal(e)
	}
	if e = b.removeProfile(p.ID); e != nil {
		t.Fatal(e)
	}
	newP, e := b.addProfile(p.PeerID, p.Name, root)
	if e != nil || newP.ID == p.ID {
		t.Fatal(newP, e)
	}
	if _, e = b.reviewIncoming(o.ID); e == nil {
		t.Fatal("old completed offer adopted by new same-name grant")
	}
}
func TestSyncBatchBoundsAndReceiptNull(t *testing.T) {
	files := make([]syncplan.File, transfer.MaxFiles+1)
	for i := range files {
		files[i] = syncF(fmt.Sprintf("f-%04d", i), "")
	}
	b := splitSyncBatches(files)
	if len(b) != 2 || len(b[0]) != transfer.MaxFiles || len(b[1]) != 1 {
		t.Fatal(len(b))
	}
	var cv compareWire
	if e := json.Unmarshal([]byte(`{"name":"test","files":null}`), &cv); e == nil {
		t.Fatal("null interpreted as empty folder")
	}
}

func TestSyncManifestRejectsAmbiguousJSON(t *testing.T) {
	v := syncF("x", "abc")
	m := fmt.Sprintf(`{"x":{"path":"x","size":3,"sha256":"%s"}}`, v.SHA256)
	for _, raw := range []string{
		`{"name":"A","files":{},"files":{}}`,
		`{"name":"A","name":"B","files":{}}`,
		`{"name":"A","unknown":1,"files":{}}`,
		fmt.Sprintf(`{"name":"A","files":{"x":{"path":"x","size":2,"size":3,"sha256":"%s"}}}`, v.SHA256),
		fmt.Sprintf(`{"name":"A","files":{"x":%s,"x":%s}}`, m[5:len(m)-1], m[5:len(m)-1]),
		`{"name":"A","files":{"x":{"path":"x","sha256":"0"}}}`,
	} {
		var c compareWire
		if e := json.Unmarshal([]byte(raw), &c); e == nil {
			t.Fatalf("ambiguous JSON accepted: %s", raw)
		}
	}
	var valid compareWire
	if e := json.Unmarshal([]byte(`{"name":"A","sourceGrantId":"`+strings.Repeat("a", 32)+`","files":`+m+`}`), &valid); e != nil || valid.Files["x"] != v {
		t.Fatal(valid, e)
	}
}

func TestSyncRemoteLineageMustBeManuallyLinkedAndCannotFollowRecreatedName(t *testing.T) {
	a, b, aa, bb := syncPair(t)
	left, right := t.TempDir(), t.TempDir()
	syncWrite(t, left, "record", "first ancestor")
	syncWrite(t, right, "record", "first ancestor")
	pa, e := a.addProfile(b.id.Local().ID, "Shared", left)
	if e != nil {
		t.Fatal(e)
	}
	pb, e := b.addProfile(a.id.Local().ID, "Shared", right)
	if e != nil {
		t.Fatal(e)
	}
	if _, _, e = a.previewAuto(context.Background(), pa); !errors.Is(e, errUnboundLineage) {
		t.Fatal("background comparison must not link an unknown remote folder", e)
	}
	var v syncPreview
	aa.action(map[string]any{"action": "previewSync", "id": pa.ID}, &v)
	pa, _ = a.getProfile(pa.ID)
	pb, _ = b.getProfile(pb.ID)
	if pa.RemoteGrantID != pb.ID || pb.RemoteGrantID != pa.ID {
		t.Fatal(pa, pb)
	}
	if e = b.removeProfile(pb.ID); e != nil {
		t.Fatal(e)
	}
	other := t.TempDir()
	syncWrite(t, other, "record", "different owner's folder")
	fresh, e := b.addProfile(pb.PeerID, pb.Name, other)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = a.previewSync(pa.ID); e == nil {
		t.Fatal("old local grant adopted re-created remote profile")
	}
	if _, e = b.previewSync(fresh.ID); e == nil {
		t.Fatal("unlinked newly created remote profile adopted previous receiving scope")
	}
	if live, _ := b.getProfile(fresh.ID); live.RemoteGrantID != "" {
		t.Fatal(live)
	}
	if e = a.removeProfile(pa.ID); e != nil {
		t.Fatal(e)
	}
	newA, e := a.addProfile(pa.PeerID, pa.Name, left)
	if e != nil {
		t.Fatal(e)
	}
	bb.action(map[string]any{"action": "previewSync", "id": fresh.ID}, &v)
	if len(v.Actions) != 1 || v.Actions[0].Kind != syncplan.KindConflict {
		t.Fatal("previous grant's ancestry leaked", v.Actions)
	}
	newA, _ = a.getProfile(newA.ID)
	fresh, _ = b.getProfile(fresh.ID)
	if newA.RemoteGrantID != fresh.ID || fresh.RemoteGrantID != newA.ID {
		t.Fatal("fresh explicit link failed")
	}
	if s, e := a.readBaseline(newA); e != nil || len(s) != 0 {
		t.Fatal("old checkpoint used as first run", s, e)
	}
	if old, e := a.readBaseline(pa); e != nil || old["record"] != syncF("record", "first ancestor") {
		t.Fatal("old private lineage unexpectedly overwritten", old, e)
	}
}

func TestSyncAutoEnvelopeNeverDowngradesInvalidRequests(t *testing.T) {
	id := strings.Repeat("x", 32)
	for _, extra := range []string{`null`, `{}`, `{"sourceGrantId":"bad","sourceEpoch":"bad"}`, `{"sourceGrantId":"` + id + `","sourceEpoch":"` + id + `","sourceEpoch":"` + id + `"}`, `{"sourceGrantId":"` + id + `","sourceEpoch":"` + id + `","other":"x"}`} {
		raw := `{"name":"Scratch","sourceGrantId":"` + id + `","files":{},"auto":` + extra + `}`
		var w compareWire
		if e := json.Unmarshal([]byte(raw), &w); e == nil {
			t.Fatal("invalid auto interpreted as ordinary/manual compare", raw)
		}
	}
	var r compareAnswer
	if e := json.Unmarshal([]byte(`{"grantId":"`+id+`","files":{},"auto":{"mode":"safe","mode":"off"}}`), &r); e == nil {
		t.Fatal("duplicate mode accepted")
	}
}

// The scheduler owns network orchestration; this test stops between receipt
// approval, plaintext review and final publication to make the last-moment
// local-writer case deterministic. It uses real paired and manually bound
// compare sessions, not a hand-built allowlist.
func TestSyncAutoRechecksPrivateAndLiveEffectsSeparately(t *testing.T) {
	a, b, _, _ := syncPair(t)
	if a.id.Local().ID > b.id.Local().ID {
		a, b = b, a
	}
	dirA, dirB := t.TempDir(), t.TempDir()
	syncWrite(t, dirA, "journal", "v1")
	syncWrite(t, dirB, "journal", "v1")
	p, e := a.addProfile(b.id.Local().ID, "Private notebook", dirA)
	if e != nil {
		t.Fatal(e)
	}
	q, e := b.addProfile(a.id.Local().ID, "Private notebook", dirB)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = a.previewSync(p.ID); e != nil {
		t.Fatal(e)
	}
	if e = a.setAutoMode(p.ID, "safe", true); e != nil {
		t.Fatal(e)
	}
	if e = b.setAutoMode(q.ID, "safe", true); e != nil {
		t.Fatal(e)
	}
	p, _ = a.getProfile(p.ID)
	q, _ = b.getProfile(q.ID)
	syncWrite(t, dirA, "journal", "peer revision")
	ctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	v, answer, e := a.previewAuto(ctx, p)
	if e != nil {
		t.Fatal(e)
	}
	plan, e := a.installAutoSession(p, v, answer)
	if e != nil || len(plan.Outgoing) != 1 {
		t.Fatal(plan, e)
	}
	f := plan.Outgoing[0]
	files := []transfer.File{{Path: f.Path, Size: f.Size, SHA256: f.SHA256}}
	permit, e := b.authorizeAutoOffer(q, p.PeerID, p.ID, &plan.Permit, files, randomID())
	// A profile's peer is not its owner's identity. The wrong device cannot
	// reuse the grant/epoch/session bearer, even with byte-for-byte file data.
	if e == nil {
		t.Fatal("consent accepted wrong sending device", permit)
	}
	permit, e = b.authorizeAutoOffer(q, a.id.Local().ID, p.ID, &plan.Permit, files, randomID())
	if e != nil {
		t.Fatal(e)
	}
	o, e := b.rx.CreatePinnedOffer(a.id.Local().ID, files)
	if e != nil {
		t.Fatal(e)
	}
	expectedAnc, e := a.senderAncestors(p, []syncplan.File{f})
	if e != nil {
		t.Fatal(e)
	}
	pairs, e := b.captureOfferAncestors(q, files, expectedAnc)
	if e != nil {
		t.Fatal(e)
	}
	b.mu.Lock()
	b.disk.SyncAncestors[o.ID] = pairs
	b.disk.SyncOffers[o.ID] = q.ID
	b.disk.SyncSourceGrants[o.ID] = p.ID
	b.disk.AutoOffers[o.ID] = permit
	e = b.saveLocked()
	b.mu.Unlock()
	if e != nil {
		t.Fatal(e)
	}
	bad := permit
	bad.ClientID = randomID()
	if e = b.approveReceiveAuto(o.ID, bad); e == nil {
		t.Fatal("forged receipt staged unreviewed bytes")
	}
	if got, _ := b.rx.Get(o.ID); got.Status != transfer.StatusPending {
		t.Fatal(got.Status)
	}
	if e = b.approveReceiveAuto(o.ID, permit); e != nil {
		t.Fatal(e)
	}
	if _, e = b.rx.WriteChunk(a.id.Local().ID, o.ID, f.Path, 0, strings.NewReader("peer revision"), f.Size); e != nil {
		t.Fatal(e)
	}
	if e = b.rx.Finish(a.id.Local().ID, o.ID, f.Path); e != nil {
		t.Fatal(e)
	}
	incoming, e := b.reviewIncoming(o.ID)
	if e != nil || len(incoming.Incoming) != 1 || incoming.Incoming[0].Kind != "replace" {
		t.Fatal(incoming, e)
	}
	syncWrite(t, dirB, "journal", "a later local edit")
	if _, e = b.commitIncomingAuto(q.ID, incoming.ID, permit); e == nil {
		t.Fatal("stale automatic change replaced an edited local file")
	}
	if syncRead(t, dirB, "journal") != "a later local edit" {
		t.Fatal("user edit lost")
	}
	manual, e := b.reviewIncoming(o.ID)
	if e != nil || len(manual.Incoming) != 1 || manual.Incoming[0].Kind != "conflict" {
		t.Fatal(manual, e)
	}
	if _, e = b.commitIncomingAuto(q.ID, manual.ID, permit); e == nil {
		t.Fatal("auto applied a conflict under an alternate name")
	}
	manual, e = b.reviewIncoming(o.ID)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = b.commitIncoming(q.ID, manual.ID); e != nil {
		t.Fatal(e)
	}
	if syncRead(t, dirB, "journal") != "a later local edit" || syncRead(t, dirB, manual.Incoming[0].Target) != "peer revision" {
		t.Fatal("manual recovery did not preserve both")
	}
	if b.rx.IsPinned(o.ID) {
		t.Fatal("durably applied receipt not unpinned")
	}
}

func TestSyncExplicitDiscardInvalidatesPriorReview(t *testing.T) {
	b, p, r := fixtureGrant(t)
	o := fixtureSyncOffer(t, b, p, map[string]string{"data": "input"})
	v, e := b.reviewIncoming(o.ID)
	if e != nil {
		t.Fatal(e)
	}
	if e = b.discardSyncReceipt(o.ID); e != nil {
		t.Fatal(e)
	}
	if _, e = b.commitIncoming(p.ID, v.ID); e == nil {
		t.Fatal("discarded data remained eligible for apply")
	}
	if _, e = b.reviewIncoming(o.ID); e == nil {
		t.Fatal("discarded receipt stayed active")
	}
	if got, e := os.Lstat(filepath.Join(r, "data")); !errors.Is(e, os.ErrNotExist) {
		t.Fatal(got, e)
	}
}

func TestSyncManualPreviewStoresOnlyFingerprintsAndRechecksAncestry(t *testing.T) {
	a, b, _, _ := syncPair(t)
	l, r := t.TempDir(), t.TempDir()
	syncWrite(t, l, "n", "ours")
	syncWrite(t, r, "n", "theirs")
	pa, e := a.addProfile(b.id.Local().ID, "Reviews", l)
	if e != nil {
		t.Fatal(e)
	}
	_, e = b.addProfile(a.id.Local().ID, "Reviews", r)
	if e != nil {
		t.Fatal(e)
	}
	v, e := a.previewSync(pa.ID)
	if e != nil || len(v.Actions) != 1 || v.Actions[0].Kind != syncplan.KindConflict {
		t.Fatal(v, e)
	}
	a.mu.Lock()
	c, ok := a.previews[v.ID]
	a.mu.Unlock()
	if !ok || len(c.LocalDigest) != 64 || len(c.RemoteDigest) != 64 || len(c.BaseDigest) != 64 || c.Local != nil || c.Remote != nil || c.Base != nil || c.Actions != nil {
		t.Fatalf("retained full manual manifests %#v", c)
	}
	pa, _ = a.getProfile(pa.ID)
	ours := syncF("n", "ours")
	if e = a.saveBaseline(pa, syncplan.Snapshot{"n": ours}); e != nil {
		t.Fatal(e)
	}
	if _, e = a.applySync(pa.ID, v.ID); e == nil || !strings.Contains(e.Error(), "history changed") {
		t.Fatal("stale consent reinterpreted under another common ancestor", e)
	}
	if syncRead(t, l, "n") != "ours" || syncRead(t, r, "n") != "theirs" {
		t.Fatal("stale preview changed a user file")
	}
}
func TestSyncPreviewCacheGloballyBoundsIncomingDecisions(t *testing.T) {
	a := &App{}
	now := time.Now()
	for n := 0; n < 20; n++ {
		v := syncPreview{ID: fmt.Sprint(n), ProfileID: "p", OfferID: fmt.Sprint(n), Expiry: now.Add(time.Minute * time.Duration(n+1)), Incoming: make([]incomingAction, 512)}
		a.storePreviewLocked(v)
	}
	count := 0
	for _, v := range a.previews {
		count += len(v.Incoming)
	}
	if len(a.previews) != 4 || count != 2048 {
		t.Fatal(len(a.previews), count)
	}
	if _, ok := a.previews["19"]; !ok {
		t.Fatal("newest offer evicted")
	}
}

func includesChoice(x incomingAction, q string) bool {
	for _, v := range x.Choices {
		if v == q {
			return true
		}
	}
	return false
}

func TestSyncExplicitPrimaryChoiceRestoresOriginalAndConverges(t *testing.T) {
	a, b, aa, bb := syncPair(t)
	l, r := t.TempDir(), t.TempDir()
	for _, root := range []string{l, r} {
		syncWrite(t, root, "story", "ancestor")
	}
	p, e := a.addProfile(b.id.Local().ID, "Editorial", l)
	if e != nil {
		t.Fatal(e)
	}
	q, e := b.addProfile(a.id.Local().ID, "Editorial", r)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = a.previewSync(p.ID); e != nil {
		t.Fatal(e)
	}
	syncWrite(t, l, "story", "author copy")
	syncWrite(t, r, "story", "editor copy")
	var v syncPreview
	aa.action(map[string]any{"action": "previewSync", "id": p.ID}, &v)
	if len(v.Actions) != 1 || v.Actions[0].Kind != syncplan.KindConflict {
		t.Fatal(v.Actions)
	}
	if _, e = a.applySync(p.ID, v.ID); e != nil {
		t.Fatal(e)
	}
	o := pendingOffer(t, b, q.ID)
	v = receiveReview(t, b, bb, q, o)
	if len(v.Incoming) != 1 {
		t.Fatal(v)
	}
	late := pendingOffer(t, a, p.ID) // B's old divergent contents, not yet reviewed
	c := v.Incoming[0]
	if c.OriginalPath != "story" || !includesChoice(c, "use-peer") || c.Choices[0] != "keep-both" || !fileEqual(c.PrimaryExpected, &[]syncplan.File{syncF("story", "editor copy")}[0]) {
		t.Fatal(c)
	}
	// Invalid/unconfirmed requests do not consume the actual human review.
	for _, tc := range []struct {
		ch      map[string]string
		confirm bool
	}{{map[string]string{"story": "use-peer"}, false}, {map[string]string{"story": "restore-peer"}, true}, {map[string]string{"unreviewed": "use-peer"}, true}} {
		if _, e = b.commitIncomingWithChoices(q.ID, v.ID, tc.ch, tc.confirm); e == nil {
			t.Fatal("unapproved or unoffered decision accepted", tc)
		}
	}
	if syncRead(t, r, "story") != "editor copy" {
		t.Fatal("confirmation failure changed original")
	}
	result, e := b.commitIncomingWithChoices(q.ID, v.ID, map[string]string{"story": "use-peer"}, true)
	if e != nil || len(result["versions"].([]string)) != 1 {
		t.Fatal(result, e)
	}
	if syncRead(t, r, "story") != "author copy" {
		t.Fatal("primary not resolved")
	}
	if _, e = os.Lstat(filepath.Join(r, c.Target)); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("unexpected alternate on chosen primary", e)
	}
	vs, e := b.listProfileVersions(context.Background(), q.ID, "story")
	if e != nil || len(vs) != 1 || vs[0].Previous != syncF("story", "editor copy") {
		t.Fatal(vs, e)
	}
	next, e := a.previewSync(p.ID)
	if e != nil || len(next.Actions) != 0 {
		t.Fatal("matching primaries did not converge", next.Actions, e)
	}
	// This old opposite-direction receipt predates the *new* common primary.
	// It cannot masquerade as a fresh one-sided edit after first convergence.
	lateView := receiveReview(t, a, aa, p, late)
	if len(lateView.Incoming) != 1 || lateView.Incoming[0].Kind != "conflict" || lateView.Incoming[0].Target == "story" {
		t.Fatal("old opposite transfer was promoted into primary replacement", lateView.Incoming)
	}
	if _, e = a.commitIncoming(p.ID, lateView.ID); e != nil {
		t.Fatal(e)
	}
	if syncRead(t, l, "story") != "author copy" || syncRead(t, l, lateView.Incoming[0].Target) != "editor copy" {
		t.Fatal("delayed opposite transfer undid primary convergence")
	}

	if _, e = b.restoreProfileVersion(context.Background(), q.ID, "story", vs[0].ID, "editor-restored"); e != nil || syncRead(t, r, "editor-restored") != "editor copy" {
		t.Fatal("original local conflict version unavailable", e)
	}
	replay, e := b.reviewIncoming(o.ID)
	if e != nil || len(replay.Incoming[0].Choices) != 0 {
		t.Fatal("completed choice replay was writable", replay, e)
	}
}
func TestSyncPrimaryChoiceRefusesChangedFileAndRequiresNewConfirmation(t *testing.T) {
	b, p, r := fixtureGrant(t)
	syncWrite(t, r, "doc", "first local")
	o := fixtureSyncOffer(t, b, p, map[string]string{"doc": "remote"})
	v, e := b.reviewIncoming(o.ID)
	if e != nil {
		t.Fatal(e)
	}
	syncWrite(t, r, "doc", "intervening edit")
	if _, e = b.commitIncomingWithChoices(p.ID, v.ID, map[string]string{"doc": "use-peer"}, true); e == nil {
		t.Fatal("stale primary precondition accepted")
	}
	if syncRead(t, r, "doc") != "intervening edit" {
		t.Fatal("local edit lost")
	}
	v, e = b.reviewIncoming(o.ID)
	if e != nil || v.Incoming[0].Kind != "conflict" || v.Incoming[0].Choices[0] != "keep-both" {
		t.Fatal("old nondefault intent silently reused", v, e)
	}
	target := v.Incoming[0].Target
	if _, e = b.commitIncoming(p.ID, v.ID); e != nil {
		t.Fatal(e)
	}
	if syncRead(t, r, "doc") != "intervening edit" || syncRead(t, r, target) != "remote" {
		t.Fatal("default didn't preserve both")
	}
}
func TestSyncExplicitRestoreDeletedPrimaryOnlyWhileAbsent(t *testing.T) {
	b, p, r := fixtureGrant(t)
	old := syncF("deleted", "baseline")
	if e := b.saveBaseline(p, syncplan.Snapshot{old.Path: old}); e != nil {
		t.Fatal(e)
	}
	o := fixtureSyncOffer(t, b, p, map[string]string{"deleted": "remote edit"})
	v, e := b.reviewIncoming(o.ID)
	if e != nil || !includesChoice(v.Incoming[0], "restore-peer") || includesChoice(v.Incoming[0], "use-peer") {
		t.Fatal(v, e)
	}
	if _, e = b.commitIncomingWithChoices(p.ID, v.ID, map[string]string{"deleted": "restore-peer"}, false); e == nil {
		t.Fatal("restored without confirmation")
	}
	syncWrite(t, r, "deleted", "another local file")
	if _, e = b.commitIncomingWithChoices(p.ID, v.ID, map[string]string{"deleted": "restore-peer"}, true); e == nil {
		t.Fatal("recreated local file overwritten")
	}
	if syncRead(t, r, "deleted") != "another local file" {
		t.Fatal("new local file lost")
	}
	// For the separate still-absent original, explicit restore really does
	// restore the peer copy at its original name, with no overwrite.
	f := syncF("also-gone", "old")
	if e = b.saveBaseline(p, syncplan.Snapshot{old.Path: old, f.Path: f}); e != nil {
		t.Fatal(e)
	}
	o = fixtureSyncOffer(t, b, p, map[string]string{f.Path: "old"})
	v, e = b.reviewIncoming(o.ID)
	if e != nil || v.Incoming[0].Choices[0] != "keep-deletion" {
		t.Fatal(v, e)
	}
	if _, e = b.commitIncomingWithChoices(p.ID, v.ID, map[string]string{f.Path: "restore-peer"}, true); e != nil || syncRead(t, r, f.Path) != "old" {
		t.Fatal(e)
	}
}

func TestSyncBackgroundOffExchangesNoManifestAndDoesNotScan(t *testing.T) {
	a, b, _, _ := syncPair(t)
	l, r := t.TempDir(), t.TempDir()
	p, e := a.addProfile(b.id.Local().ID, "Consent", l)
	if e != nil {
		t.Fatal(e)
	}
	q, e := b.addProfile(a.id.Local().ID, "Consent", r)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = a.previewSync(p.ID); e != nil {
		t.Fatal(e)
	}
	if e = a.setAutoMode(p.ID, "review", false); e != nil {
		t.Fatal(e)
	}
	p, _ = a.getProfile(p.ID)
	// Either full scan would now fail; the remote OFF result must precede both.
	link := filepath.Join(l, "unread-link")
	if e = os.Symlink(t.TempDir(), link); e != nil {
		t.Skip(e)
	}
	if _, _, e = a.previewBackground(context.Background(), p, false); !errors.Is(e, errPeerBackgroundOff) {
		t.Fatal("off not checked before local scan", e)
	}
	if e = os.Remove(link); e != nil {
		t.Fatal(e)
	}
	if e = b.setAutoMode(q.ID, "review", false); e != nil {
		t.Fatal(e)
	}
	snapshot, proof, e := a.previewBackground(context.Background(), p, false)
	if e != nil || proof.Mode != "review" || proof.SessionID != "" || len(snapshot.Actions) != 0 {
		t.Fatal(snapshot, proof, e)
	}
	b.autoMu.Lock()
	n := len(b.autoSessions)
	b.autoMu.Unlock()
	if n != 0 {
		t.Fatal("review-only metadata created safe write permit")
	}
}

func TestSyncAncestryFencedAgainAtLivePublication(t *testing.T) {
	b, p, r := fixtureGrant(t)
	old := syncF("entry", "common")
	syncWrite(t, r, old.Path, "common")
	if e := b.saveBaseline(p, syncplan.Snapshot{old.Path: old}); e != nil {
		t.Fatal(e)
	}
	o := fixtureSyncOffer(t, b, p, map[string]string{"entry": "remote edit"})
	v, e := b.reviewIncoming(o.ID)
	if e != nil || v.Incoming[0].Kind != "replace" {
		t.Fatal(v, e)
	}
	// A later comparison changed common lineage even though the materialized
	// local document still has the hash on the old preview.
	other := syncF("entry", "different common history")
	if e = b.saveBaseline(p, syncplan.Snapshot{other.Path: other}); e != nil {
		t.Fatal(e)
	}
	if _, e = b.commitIncoming(p.ID, v.ID); e == nil {
		t.Fatal("older lineage was admitted into newer checkpoint")
	}
	if syncRead(t, r, old.Path) != "common" {
		t.Fatal("stale source replaced prior bytes")
	}
	v, e = b.reviewIncoming(o.ID)
	if e != nil || v.Incoming[0].Kind != "conflict" || v.Incoming[0].Target == old.Path {
		t.Fatal(v, e)
	}
}
func TestSyncMissingAncestorProofIsNotAnUnambiguousNewFile(t *testing.T) {
	b, p, r := fixtureGrant(t)
	o := fixtureSyncOffer(t, b, p, map[string]string{"unseen": "peer"})
	b.mu.Lock()
	delete(b.disk.SyncAncestors, o.ID)
	b.mu.Unlock()
	v, e := b.reviewIncoming(o.ID)
	if e != nil || v.Incoming[0].Kind != "conflict" || !includesChoice(v.Incoming[0], "restore-peer") {
		t.Fatal(v, e)
	}
	if _, e = b.commitIncoming(p.ID, v.ID); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Lstat(filepath.Join(r, "unseen")); !errors.Is(e, os.ErrNotExist) {
		t.Fatal(e)
	}
	if syncRead(t, r, v.Incoming[0].Target) != "peer" {
		t.Fatal("legacy content not recoverable under alternate name")
	}
	f := syncF("unseen", "future")
	files := []transfer.File{{Path: f.Path, Size: f.Size, SHA256: f.SHA256}}
	if _, e = b.captureOfferAncestors(p, files, nil); e == nil {
		t.Fatal("missing map interpreted as null")
	}
	if _, e = b.captureOfferAncestors(p, files, map[string]*syncplan.File{"other": nil}); e == nil {
		t.Fatal("different key admitted")
	}
	if pairs, e := b.captureOfferAncestors(p, files, map[string]*syncplan.File{"unseen": nil}); e != nil || len(pairs) != 1 || pairs["unseen"].Sender != nil || pairs["unseen"].Receiver != nil {
		t.Fatal(pairs, e)
	}
}
func TestSyncWorstCaseEscapedMetadataStaysInsidePeerBodyBudget(t *testing.T) {
	files := make([]syncplan.File, 512)
	prefix := strings.Repeat("&", 225) + "/"
	for i := range files {
		p := strings.Repeat(prefix, 4) + fmt.Sprintf("%04d.txt", i)
		files[i] = syncF(p, "a")
	}
	batches := splitSyncBatches(files)
	if len(batches) < 2 {
		t.Fatal("worst-case offer not split")
	}
	for _, bb := range batches {
		wire := offerWire{Profile: "X", GrantID: strings.Repeat("g", 32), SourceGrantID: strings.Repeat("s", 32), ClientID: strings.Repeat("c", 32), Ancestors: map[string]*syncplan.File{}}
		for _, f := range bb {
			copy := f
			wire.Files = append(wire.Files, transfer.File{Path: f.Path, Size: f.Size, SHA256: f.SHA256})
			wire.Ancestors[f.Path] = &copy
		}
		raw, e := json.Marshal(wire)
		if e != nil || len(raw) >= maxJSON {
			t.Fatal(len(raw), e)
		}
	}
}
func TestSyncStageLargeBatchKeepsBoundedDescriptors(t *testing.T) {
	if _, e := os.ReadDir("/proc/self/fd"); e != nil {
		t.Skip("Linux /proc fd metrics unavailable")
	}
	b, p, r := fixtureGrant(t)
	const count = 256
	files := make([]syncplan.File, count)
	for i := range files {
		name := fmt.Sprintf("note-%03d", i)
		syncWrite(t, r, name, "demo")
		files[i] = syncF(name, "demo")
	}
	start, e := os.ReadDir("/proc/self/fd")
	if e != nil {
		t.Skip(e)
	}
	stopped := make(chan struct{})
	result := make(chan int, 1)
	go func() {
		highest := len(start)
		tick := time.NewTicker(time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-tick.C:
				entries, er := os.ReadDir("/proc/self/fd")
				if er == nil && len(entries) > highest {
					highest = len(entries)
				}
			case <-stopped:
				result <- highest
				return
			}
		}
	}()
	ids, e := b.stageProfileFiles(context.Background(), p, files)
	close(stopped)
	highest := <-result
	if e != nil || len(ids) != count {
		t.Fatal(len(ids), e)
	}
	if highest-len(start) > 50 {
		t.Fatalf("retained per-file directory handles: baseline=%d peak=%d for %d files", len(start), highest, count)
	}
	t.Logf("bounded private stage: %d files, peak %d vs baseline %d FDs", count, highest, len(start))
	b.cleanupFreshStages(ids)
	if syncRead(t, r, "note-000") != "demo" {
		t.Fatal("stage cleanup touched source")
	}
}

func TestSyncUnchangedCommonDoesNotRewriteCheckpoint(t *testing.T) {
	b, p, _ := fixtureGrant(t)
	f := syncF("doc", "one")
	tree := syncplan.Snapshot{f.Path: f}
	if _, e := b.reconcile(p, tree, tree); e != nil {
		t.Fatal(e)
	}
	name, e := b.checkpointPath(p)
	if e != nil {
		t.Fatal(e)
	}
	old, e := os.Lstat(name)
	if e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 4; i++ {
		if _, e = b.reconcile(p, tree, tree); e != nil {
			t.Fatal(e)
		}
	}
	again, e := os.Lstat(name)
	if e != nil || !os.SameFile(old, again) || !old.ModTime().Equal(again.ModTime()) {
		t.Fatal("idle comparisons rewrote immutable common checkpoint", e)
	}
}

func TestSyncCompletionFailureKeepsStageAndReplaysExactReceipt(t *testing.T) {
	b, p, root := fixtureGrant(t)
	o := fixtureSyncOffer(t, b, p, map[string]string{"notes/today": "contents"})
	v, e := b.reviewIncoming(o.ID)
	if e != nil {
		t.Fatal(e)
	}
	state := filepath.Join(b.cfg.StateDir, "state.json")
	back := state + ".prior-test"
	if e = os.Rename(state, back); e != nil {
		t.Fatal(e)
	}
	if e = os.Mkdir(state, 0700); e != nil {
		t.Fatal(e)
	}
	// All per-file intents/snapshots are in their own durable directories.
	// Only the final app-level completion save fails this time.
	_, e = b.commitIncoming(p.ID, v.ID)
	if e == nil {
		t.Fatal("missing simulated write failure")
	}
	b.mu.Lock()
	applied := b.disk.AppliedSync[o.ID]
	last := b.disk.Profiles[p.ID].LastSync
	b.mu.Unlock()
	if applied || !last.Equal(p.LastSync) || !b.rx.IsPinned(o.ID) || syncRead(t, root, "notes/today") != "contents" {
		t.Fatal("undurable success incorrectly exposed", applied, last, e)
	}
	if _, e = os.Stat(filepath.Join(b.cfg.StateDir, "sync-incoming", o.ID)); e != nil {
		t.Fatal("lost private pending recovery copy", e)
	}
	if e = os.Remove(state); e != nil {
		t.Fatal(e)
	}
	if e = os.Rename(back, state); e != nil {
		t.Fatal(e)
	}
	syncWrite(t, root, "notes/today", "a newer local note")
	v, e = b.reviewIncoming(o.ID)
	if e != nil {
		t.Fatal(e)
	}
	if len(v.Incoming) != 1 || v.Incoming[0].Kind != "already-applied" {
		t.Fatal(v.Incoming)
	}
	if _, e = b.commitIncoming(p.ID, v.ID); e != nil {
		t.Fatal(e)
	}
	b.mu.Lock()
	applied = b.disk.AppliedSync[o.ID]
	b.mu.Unlock()
	if !applied || b.rx.IsPinned(o.ID) || syncRead(t, root, "notes/today") != "a newer local note" {
		t.Fatal("replay was not safely finalized")
	}
}
