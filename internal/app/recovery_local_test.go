package app

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"offlinebridge/internal/syncplan"
)

func TestLocalRecoveryAfterRevocationDoesNotReauthorizePeer(t *testing.T) {
	a, b, aa, _ := syncPair(t)
	root := t.TempDir()
	syncWrite(t, root, " leading-history.txt", "prior version")
	p, e := a.addProfile(b.id.Local().ID, "Recovery test", root)
	if e != nil {
		t.Fatal(e)
	}
	previous := syncF(" leading-history.txt", "prior version")
	incoming := syncF(" leading-history.txt", "new current")
	r, e := syncplan.ApplyCopy(t.Context(), root, &previous, incoming, strings.NewReader("new current"))
	if e != nil {
		t.Fatal(e)
	}
	if e = a.removeProfile(p.ID); e != nil {
		t.Fatal(e)
	}
	if e = a.revoke(b.id.Local().ID); e != nil {
		t.Fatal(e)
	}
	var grant localRecoveryGrant
	aa.action(map[string]any{"action": "startLocalRecovery", "root": root}, &grant)
	if grant.ID == "" || grant.LinkedFolder || grant.AutoMayShare {
		t.Fatal(grant)
	}
	var page syncplan.HistoryPage
	aa.action(map[string]any{"action": "historyPaths", "recoveryId": grant.ID}, &page)
	if len(page.Paths) != 1 || page.Paths[0].Path != " leading-history.txt" {
		t.Fatal(page)
	}
	var versions []syncplan.Version
	aa.action(map[string]any{"action": "listVersions", "recoveryId": grant.ID, "path": " leading-history.txt"}, &versions)
	if len(versions) != 1 || versions[0].ID != r.VersionID {
		t.Fatal(versions)
	}
	aa.action(map[string]any{"action": "restoreVersion", "recoveryId": grant.ID, "path": " leading-history.txt", "versionId": r.VersionID, "targetPath": " recovered-leading.txt"}, nil)
	if syncRead(t, root, " leading-history.txt") != "new current" || syncRead(t, root, " recovered-leading.txt") != "prior version" {
		t.Fatal("exact prior bytes lost")
	}
	if _, e = a.restoreLocalVersion(t.Context(), grant.ID, " leading-history.txt", r.VersionID, " recovered-leading.txt", false); e == nil {
		t.Fatal("existing alternate overwritten")
	}
	if _, ok := a.id.Peer(b.id.Local().ID); ok {
		t.Fatal("local recovery reauthorized revoked peer")
	}
	a.closeLocalRecovery(grant.ID)
	if _, e = a.listLocalVersions(t.Context(), grant.ID, " leading-history.txt"); e == nil {
		t.Fatal("closed scope survived")
	}
}

func TestLocalRecoveryRechecksExactRootAndSafeOverlap(t *testing.T) {
	a, b, _, _ := syncPair(t)
	base := t.TempDir()
	root := filepath.Join(base, "scope ")
	ordinary := filepath.Join(base, "scope")
	// Win32 strips trailing spaces from conventional directory paths; it
	// cannot create these two literal names as distinct ordinary directories.
	// Still exercise the full recovery/overlap/replacement contract on Windows
	// with distinct valid paths. Unix retains the exact trailing-space test.
	if runtime.GOOS == "windows" {
		root = filepath.Join(base, "scope selected")
	}
	remote := t.TempDir()
	for _, p := range []string{root, ordinary} {
		if e := os.Mkdir(p, 0700); e != nil {
			t.Fatal(e)
		}
	}
	syncWrite(t, root, "doc.txt", "prior")
	syncWrite(t, ordinary, "doc.txt", "other folder")
	prev, incoming := syncF("doc.txt", "prior"), syncF("doc.txt", "newer")
	tx, e := syncplan.ApplyCopy(t.Context(), root, &prev, incoming, strings.NewReader("newer"))
	if e != nil {
		t.Fatal(e)
	}
	g, e := a.startLocalRecovery(root)
	if e != nil || g.Folder != root || g.AutoMayShare {
		t.Fatal(g, e)
	}
	p, e := a.addProfile(b.id.Local().ID, "Overlap", root)
	if e != nil {
		t.Fatal(e)
	}
	q, e := b.addProfile(a.id.Local().ID, "Overlap", remote)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = a.previewSync(p.ID); e != nil {
		t.Fatal(e)
	}
	if e = a.setAutoMode(p.ID, "safe", true); e != nil {
		t.Fatal(e)
	}
	// Peer remains Off; local grant becoming Safe still needs explicit consent.
	if _, e = a.restoreLocalVersion(t.Context(), g.ID, "doc.txt", tx.VersionID, "alternate.txt", false); e == nil || !strings.Contains(e.Error(), "Safe") {
		t.Fatal(e)
	}
	if _, e = a.restoreLocalVersion(t.Context(), g.ID, "doc.txt", tx.VersionID, "alternate.txt", true); e != nil {
		t.Fatal(e)
	}
	if syncRead(t, root, "alternate.txt") != "prior" || syncRead(t, ordinary, "doc.txt") != "other folder" {
		t.Fatal("literal root not preserved")
	}
	if _, e = os.Stat(filepath.Join(remote, "alternate.txt")); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("unapproved network copy", e)
	}
	if v, _ := b.getProfile(q.ID); modeOf(v) != "off" {
		t.Fatal(v)
	}
	if e = a.removeProfile(p.ID); e != nil {
		t.Fatal(e)
	}
	if e = os.Rename(root, root+"-moved"); e != nil {
		t.Fatal(e)
	}
	if e = os.Mkdir(root, 0700); e != nil {
		t.Fatal(e)
	}
	if _, e = a.listLocalVersions(t.Context(), g.ID, "doc.txt"); e == nil {
		t.Fatal("replaced root allowed")
	}
	a.mu.Lock()
	expired := a.localRecoveries[g.ID]
	expired.ExpiresAt = time.Now().Add(-time.Second)
	a.localRecoveries[g.ID] = expired
	a.mu.Unlock()
	if _, e = a.listLocalHistory(t.Context(), g.ID, "", "", 10); e == nil {
		t.Fatal("expired scope allowed")
	}
}
