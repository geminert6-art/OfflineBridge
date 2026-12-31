//go:build linux

package syncplan

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// Force the *actual* kernel no-replace move operation on this test volume. It
// consumes the stage name, just as the production FAT/Android fallback does;
// unlike a mock or an os.Rename simulation the OS itself guarantees no-clobber.
func testNoReplaceMove(stage *os.Root, from string, _ *os.File, parent *os.Root, to string) error {
	s, e := stage.Open(".")
	if e != nil {
		return e
	}
	defer s.Close()
	d, e := parent.Open(".")
	if e != nil {
		return e
	}
	defer d.Close()
	return unix.Renameat2(int(s.Fd()), from, int(d.Fd()), to, unix.RENAME_NOREPLACE)
}

func TestPinnedNoReplaceMoveIncludesDisposableProbeAndPreservesCollisions(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()
	a := file("project/readme", "old")
	b := file(a.Path, "new")
	var moves []string
	publish := func(s *os.Root, from string, fd *os.File, d *os.Root, to string) error {
		moves = append(moves, from+" -> "+to)
		return testNoReplaceMove(s, from, fd, d, to)
	}
	if _, e := applyCopyWithPublisher(ctx, root, "", nil, a, strings.NewReader("old"), nil, nil, publish); e != nil {
		t.Fatal(e)
	}
	if _, e := applyCopyWithPublisher(ctx, root, "", nil, b, strings.NewReader("new"), nil, nil, publish); !errors.Is(e, ErrPrecondition) || contents(t, root, a.Path) != "old" {
		t.Fatal(moves, e)
	}
	moves = nil
	result, e := applyCopyWithPublisher(ctx, root, "", &a, b, strings.NewReader("new"), nil, nil, publish)
	if e != nil || !result.Replaced || len(moves) != 2 || !strings.Contains(moves[0], ".offlinebridge-probe-from-") || !strings.Contains(moves[1], ".offlinebridge-new-") || contents(t, root, b.Path) != "new" {
		t.Fatal(result, moves, e)
	}
	if _, e = RestoreVersion(ctx, root, a.Path, result.VersionID, "restored", nil); e != nil || contents(t, root, "restored") != "old" {
		t.Fatal(e)
	}
	c := file(b.Path, "third")
	result, e = applyCopyWithPublisher(ctx, root, "", &b, c, strings.NewReader("third"), func(at string) {
		if at == "after-capture" {
			put(t, root, b.Path, "concurrent writer")
		}
	}, nil, publish)
	if !errors.Is(e, ErrPrecondition) || !errors.Is(e, ErrRecovery) || result.Replaced || contents(t, root, b.Path) != "concurrent writer" {
		t.Fatal(result, moves, e)
	}
	if _, e = RestoreVersion(ctx, root, b.Path, result.VersionID, "untouched-v2", nil); e != nil || contents(t, root, "untouched-v2") != "new" {
		t.Fatal(e)
	}
}

func TestConcurrentWriterPreservedWithConsumedCapture(t *testing.T) {
	// Exercise identical late-writer rollback with a real atomic rename in
	// CI even when Linux's default publisher retains a second hard-link name.
	testConcurrentWriterPreserved(t, testNoReplaceMove, true)
}

func TestConsumedCaptureRollbackAndRealKill(t *testing.T) {
	const env = "OFFLINEBRIDGE_TEST_RENAME_NOREPLACE_CRASH"
	if root := os.Getenv(env); root != "" {
		old := file("item", "before")
		_, e := applyCopyWithPublisher(context.Background(), root, "", &old, file("item", "after"), strings.NewReader("after"), func(at string) {
			if at == "after-publish" {
				os.Exit(47)
			}
		}, nil, testNoReplaceMove)
		t.Fatalf("death point not reached: %v", e)
	}
	root := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	orig := file("item", "before")
	put(t, root, orig.Path, "before")
	result, e := applyCopyWithPublisher(ctx, root, "", &orig, file(orig.Path, "after"), strings.NewReader("after"), func(at string) {
		if at == "after-capture" {
			cancel()
		}
	}, nil, testNoReplaceMove)
	if !errors.Is(e, context.Canceled) || result.VersionID == "" || contents(t, root, orig.Path) != "before" {
		t.Fatal(result, e)
	}
	if _, e = os.Lstat(filepath.Join(root, capturedName(result.VersionID))); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("expected move rather than hard link", e)
	}
	ctx = context.Background()
	if e = RecoverInterrupted(ctx, root, orig.Path, result.VersionID); e != nil {
		t.Fatal(e)
	}
	if e = ForgetVersion(ctx, root, orig.Path, result.VersionID); e != nil {
		t.Fatal(e)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestConsumedCaptureRollbackAndRealKill$")
	cmd.Env = append(os.Environ(), env+"="+root)
	b, e := cmd.CombinedOutput()
	var exited *exec.ExitError
	if !errors.As(e, &exited) || exited.ExitCode() != 47 {
		t.Fatalf("native process did not stop as arranged: %s %v", b, e)
	}
	vs, e := ListVersions(ctx, root, orig.Path)
	if e != nil || len(vs) != 1 || vs[0].Committed || !vs[0].Captured {
		t.Fatal(vs, e)
	}
	if contents(t, root, orig.Path) != "after" {
		t.Fatal("published file not durable over process exit")
	}
	if e = RecoverInterrupted(ctx, root, orig.Path, vs[0].ID); e != nil {
		t.Fatal(e)
	}
	vs, e = ListVersions(ctx, root, orig.Path)
	if e != nil || len(vs) != 1 || !vs[0].Committed {
		t.Fatal(vs, e)
	}
	if _, e = RestoreVersion(ctx, root, orig.Path, vs[0].ID, "recovered", nil); e != nil || contents(t, root, "recovered") != "before" {
		t.Fatal(e)
	}
}

func TestPinnedStageIdentityChangedIsNeverSelectedByPathAlone(t *testing.T) {
	root := t.TempDir()
	r, e := os.OpenRoot(root)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	f, e := createPinnedExclusive(r, "stage", func(f *os.File) error { _, e := f.WriteString("verified input"); return e })
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	if e = r.Rename("stage", "real-stage"); e != nil {
		t.Fatal(e)
	}
	put(t, root, "stage", "another local file")
	if e = publishPinned(r, "stage", "published", f, testNoReplaceMove); !errors.Is(e, ErrChanged) {
		t.Fatal(e)
	}
	if e = removeNamedObject(r, "stage", f); !errors.Is(e, ErrChanged) {
		t.Fatal(e)
	}
	if _, e = r.Stat("published"); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("unexpected publication", e)
	}
	if contents(t, root, "stage") != "another local file" || contents(t, root, "real-stage") != "verified input" {
		t.Fatal("wrong object consumed")
	}
}
