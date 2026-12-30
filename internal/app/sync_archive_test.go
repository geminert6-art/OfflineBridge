package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"offlinebridge/internal/syncplan"
)

func TestSyncTwoPeerArchiveRequiresDistinctConfirmationAndRetainsLocalVersion(t *testing.T) {
	a, b, aa, bb := syncPair(t)
	left, right := t.TempDir(), t.TempDir()
	const path = "paper/travel.txt"
	const original = "bus leaves at 06:20"
	for _, d := range []string{left, right} {
		syncWrite(t, d, path, original)
	}
	var p, q Profile
	aa.action(map[string]any{"action": "addProfile", "peerId": b.id.Local().ID, "name": "Notebook", "root": left}, &p)
	bb.action(map[string]any{"action": "addProfile", "peerId": a.id.Local().ID, "name": "Notebook", "root": right}, &q)
	var v syncPreview
	preview := func() { aa.action(map[string]any{"action": "previewSync", "id": p.ID}, &v) }
	preview()
	if len(v.Actions) != 0 {
		t.Fatal(v.Actions)
	}
	if e := os.Remove(filepath.Join(right, filepath.FromSlash(path))); e != nil {
		t.Fatal(e)
	}
	preview()
	if len(v.Actions) != 1 || v.Actions[0].Kind != syncplan.KindReviewDelete || v.Actions[0].To != syncplan.Local {
		t.Fatal(v.Actions)
	}
	var normal map[string]any
	aa.action(map[string]any{"action": "applySync", "id": p.ID, "planId": v.ID}, &normal)
	if normal["outgoing"] != float64(0) || normal["incoming"] != float64(0) || syncRead(t, left, path) != original {
		t.Fatal("normal apply did not keep local survivor", normal)
	}
	if _, e := os.Stat(filepath.Join(right, path)); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("remote deletion was undone", e)
	}
	preview()
	if _, e := a.archiveLocal(p.ID, v.ID, path, false); e == nil || syncRead(t, left, path) != original {
		t.Fatal("unconfirmed archive accepted", e)
	}
	var result syncplan.ArchiveResult
	aa.action(map[string]any{"action": "archiveLocal", "profileId": p.ID, "planId": v.ID, "path": path, "confirmArchive": true}, &result)
	if !result.Archived || result.VersionID == "" || result.NewLocalFile {
		t.Fatal(result)
	}
	for _, d := range []string{left, right} {
		if _, e := os.Stat(filepath.Join(d, path)); !errors.Is(e, os.ErrNotExist) {
			t.Fatal("paired outcome incorrect", e)
		}
	}
	preview()
	if len(v.Actions) != 0 {
		t.Fatal("no convergence", v.Actions)
	}
	var inventory syncplan.HistoryPage
	aa.action(map[string]any{"action": "historyPaths", "profileId": p.ID}, &inventory)
	if inventory.Total != 1 || inventory.Paths[0].Path != path {
		t.Fatal(inventory)
	}
	bb.action(map[string]any{"action": "historyPaths", "profileId": q.ID}, &inventory)
	if inventory.Total != 0 {
		t.Fatal("local archive leaked to remote history", inventory)
	}
	var versions []syncplan.Version
	aa.action(map[string]any{"action": "listVersions", "profileId": p.ID, "path": path}, &versions)
	if len(versions) != 1 || versions[0].ID != result.VersionID || versions[0].Operation != "archive" || !versions[0].Committed {
		t.Fatal(versions)
	}
	aa.action(map[string]any{"action": "restoreVersion", "profileId": p.ID, "path": path, "versionId": result.VersionID, "targetPath": "recovered/travel.txt"}, nil)
	if syncRead(t, left, "recovered/travel.txt") != original {
		t.Fatal("lost archived content")
	}
}

