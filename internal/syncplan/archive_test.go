package syncplan

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestArchiveExactSurvivorKeepsRecoverableHistory(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	orig := file("pages/memo.txt", "draft saved before peer removed it")
	put(t, root, orig.Path, "draft saved before peer removed it")
	grant, e := DirectoryIdentity(root)
	if e != nil {
		t.Fatal(e)
	}
	approved := 0
	a, e := ArchiveBound(ctx, root, grant, orig, func() error { approved++; return nil })
	if e != nil || approved != 1 || !a.Archived || a.NewLocalFile || !validID(a.VersionID) {
		t.Fatal(a, e, approved)
	}
	if _, se := os.Lstat(filepath.Join(root, filepath.FromSlash(orig.Path))); !errors.Is(se, os.ErrNotExist) {
		t.Fatal(se)
	}
	scan, e := Scan(root)
	if e != nil || len(scan) != 0 {
		t.Fatal("internal history exposed", scan, e)
	}
	versions, e := ListVersionsBound(ctx, root, grant, orig.Path)
	if e != nil || len(versions) != 1 || versions[0].Operation != "archive" || !versions[0].Committed || versions[0].Recovered || !versions[0].Captured || versions[0].Incoming != (File{}) || versions[0].Previous != orig {
		t.Fatal(versions, e)
	}
	inv, e := HistoryPathsBound(ctx, root, grant, "", "", 0)
	if e != nil || inv.Total != 1 || len(inv.Paths) != 1 || inv.Paths[0].Unsettled != 0 {
		t.Fatal(inv, e)
	}
	if e = RecoverInterruptedBound(ctx, root, grant, orig.Path, a.VersionID); e != nil {
		t.Fatal(e)
	}
	if _, se := os.Stat(filepath.Join(root, orig.Path)); !errors.Is(se, os.ErrNotExist) {
		t.Fatal("committed archive resurrected file", se)
	}
	if _, e = RestoreVersionBound(ctx, root, grant, orig.Path, a.VersionID, "recovered/memo.txt", nil); e != nil || contents(t, root, "recovered/memo.txt") != "draft saved before peer removed it" {
		t.Fatal(e)
	}
	if _, e = RestoreVersionBound(ctx, root, grant, orig.Path, a.VersionID, "recovered/memo.txt", nil); !errors.Is(e, ErrPrecondition) {
		t.Fatal("clobbered later file", e)
	}
	if e = ForgetVersionBound(ctx, root, grant, orig.Path, a.VersionID); e != nil {
		t.Fatal(e)
	}
	if contents(t, root, "recovered/memo.txt") != "draft saved before peer removed it" {
		t.Fatal("forget modified independently restored file")
	}
}

func TestArchiveRefusesStaleInputOrWithdrawnConfirmation(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	base := file("memo", "agreed")
	put(t, root, "memo", "independent new edit")
	if _, e := ArchiveBound(ctx, root, "", base, func() error { return nil }); !errors.Is(e, ErrPrecondition) {
		t.Fatal(e)
	}
	if got := contents(t, root, base.Path); got != "independent new edit" {
		t.Fatal(got)
	}
	cur := file("memo", "independent new edit")
	errPeer := errors.New("remote file reappeared")
	if _, e := ArchiveBound(ctx, root, "", cur, func() error { return errPeer }); !errors.Is(e, errPeer) {
		t.Fatal(e)
	}
	if _, e := ArchiveBound(ctx, root, "", cur, nil); e == nil {
		t.Fatal("missing last-moment peer presence check")
	}
	vs, e := ListVersions(ctx, root, "memo")
	if e != nil || len(vs) != 0 {
		t.Fatal("abandoned unsaved records", vs, e)
	}
	if got := contents(t, root, base.Path); got != "independent new edit" {
		t.Fatal(got)
	}
}

func TestArchiveConcurrentEditOrRecreatedNameNeverLost(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	base := file("d/x", "before")
	p := put(t, root, base.Path, "before")
	r, e := archiveBound(ctx, root, "", base, func() error { return nil }, func(at string) {
		if at == "before-capture" {
			if x := os.WriteFile(p, []byte("written by another app"), 0600); x != nil {
				t.Fatal(x)
			}
		}
	})
	if !errors.Is(e, ErrPrecondition) || !errors.Is(e, ErrRecovery) || r.Archived || contents(t, root, base.Path) != "written by another app" {
		t.Fatal(r, e)
	}
	if _, e = RestoreVersion(ctx, root, base.Path, r.VersionID, "frozen", nil); e != nil || contents(t, root, "frozen") != "before" {
		t.Fatal(e)
	}
	now := file(base.Path, "written by another app")
	r, e = archiveBound(ctx, root, "", now, func() error { return nil }, func(at string) {
		if at == "after-capture" {
			if x := os.WriteFile(p, []byte("new ordinary file"), 0600); x != nil {
				t.Fatal(x)
			}
		}
	})
	if e != nil || !r.Archived || !r.NewLocalFile || contents(t, root, now.Path) != "new ordinary file" {
		t.Fatal(r, e)
	}
	if _, e = RestoreVersion(ctx, root, now.Path, r.VersionID, "archived", nil); e != nil || contents(t, root, "archived") != "written by another app" {
		t.Fatal(e)
	}
}

