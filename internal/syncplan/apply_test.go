package syncplan

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func contents(t *testing.T, root, p string) string {
	t.Helper()
	b, e := os.ReadFile(filepath.Join(root, filepath.FromSlash(p)))
	if e != nil {
		t.Fatal(e)
	}
	return string(b)
}
func TestApplyCreateUpdateAndRestore(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()
	a := file("music/layers.txt", "first draft")
	b := file(a.Path, "an improved composition")
	result, e := ApplyCopy(ctx, root, nil, a, strings.NewReader("first draft"))
	if e != nil || result.Replaced || result.VersionID != "" {
		t.Fatal(result, e)
	}
	if s := contents(t, root, a.Path); s != "first draft" {
		t.Fatal(s)
	}
	if _, e = ApplyCopy(ctx, root, nil, b, strings.NewReader("an improved composition")); !errors.Is(e, ErrPrecondition) {
		t.Fatal("no-clobber failed", e)
	}
	res, e := ApplyCopy(ctx, root, &a, b, strings.NewReader("an improved composition"))
	if e != nil || !res.Replaced || !validID(res.VersionID) {
		t.Fatal(res, e)
	}
	if s := contents(t, root, b.Path); s != "an improved composition" {
		t.Fatal(s)
	}
	vs, e := ListVersions(ctx, root, a.Path)
	if e != nil || len(vs) != 1 || !vs[0].Captured || !vs[0].Committed || vs[0].Previous != a || vs[0].Incoming != b {
		t.Fatal(vs, e)
	}
	s, e := Scan(root)
	if e != nil || !reflect.DeepEqual(s, snap(b)) {
		t.Fatal("private receipts leaked", s, e)
	}
	_, e = RestoreVersion(ctx, root, a.Path, res.VersionID, "restored/layers.txt", nil)
	if e != nil || contents(t, root, "restored/layers.txt") != "first draft" {
		t.Fatal(e)
	}
	if _, e = RestoreVersion(ctx, root, a.Path, res.VersionID, a.Path, nil); !errors.Is(e, ErrPrecondition) {
		t.Fatal("restore overwrote existing", e)
	}
	again, e := RestoreVersion(ctx, root, a.Path, res.VersionID, a.Path, &b)
	if e != nil || !again.Replaced || again.VersionID == res.VersionID || contents(t, root, a.Path) != "first draft" {
		t.Fatal(again, e)
	}
	if vs, e = ListVersions(ctx, root, a.Path); e != nil || len(vs) != 2 {
		t.Fatal(vs, e)
	}
	if _, e = RestoreVersion(ctx, root, a.Path, "../../other", "foo", nil); e == nil {
		t.Fatal("accepted invalid ID")
	}
	if _, e = RestoreVersion(ctx, root, "other", res.VersionID, "foo", nil); e == nil {
		t.Fatal("wrong file restore")
	}
}
func TestApplyFrozenOldSurvivesHardlinkEdit(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()
	p := put(t, root, "working.txt", "old")
	hard := filepath.Join(root, "second-link.txt")
	if e := os.Link(p, hard); e != nil {
		t.Skipf("FS has no hardlinks: %v", e)
	}
	old := file("working.txt", "old")
	v, e := ApplyCopy(ctx, root, &old, file(old.Path, "new"), strings.NewReader("new"))
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(hard, []byte("another program edited through the original inode"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = RestoreVersion(ctx, root, old.Path, v.VersionID, "snapshot.txt", nil); e != nil {
		t.Fatal(e)
	}
	if val := contents(t, root, "snapshot.txt"); val != "old" {
		t.Fatalf("history mutated through hardlink: %q", val)
	}
}
func TestApplyRefusesCorruptInputWrongExpectedAndUnsafePath(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()
	orig := file("notes", "keep")
	put(t, root, orig.Path, "keep")
	next := file(orig.Path, "new")
	for _, payload := range []string{"x", "bad", "new extra bytes"} {
		r, e := ApplyCopy(ctx, root, &orig, next, strings.NewReader(payload))
		if !errors.Is(e, ErrIntegrity) || r.VersionID != "" || contents(t, root, "notes") != "keep" {
			t.Fatal(r, e)
		}
	}
	bad := file(orig.Path, "wrong")
	if _, e := ApplyCopy(ctx, root, &bad, next, strings.NewReader("new")); !errors.Is(e, ErrPrecondition) {
		t.Fatal(e)
	}
	if _, e := ApplyCopy(ctx, root, &orig, file("another", "new"), strings.NewReader("new")); !errors.Is(e, ErrPrecondition) {
		t.Fatal(e)
	}
	if _, e := ApplyCopy(ctx, root, nil, file("../outside", "x"), strings.NewReader("x")); !errors.Is(e, ErrUnsafePath) {
		t.Fatal(e)
	}
	out := t.TempDir()
	put(t, out, "x", "private")
	if e := os.Symlink(out, filepath.Join(root, "dir")); e != nil {
		t.Skipf("symlinks unavailable: %v", e)
	}
	if _, e := ApplyCopy(ctx, root, nil, file("dir/x", "new"), strings.NewReader("new")); e == nil {
		t.Fatal("wrote through symlink")
	}
	if contents(t, out, "x") != "private" {
		t.Fatal("changed out-of-root file")
	}
	if versions, e := ListVersions(ctx, root, "notes"); e != nil || len(versions) != 0 {
		t.Fatal(versions, e)
	}
}
func TestApplyConcurrentWriterCapturedAndPreserved(t *testing.T) {
	// Darwin's exclusive rename consumes the private capture on successful
	// rollback. Other native publishers may retain a second hard-link name.
	testConcurrentWriterPreserved(t, nativePublish, runtime.GOOS == "darwin" || runtime.GOOS == "ios")
}
func testConcurrentWriterPreserved(t *testing.T, pub publishObject, expectConsumed bool) {
	t.Helper()
	const late = "urgent new local edit"
	root := t.TempDir()
	ctx := context.Background()
	p := put(t, root, "report", "baseline")
	original, e := os.Lstat(p)
	if e != nil {
		t.Fatal(e)
	}
	prev := file("report", "baseline")
	r, e := applyCopyWithPublisher(ctx, root, "", &prev, file("report", "incoming"), strings.NewReader("incoming"), func(phase string) {
		if phase == "before-capture" {
			if err := os.WriteFile(p, []byte(late), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}, nil, pub)
	if !errors.Is(e, ErrRecovery) || !errors.Is(e, ErrPrecondition) || r.Replaced || !validID(r.VersionID) {
		t.Fatal(r, e)
	}
	live, e := os.Lstat(p)
	if e != nil || !live.Mode().IsRegular() || !os.SameFile(original, live) {
		t.Fatal("rollback did not return the actual edited local inode", e)
	}
	if s := contents(t, root, "report"); s != late {
		t.Fatal("concurrent data lost", s)
	}
	// A no-replace move returns the exact captured object to its original
	// name (no redundant private name is required). If a hard-link
	// publisher retains that private alias, it must be the SAME inode as
	// the restored live edit, not replacement bytes or an unrelated file.
	raw := capturedName(r.VersionID)
	if kept, e := os.Lstat(filepath.Join(root, raw)); e == nil {
		if expectConsumed || !kept.Mode().IsRegular() || !os.SameFile(original, kept) || contents(t, root, raw) != late {
			t.Fatal("unexpected or substituted capture alias")
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		t.Fatal("could not inspect private capture name", e)
	}
	durable, e := os.OpenRoot(root)
	if e != nil {
		t.Fatal(e)
	}
	defer durable.Close()
	receipt, e := ownRecord(durable, "report", r.VersionID)
	if e != nil || receipt.Format != 2 || receipt.SourceIdentity == "" || receipt.FrozenIdentity == "" || receipt.Previous != prev {
		t.Fatal("approved baseline or version-2 object identity journal lost", e)
	}
	if e = requireRecordObject(durable, "report", receipt.SourceIdentity); e != nil {
		t.Fatal("live edit no longer matches captured source identity", e)
	}
	if e = requireRecordObject(durable, oldName(r.VersionID), receipt.FrozenIdentity); e != nil {
		t.Fatal("independent baseline no longer matches durable journal", e)
	}
	frozen, e := durable.Lstat(oldName(r.VersionID))
	if e != nil || !frozen.Mode().IsRegular() || os.SameFile(original, frozen) || contents(t, root, oldName(r.VersionID)) != "baseline" {
		t.Fatal("independent previous version lost", e)
	}
	if e = RecoverInterrupted(ctx, root, "report", r.VersionID); !errors.Is(e, ErrPrecondition) || contents(t, root, "report") != late {
		t.Fatal("manual recovery attempted to replace the newer live edit", e)
	}
	if _, e = RestoreVersion(ctx, root, "report", r.VersionID, "baseline-copy", nil); e != nil || contents(t, root, "baseline-copy") != "baseline" || contents(t, root, "report") != late {
		t.Fatal("baseline recovery changed the late local edit", e)
	}
}
func TestApplyDoesNotClobberRecreatedName(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()
	p := put(t, root, "job", "before")
	prev := file("job", "before")
	r, e := applyCopy(ctx, root, &prev, file("job", "incoming"), strings.NewReader("incoming"), func(phase string) {
		if phase == "after-capture" {
			if err := os.WriteFile(p, []byte("user recreated path"), 0600); err != nil {
				t.Fatal(err)
			}
		}
	})
	if !errors.Is(e, ErrPrecondition) || !validID(r.VersionID) || r.Replaced || contents(t, root, "job") != "user recreated path" {
		t.Fatal(r, e)
	}
	if e = RecoverInterrupted(ctx, root, "job", r.VersionID); !errors.Is(e, ErrPrecondition) || contents(t, root, "job") != "user recreated path" {
		t.Fatal(e)
	}
	if _, e = RestoreVersion(ctx, root, "job", r.VersionID, "saved", nil); e != nil || contents(t, root, "saved") != "before" {
		t.Fatal(e)
	}
}
func TestCommittedReceiptNeverResurrectsLaterDeletion(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()
	p := put(t, root, "a", "v1")
	old := file("a", "v1")
	r, e := ApplyCopy(ctx, root, &old, file("a", "v2"), strings.NewReader("v2"))
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Remove(p); e != nil {
		t.Fatal(e)
	}
	if e = RecoverInterrupted(ctx, root, "a", r.VersionID); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Lstat(p); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("resurrected a deliberate later deletion", e)
	}
	if _, e = RestoreVersion(ctx, root, "a", r.VersionID, "a", nil); e != nil || contents(t, root, "a") != "v1" {
		t.Fatal(e)
	}
}
func TestApplyCancelledInputPreservesOriginal(t *testing.T) {
	root := t.TempDir()
	put(t, root, "file", "keep")
	orig := file("file", "keep")
	ctx, cancel := context.WithCancel(context.Background())
	r, e := applyCopy(ctx, root, &orig, file("file", "new"), strings.NewReader("new"), func(p string) {
		if p == "after-capture" {
			cancel()
		}
	})
	if !errors.Is(e, context.Canceled) || !validID(r.VersionID) || contents(t, root, "file") != "keep" {
		t.Fatal(r, e)
	}
}
func TestTwoReviewedUpdatesCannotClobberEachOther(t *testing.T) {
	root := t.TempDir()
	put(t, root, "x", "zero")
	base := file("x", "zero")
	ctx := context.Background()
	start := make(chan struct{})
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for _, v := range []string{"one", "two"} {
		wg.Add(1)
		go func(v string) {
			defer wg.Done()
			<-start
			_, e := ApplyCopy(ctx, root, &base, file("x", v), strings.NewReader(v))
			errs <- e
		}(v)
	}
	close(start)
	wg.Wait()
	close(errs)
	success, stale := 0, 0
	for e := range errs {
		if e == nil {
			success++
		} else if errors.Is(e, ErrPrecondition) {
			stale++
		} else {
			t.Fatal(e)
		}
	}
	if success != 1 || stale != 1 {
		t.Fatal(success, stale)
	}
}
func TestProcessDeathDuringReplace(t *testing.T) {
	const rootEnv = "OFFLINEBRIDGE_TEST_CRASH_FOLDER"
	const phaseEnv = "OFFLINEBRIDGE_TEST_CRASH_PHASE"
	if dir := os.Getenv(rootEnv); dir != "" {
		orig := file("note", "old")
		_, e := applyCopy(context.Background(), dir, &orig, file("note", "new"), strings.NewReader("new"), func(phase string) {
			if phase == os.Getenv(phaseEnv) {
				os.Exit(37)
			}
		})
		t.Fatalf("crash point not reached: %v", e)
		return
	}
	for _, phase := range []string{"before-capture", "after-capture", "after-publish"} {
		t.Run(phase, func(t *testing.T) {
			root := t.TempDir()
			put(t, root, "note", "old")
			cmd := exec.Command(os.Args[0], "-test.run=^TestProcessDeathDuringReplace$")
			cmd.Env = append(os.Environ(), rootEnv+"="+root, phaseEnv+"="+phase)
			out, e := cmd.CombinedOutput()
			if x, ok := e.(*exec.ExitError); !ok || x.ExitCode() != 37 {
				t.Fatalf("interruption did not occur: %s %v", out, e)
			}
			ctx := context.Background()
			vs, e := ListVersions(ctx, root, "note")
			if e != nil || len(vs) != 1 || !vs[0].Captured {
				t.Fatal(vs, e)
			}
			if e = RecoverInterrupted(ctx, root, "note", vs[0].ID); e != nil {
				t.Fatal(e)
			}
			want := "old"
			if phase == "after-publish" {
				want = "new"
			}
			if d := contents(t, root, "note"); d != want {
				t.Fatal("wrong recovered value", phase, d)
			}
			if _, e = RestoreVersion(ctx, root, "note", vs[0].ID, "saved-note", nil); e != nil || contents(t, root, "saved-note") != "old" {
				t.Fatal(e)
			}
			s, e := Scan(root)
			if e != nil || len(s) != 2 {
				t.Fatal("internal state escaped:", s, e)
			}
		})
	}
}
func TestTamperedVersionNeverRestored(t *testing.T) {
	root := t.TempDir()
	put(t, root, "old", "initial")
	ctx := context.Background()
	old := file("old", "initial")
	r, e := ApplyCopy(ctx, root, &old, file("old", "updated"), strings.NewReader("updated"))
	if e != nil {
		t.Fatal(e)
	}
	p := filepath.Join(root, oldName(r.VersionID))
	if e = os.WriteFile(p, []byte("damaged"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = RestoreVersion(ctx, root, "old", r.VersionID, "restored", nil); !errors.Is(e, ErrIntegrity) {
		t.Fatal(e)
	}
	if _, e = os.Lstat(filepath.Join(root, "restored")); !errors.Is(e, os.ErrNotExist) {
		t.Fatal(e)
	}
	if contents(t, root, "old") != "updated" {
		t.Fatal("tampered restore touched live file")
	}
}
func ExamplePlan() {
	b := snap(file("outline.md", "draft"))
	l := snap(file("outline.md", "finished"))
	r := snap(file("outline.md", "draft"))
	actions, _ := Plan(b, l, r)
	fmt.Println(actions[0].Kind, actions[0].Path, actions[0].Bytes)
	// Output: send outline.md 8
}

func TestExplicitPruneLeavesLiveUntouched(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()
	put(t, root, "save", "v1")
	old := file("save", "v1")
	r, e := ApplyCopy(ctx, root, &old, file("save", "v2"), strings.NewReader("v2"))
	if e != nil {
		t.Fatal(e)
	}
	if e = ForgetVersion(ctx, root, "save", r.VersionID); e != nil {
		t.Fatal(e)
	}
	if got := contents(t, root, "save"); got != "v2" {
		t.Fatal(got)
	}
	vs, e := ListVersions(ctx, root, "save")
	if e != nil || len(vs) != 0 {
		t.Fatal(vs, e)
	}
}

func TestLivePermissionCanExpireAtPublication(t *testing.T) {
	denied := errors.New("test: permission expired")
	for _, tc := range []struct {
		name     string
		existing bool
		deny     int
	}{{"new-after-stage", false, 2}, {"before-capture", true, 2}, {"after-capture", true, 3}} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			id, e := DirectoryIdentity(dir)
			if e != nil {
				t.Fatal(e)
			}
			var prior *File
			if tc.existing {
				put(t, dir, "record", "unchanged")
				f := file("record", "unchanged")
				prior = &f
			}
			count := 0
			result, e := ApplyCopyGuarded(context.Background(), dir, id, prior, file("record", "changed"), strings.NewReader("changed"), func() error {
				count++
				if count >= tc.deny {
					return denied
				}
				return nil
			})
			if !errors.Is(e, denied) || result.Replaced {
				t.Fatal(result, e, count)
			}
			if tc.existing {
				if contents(t, dir, "record") != "unchanged" {
					t.Fatal("original lost")
				}
			} else if _, e := os.Lstat(filepath.Join(dir, "record")); !errors.Is(e, os.ErrNotExist) {
				t.Fatal("new file published after expiry", e)
			}
		})
	}
}

func TestNativeFileMutationFenceCoversSyscallNotLongContentChecks(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	base := file("note", "before")
	incoming := file("note", "after")
	put(t, root, "note", "before")
	held := false
	acquired, released := 0, 0
	acquire := func() (func(), error) {
		if held {
			t.Fatal("nested native effect fence")
		}
		held = true
		acquired++
		return func() {
			if !held {
				t.Fatal("double release")
			}
			held = false
			released++
		}, nil
	}
	check := func() error {
		if held {
			t.Fatal("ordinary slow preflight/hash guard retained native fence")
		}
		return nil
	}
	phase := func(at string) {
		switch at {
		case "fenced-capture", "fenced-publish":
			if !held {
				t.Fatalf("%s outside fence", at)
			}
		case "before-capture", "after-capture", "after-publish", "after-commit":
			if held {
				t.Fatalf("fence retained through long hash or receipt at %s", at)
			}
		}
	}
	publish := func(stage *os.Root, from string, source *os.File, parent *os.Root, to string) error {
		if to == "note" && !held {
			t.Fatal("native publication was not protected")
		}
		return nativePublish(stage, from, source, parent, to)
	}
	result, e := applyCopyWithPublisher(ctx, root, "", &base, incoming, strings.NewReader("after"), phase, check, publish, acquire)
	if e != nil || !result.Replaced || held || acquired != 2 || released != 2 {
		t.Fatal(result, e, held, acquired, released)
	}
	archive, e := archiveBound(ctx, root, "", incoming, func() error {
		if held {
			t.Fatal("network presence requested while holding checkpoint lock")
		}
		return nil
	}, phase, acquire)
	if e != nil || !archive.Archived || held || acquired != 3 || released != 3 {
		t.Fatal(archive, e, held, acquired, released)
	}
}