func TestSyncArchiveStaleInputsAndPointPresenceFailClosed(t *testing.T) {
	a, b, _, _ := syncPair(t)
	left, right := t.TempDir(), t.TempDir()
	const name = "Articles"
	const file = "stories/draft.md"
	const baseline = "verified shared first draft"
	for _, d := range []string{left, right} {
		syncWrite(t, d, file, baseline)
	}
	p, e := a.addProfile(b.id.Local().ID, name, left)
	if e != nil {
		t.Fatal(e)
	}
	q, e := b.addProfile(a.id.Local().ID, name, right)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = a.previewSync(p.ID); e != nil {
		t.Fatal(e)
	}
	p, _ = a.getProfile(p.ID)
	q, _ = b.getProfile(q.ID)
	if e = os.Remove(filepath.Join(right, file)); e != nil {
		t.Fatal(e)
	}
	view := func() syncPreview {
		v, e := a.previewSync(p.ID)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	v := view()
	if _, e = a.archiveLocal(p.ID, v.ID, "unrelated", true); e == nil {
		t.Fatal("unreviewed path accepted")
	}
	v = view()
	syncWrite(t, right, file, "late remote rewrite")
	if _, e = a.archiveLocal(p.ID, v.ID, file, true); e == nil || syncRead(t, left, file) != baseline {
		t.Fatal("stale remote absence applied", e)
	}
	if e = os.Remove(filepath.Join(right, file)); e != nil {
		t.Fatal(e)
	}
	v = view()
	syncWrite(t, left, file, "surviving local edit")
	if _, e = a.archiveLocal(p.ID, v.ID, file, true); e == nil || syncRead(t, left, file) != "surviving local edit" {
		t.Fatal("stale local survivor removed", e)
	}
	v = view()
	if len(v.Actions) != 1 || v.Actions[0].Kind != syncplan.KindDeleteConflict {
		t.Fatal(v.Actions)
	}
	if _, e = a.archiveLocal(p.ID, v.ID, file, true); e == nil || syncRead(t, left, file) != "surviving local edit" {
		t.Fatal("auto-archive of delete/edit conflict", e)
	}
	syncWrite(t, left, file, baseline)
	v = view()
	// A peer can recreate the file after comparison while a large previous
	// version is being frozen. Use the same exact production presence RPC as
	// archiveLocal's before-capture fence and verify no local name is moved.
	_, e = syncplan.ArchiveBound(context.Background(), p.Root, p.RootIdentity, syncF(file, baseline), func() error {
		syncWrite(t, right, file, "restored while archive was preparing")
		return a.requireRemoteAbsent(context.Background(), p, file)
	})
	if e == nil || syncRead(t, left, file) != baseline || syncRead(t, right, file) != "restored while archive was preparing" {
		t.Fatal("late remote recreation was missed", e)
	}
	versions, e := a.listProfileVersions(context.Background(), p.ID, file)
	if e != nil || len(versions) != 0 {
		t.Fatal(versions, e)
	}
	// Paired TLS alone is insufficient: exact remote/source folder IDs are
	// required. Private receipt names are not part of this point API.
	a.mu.Lock()
	addr := a.disk.Addresses[p.PeerID]
	a.mu.Unlock()
	c := a.peerClient(p.PeerID)
	defer c.CloseIdleConnections()
	for _, in := range []presenceWire{
		{Name: name, GrantID: q.ID, SourceGrantID: randomID(), Path: file},
		{Name: name, GrantID: randomID(), SourceGrantID: p.ID, Path: file},
		{Name: name, GrantID: q.ID, SourceGrantID: p.ID, Path: ".offlinebridge-private"},
	} {
		var ans presenceAnswer
		if e = peerJSON(context.Background(), c, addr, "POST", "/v1/sync/presence", in, &ans); e == nil || ans.Present != nil {
			t.Fatal("unauthorized presence reply", ans, e)
		}
	}
	if e = b.removeProfile(q.ID); e != nil {
		t.Fatal(e)
	}
	if _, e = a.archiveLocal(p.ID, v.ID, file, true); e == nil || syncRead(t, left, file) != baseline {
		t.Fatal("remote removal granted deletion", e)
	}
}