func TestArchiveInterruptedAtActualProcessDeath(t *testing.T) {
	const envRoot = "OFFLINEBRIDGE_ARCHIVE_TEST_ROOT"
	const envPhase = "OFFLINEBRIDGE_ARCHIVE_TEST_PHASE"
	if root := os.Getenv(envRoot); root != "" {
		_, e := archiveBound(context.Background(), root, "", file("records/agreed", "cached original"), func() error { return nil }, func(stage string) {
			if stage == os.Getenv(envPhase) {
				os.Exit(41)
			}
		})
		t.Fatalf("archive did not reach requested death point: %v", e)
	}
	for _, stage := range []string{"before-capture", "after-capture", "after-commit"} {
		t.Run(stage, func(t *testing.T) {
			ctx := context.Background()
			root := t.TempDir()
			p := put(t, root, "records/agreed", "cached original")
			cmd := exec.Command(os.Args[0], "-test.run=^TestArchiveInterruptedAtActualProcessDeath$")
			cmd.Env = append(os.Environ(), envRoot+"="+root, envPhase+"="+stage)
			b, e := cmd.CombinedOutput()
			var exited *exec.ExitError
			if !errors.As(e, &exited) || exited.ExitCode() != 41 {
				t.Fatalf("child did not die at %s: %q %v", stage, b, e)
			}
			vs, e := ListVersions(ctx, root, "records/agreed")
			if e != nil || len(vs) != 1 || vs[0].Operation != "archive" || !vs[0].Captured {
				t.Fatal(vs, e)
			}
			if stage != "after-commit" && vs[0].Committed {
				t.Fatal(vs)
			}
			if e = RecoverInterrupted(ctx, root, vs[0].Path, vs[0].ID); e != nil {
				t.Fatal(e)
			}
			again, e := ListVersions(ctx, root, vs[0].Path)
			if e != nil || len(again) != 1 {
				t.Fatal(again, e)
			}
			if stage == "after-commit" {
				if !again[0].Committed || again[0].Recovered {
					t.Fatal(again)
				}
				if _, se := os.Stat(p); !errors.Is(se, os.ErrNotExist) {
					t.Fatal("committed archive rolled back", se)
				}
			} else if !again[0].Recovered || again[0].Committed || contents(t, root, vs[0].Path) != "cached original" {
				t.Fatal("interrupted archive did not recover prior content", again)
			}
			if _, e = RestoreVersion(ctx, root, vs[0].Path, vs[0].ID, "other", nil); e != nil || contents(t, root, "other") != "cached original" {
				t.Fatal(e)
			}
		})
	}
}

func TestExistenceCheckNeverConvertsAmbiguousPathToMissing(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	grant, e := DirectoryIdentity(root)
	if e != nil {
		t.Fatal(e)
	}
	put(t, root, "deep/title.txt", "don't read my contents")
	for _, tc := range []struct {
		p   string
		yes bool
	}{{"deep/title.txt", true}, {"deep/absent", false}, {"missing/also-missing", false}} {
		got, e := ExistsBound(ctx, root, grant, tc.p)
		if e != nil || got != tc.yes {
			t.Fatal(tc, got, e)
		}
	}
	for _, p := range []string{"deep", "DEEP/title.txt", "deep/TITLE.txt", "deep/title.txt/child", "../x", ".offlinebridge-old-" + strings.Repeat("a", 32)} {
		if _, e = ExistsBound(ctx, root, grant, p); e == nil {
			t.Fatalf("%q ambiguity or private name reported absent", p)
		}
	}
	if e = os.Symlink(t.TempDir(), filepath.Join(root, "link")); e == nil {
		if _, e = ExistsBound(ctx, root, grant, "link/missing"); e == nil {
			t.Fatal("link reported missing")
		}
	}
	if e = os.Rename(root, root+"-old"); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root + "-old") })
	if e = os.Mkdir(root, 0700); e != nil {
		t.Fatal(e)
	}
	if _, e = ExistsBound(ctx, root, grant, "missing"); !errors.Is(e, ErrGrantReplaced) {
		t.Fatal("replaced root reported missing", e)
	}
}
