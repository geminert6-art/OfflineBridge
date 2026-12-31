package syncplan

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func put(t *testing.T, root, p, s string) string {
	t.Helper()
	dst := filepath.Join(root, filepath.FromSlash(p))
	if e := os.MkdirAll(filepath.Dir(dst), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(dst, []byte(s), 0600); e != nil {
		t.Fatal(e)
	}
	return dst
}
func TestScanRealTreeAndIncrementalPlan(t *testing.T) {
	local, remote := t.TempDir(), t.TempDir()
	for _, dir := range []string{local, remote} {
		put(t, dir, "nested/α.md", "same")
		put(t, dir, "empty.txt", "")
		put(t, dir, "improvement.txt", "1")
		put(t, dir, "desktop.ini", "orig")
		put(t, dir, ".offlinebridge-history/history.txt", "must not export")
	}
	a, e := Scan(local)
	if e != nil {
		t.Fatal(e)
	}
	b, e := Scan(remote)
	if e != nil {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(a, b) || len(a) != 4 || a["nested/α.md"] != file("nested/α.md", "same") {
		t.Fatal(a, b)
	}
	ancestor, e := Common(nil, a, b)
	if e != nil {
		t.Fatal(e)
	}
	put(t, local, "improvement.txt", "22")
	ts := time.Unix(3, 0)
	_ = os.Chtimes(filepath.Join(local, "improvement.txt"), ts, ts)
	put(t, remote, "projects/new.txt", "created on phone")
	a, e = Scan(local)
	if e != nil {
		t.Fatal(e)
	}
	b, e = Scan(remote)
	if e != nil {
		t.Fatal(e)
	}
	actions, e := Plan(ancestor, a, b)
	if e != nil {
		t.Fatal(e)
	}
	if len(actions) != 2 || actions[0].Kind != KindSend || actions[1].Kind != KindReceive {
		t.Fatal(actions)
	}
	if s := Summarize(actions); s.Sends != 1 || s.Receives != 1 || s.SendBytes != 2 || s.ReceiveBytes != 16 {
		t.Fatal(s)
	}
}
func TestScanFailClosedOnSymlink(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	put(t, outside, "private", "do not read")
	put(t, dir, "ok", "ok")
	if e := os.Symlink(outside, filepath.Join(dir, "linked")); e != nil {
		t.Skipf("symlink unavailable: %v", e)
	}
	if s, e := Scan(dir); !errors.Is(e, ErrSpecialFile) || s != nil {
		t.Fatal("must not return partial tree", s, e)
	}
	if s, e := Scan(filepath.Join(dir, "linked")); !errors.Is(e, ErrSpecialFile) || s != nil {
		t.Fatal("selected root link", s, e)
	}
	if _, e := OpenCurrent(dir, file("linked/private", "do not read")); e == nil {
		t.Fatal("opened data below a directory link")
	}
}
func TestScanSameDeviceLinkAlsoRefused(t *testing.T) {
	dir := t.TempDir()
	src := put(t, dir, "target", "ok")
	if e := os.Symlink(src, filepath.Join(dir, "alias")); e != nil {
		t.Skip(e)
	}
	if _, e := Scan(dir); !errors.Is(e, ErrSpecialFile) {
		t.Fatal(e)
	}
	if _, e := OpenCurrent(dir, file("alias", "ok")); e == nil {
		t.Fatal("leaf link")
	}
}
func TestScanCancellationAndChangedFileReturnNoManifest(t *testing.T) {
	dir := t.TempDir()
	p := put(t, dir, "a.txt", strings.Repeat("a", 5<<20))
	ctx, cancel := context.WithCancel(context.Background())
	s, e := ScanWithOptions(ctx, dir, ScanOptions{Progress: func(p Progress) {
		if p.Bytes >= 4<<20 {
			cancel()
		}
	}})
	if !errors.Is(e, context.Canceled) || s != nil {
		t.Fatal(s, e)
	}
	hit := false
	s, e = ScanWithOptions(context.Background(), dir, ScanOptions{Progress: func(pr Progress) {
		if !hit && pr.Path == "a.txt" {
			hit = true
			f, e := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
			if e != nil {
				t.Fatal(e)
			}
			_, e = f.WriteString("growing")
			if e != nil {
				t.Fatal(e)
			}
			if e = f.Close(); e != nil {
				t.Fatal(e)
			}
		}
	}})
	if !hit || !errors.Is(e, ErrChanged) || s != nil {
		t.Fatal("mutation should fail closed", s, e)
	}
}
func TestScanDetectsFileReplacementDuringHash(t *testing.T) {
	dir := t.TempDir()
	orig := put(t, dir, "q", "original")
	put(t, dir, ".offlinebridge-swap", "differnt") // same length
	moved := false
	s, e := ScanWithOptions(context.Background(), dir, ScanOptions{Progress: func(p Progress) {
		if !moved {
			moved = true
			if err := os.Rename(filepath.Join(dir, ".offlinebridge-swap"), orig); err != nil {
				t.Skipf("this filesystem locks open files: %v", err)
			}
		}
	}})
	if e == nil || s != nil {
		t.Fatal("stale renamed source accepted", s, e)
	}
}
func TestOpenCurrentReturnsVerifiedHandleAndSize(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "x/y/z", "sample")
	s, e := Scan(dir)
	if e != nil {
		t.Fatal(e)
	}
	f, e := OpenCurrent(dir, s["x/y/z"])
	if e != nil {
		t.Fatal(e)
	}
	got, _ := io.ReadAll(f)
	f.Close()
	if !bytes.Equal(got, []byte("sample")) {
		t.Fatal(string(got))
	}
	put(t, dir, "x/y/z", "different length")
	if f, e = OpenCurrent(dir, s["x/y/z"]); !errors.Is(e, ErrChanged) || f != nil {
		t.Fatal(f, e)
	}
}
func TestScanRejectsUnavailableRootAndCancelledInput(t *testing.T) {
	root := t.TempDir()
	p := put(t, root, "notdir", "x")
	if s, e := Scan(p); e == nil || s != nil {
		t.Fatal(s, e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if s, e := ScanContext(ctx, root); !errors.Is(e, context.Canceled) || s != nil {
		t.Fatal(s, e)
	}
}

func TestCurrentBoundRootUnavailableIsNotAbsentFile(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "share")
	if e := os.Mkdir(root, 0700); e != nil {
		t.Fatal(e)
	}
	id, e := DirectoryIdentity(root)
	if e != nil {
		t.Fatal(e)
	}
	if f, e := CurrentBound(context.Background(), root, id, "sub/new"); f != nil || e != nil {
		t.Fatal(f, e)
	}
	if e = os.Rename(root, filepath.Join(dir, "moved")); e != nil {
		t.Fatal(e)
	}
	if f, e := CurrentBound(context.Background(), root, id, "sub/new"); f != nil || !errors.Is(e, ErrGrantReplaced) {
		t.Fatalf("lost grant must not be a normal missing leaf: %#v %v", f, e)
	}
}

func TestGrantIdentityStableAcrossFolderContentsAndDiffersAfterReplacement(t *testing.T) {
	parent := t.TempDir()
	live := filepath.Join(parent, "selected")
	if e := os.Mkdir(live, 0700); e != nil {
		t.Fatal(e)
	}
	before, e := DirectoryIdentity(live)
	if e != nil {
		t.Fatal(e)
	}
	p := put(t, live, "changed", "document")
	if e = os.Remove(p); e != nil {
		t.Fatal(e)
	}
	same, e := DirectoryIdentity(live)
	if e != nil || same != before {
		t.Fatal("grant identity changed after ordinary edit", before, same, e)
	}
	// Keep the old directory alive while testing deterministic replacement.
	if e = os.Rename(live, filepath.Join(parent, "previous")); e != nil {
		t.Fatal(e)
	}
	if e = os.Mkdir(live, 0700); e != nil {
		t.Fatal(e)
	}
	replacement, e := DirectoryIdentity(live)
	if e != nil || replacement == before {
		t.Fatal(before, replacement, e)
	}
}

// The native identity helper binds both selected directories and retained
// regular files. Archive/replacement writes a recovery journal only after
// establishing the identities of the captured original and verified copy.
func TestObjectIdentitySupportsRegularVersionFilesAndDetectsReplacement(t *testing.T) {
	root := t.TempDir()
	// DirectoryIdentity must not acquire a folder grant on an ordinary file.
	live := put(t, root, "live.txt", "same bytes")
	regularID := func(path string) string {
		t.Helper()
		f, e := os.Open(path)
		if e != nil {
			t.Fatal(e)
		}
		defer f.Close()
		id, e := directoryID(f)
		if e != nil || id == "" {
			t.Fatalf("cannot establish regular-file recovery identity: %v", e)
		}
		return id
	}
	before := regularID(live)
	if _, e := DirectoryIdentity(live); e == nil {
		t.Fatal("file ID accidentally authorized a folder")
	}
	old := filepath.Join(root, "retained.txt")
	if e := os.Rename(live, old); e != nil {
		t.Fatal(e)
	}
	if after := regularID(old); after != before {
		t.Fatal("object identity changed on rename")
	}
	put(t, root, "live.txt", "same bytes")
	if regularID(live) == before {
		t.Fatal("a substitute with identical bytes acquired the original object identity")
	}
	r, e := os.OpenRoot(root)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	if e = requireRecordObject(r, "retained.txt", before); e != nil {
		t.Fatal("retained object was not recognized", e)
	}
	if e = requireRecordObject(r, "live.txt", before); !errors.Is(e, ErrPrecondition) {
		t.Fatalf("substituted recovery object not refused: %v", e)
	}
}
