//go:build darwin || (linux && !android)

package mobile

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"offlinebridge/internal/syncplan"
)

const sampleStage = ".offlinebridge-import-1f23456789abcdef0123456789abcdef.part"

func appleDirs(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "state")
	cfg, e := mobileConfig("ios", dir, "test", true)
	if e != nil {
		t.Fatal(e)
	}
	if e = preparePrivateDirs(cfg); e != nil {
		t.Fatal(e)
	}
	return dir
}
func put(t *testing.T, path, body string) {
	t.Helper()
	if e := os.WriteFile(path, []byte(body), 0600); e != nil {
		t.Fatal(e)
	}
}
func expectBytes(t *testing.T, path, body string) {
	t.Helper()
	data, e := os.ReadFile(path)
	if e != nil || string(data) != body {
		t.Fatalf("%s: got %q %v", path, data, e)
	}
}

func TestAppleImportExclusivePublication(t *testing.T) {
	dir := appleDirs(t)
	stage := filepath.Join(dir, appleStaging, sampleStage)
	dst := filepath.Join(dir, appleMirror, "café.txt")
	put(t, stage, "first")
	if e := publishApplePrivate(dir, sampleStage, "mirror", "café.txt"); e != nil {
		t.Fatal(e)
	}
	expectBytes(t, dst, "first")
	if _, e := os.Lstat(stage); !os.IsNotExist(e) {
		t.Fatal("staging was not atomically consumed")
	}
	put(t, stage, "second")
	if e := publishApplePrivate(dir, sampleStage, "mirror", "café.txt"); !errors.Is(e, errAppleCollision) {
		t.Fatal("expected no-replace", e)
	}
	expectBytes(t, dst, "first")
	expectBytes(t, stage, "second")
	for _, tc := range []struct{ stage, kind, relative string }{{sampleStage, "inbox", "new.txt"}, {"arbitrary", "mirror", "new.txt"}, {sampleStage, "mirror", "../new"}, {sampleStage, "mirror", ".offlinebridge-history"}, {sampleStage, "mirror", "abc/../../new"}} {
		if e := publishApplePrivate(dir, tc.stage, tc.kind, tc.relative); e == nil {
			t.Errorf("unsafe publication %#v", tc)
		}
	}
	pr := filepath.Join(dir, appleMirror, "folder")
	if e := os.Mkdir(pr, 0700); e != nil {
		t.Fatal(e)
	}
	if e := publishApplePrivate(dir, sampleStage, "mirror", "folder/s"); e != nil {
		t.Fatal(e)
	}
	expectBytes(t, filepath.Join(pr, "s"), "second")
}

func TestAppleImportRejectsLinkedStageAndLinkedParent(t *testing.T) {
	dir := appleDirs(t)
	outside := t.TempDir()
	src := filepath.Join(outside, "external")
	put(t, src, "user")
	stage := filepath.Join(dir, appleStaging, sampleStage)
	if e := os.Symlink(src, stage); e != nil {
		t.Fatal(e)
	}
	if e := publishApplePrivate(dir, sampleStage, "mirror", "copy"); e == nil {
		t.Fatal("linked staging accepted")
	}
	if e := os.Remove(stage); e != nil {
		t.Fatal(e)
	}
	if e := os.Link(src, stage); e != nil {
		t.Fatal(e)
	}
	if e := publishApplePrivate(dir, sampleStage, "mirror", "copy"); e == nil {
		t.Fatal("hardlinked staging accepted")
	}
	if e := os.Remove(stage); e != nil {
		t.Fatal(e)
	}
	put(t, stage, "private")
	if e := os.Symlink(outside, filepath.Join(dir, appleMirror, "outside")); e != nil {
		t.Fatal(e)
	}
	if e := publishApplePrivate(dir, sampleStage, "mirror", "outside/copy"); e == nil {
		t.Fatal("followed linked parent")
	}
	if _, e := os.Lstat(filepath.Join(outside, "copy")); !os.IsNotExist(e) {
		t.Fatal("external file was created")
	}
	expectBytes(t, stage, "private")
	expectBytes(t, src, "user")
}

func TestAppleExportKeepsOriginalAndRequiresIssuedLease(t *testing.T) {
	dir := appleDirs(t)
	src := filepath.Join(dir, "Inbox", "clip.mov")
	put(t, src, "original data")
	out, e := copyAppleForExport(context.Background(), dir, "inbox", "clip.mov")
	if e != nil {
		t.Fatal(e)
	}
	if filepath.Base(out) != "clip.mov" || !strings.HasPrefix(out, filepath.Join(dir, appleExports)+"/") {
		t.Fatalf("unexpected output: %s", out)
	}
	expectBytes(t, out, "original data")
	put(t, src, "edited")
	expectBytes(t, out, "original data")
	if e = sweepAppleTransient(dir); e != nil {
		t.Fatal(e)
	}
	expectBytes(t, out, "original data")
	if e = releaseAppleCopy(src); e == nil {
		t.Fatal("deleted or accepted original path")
	}
	if e = releaseAppleCopy(out); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Lstat(filepath.Dir(out)); !os.IsNotExist(e) {
		t.Fatal("issued export not reclaimed")
	}
	if e = releaseAppleCopy(out); e == nil {
		t.Fatal("reused old cleanup capability")
	}
	expectBytes(t, src, "edited")
}

func TestAppleExportRejectsTraversalLinksAndSpecialFiles(t *testing.T) {
	dir := appleDirs(t)
	outside := t.TempDir()
	original := filepath.Join(outside, "secret")
	put(t, original, "keep")
	root := filepath.Join(dir, appleMirror)
	if e := os.Symlink(outside, filepath.Join(root, "link")); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(original, filepath.Join(root, "file")); e != nil {
		t.Fatal(e)
	}
	if e := os.Link(original, filepath.Join(root, "hard")); e != nil {
		t.Fatal(e)
	}
	for _, tc := range []struct{ kind, path string }{{"mirror", "link/secret"}, {"mirror", "file"}, {"mirror", "hard"}, {"mirror", "../identity"}, {"mirror", ".offlinebridge-x"}, {"unknown", "file"}, {"inbox", "absent"}} {
		if out, e := copyAppleForExport(context.Background(), dir, tc.kind, tc.path); e == nil || out != "" {
			t.Fatal("unsafe export", tc, e, out)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e := copyAppleForExport(ctx, dir, "mirror", "hard"); !errors.Is(e, context.Canceled) {
		t.Fatal("expected cancellation", e)
	}
	items, e := os.ReadDir(filepath.Join(dir, appleExports))
	if e != nil || len(items) != 0 {
		t.Fatal("orphan exports", e)
	}
	expectBytes(t, original, "keep")
}

func TestAppleColdStartSweepsOnlyOwnedLayouts(t *testing.T) {
	dir := appleDirs(t)
	export := filepath.Join(dir, appleExports)
	stage := filepath.Join(dir, appleStaging)
	orphan := filepath.Join(export, strings.Repeat("a", 32))
	if e := os.Mkdir(orphan, 0700); e != nil {
		t.Fatal(e)
	}
	put(t, filepath.Join(orphan, "draft.txt"), "discard")
	outside := t.TempDir()
	userfile := filepath.Join(outside, "keep")
	put(t, userfile, "user")
	if e := os.Symlink(outside, filepath.Join(export, strings.Repeat("b", 32))); e != nil {
		t.Fatal(e)
	}
	put(t, filepath.Join(stage, sampleStage), "orphan")
	put(t, filepath.Join(stage, "NOT-A-STAGING-FILE"), "keep this")
	if e := sweepAppleTransient(dir); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Lstat(orphan); !os.IsNotExist(e) {
		t.Fatal("stale export not removed")
	}
	if _, e := os.Lstat(filepath.Join(stage, sampleStage)); !os.IsNotExist(e) {
		t.Fatal("stale import not removed")
	}
	expectBytes(t, userfile, "user")
	expectBytes(t, filepath.Join(stage, "NOT-A-STAGING-FILE"), "keep this")
}

func TestAppleConcurrentImportsNeverReplace(t *testing.T) {
	dir := appleDirs(t)
	start := make(chan struct{})
	results := make(chan error, 2)
	var writers sync.WaitGroup
	for i, stage := range []string{sampleStage, strings.ReplaceAll(sampleStage, "1f", "2f")} {
		put(t, filepath.Join(dir, appleStaging, stage), string(rune('A'+i)))
		writers.Add(1)
		go func() { defer writers.Done(); <-start; results <- publishApplePrivate(dir, stage, "mirror", "winner") }()
	}
	close(start)
	writers.Wait()
	close(results)
	succeeded, collisions := 0, 0
	for err := range results {
		if err == nil {
			succeeded++
		} else if errors.Is(err, errAppleCollision) {
			collisions++
		} else {
			t.Fatal(err)
		}
	}
	if succeeded != 1 || collisions != 1 {
		t.Fatal(succeeded, collisions)
	}
}

func TestAppleExportBoundAndRelease(t *testing.T) {
	dir := appleDirs(t)
	put(t, filepath.Join(dir, "Inbox", "x"), "data")
	paths := []string{}
	defer func() {
		for _, p := range paths {
			_ = releaseAppleCopy(p)
		}
	}()
	for i := 0; i < activeCopyLimit; i++ {
		p, e := copyAppleForExport(context.Background(), dir, "inbox", "x")
		if e != nil {
			t.Fatal(e)
		}
		paths = append(paths, p)
	}
	if _, e := copyAppleForExport(context.Background(), dir, "inbox", "x"); e == nil {
		t.Fatal("copy cap ignored")
	}
}

// Cancel only after observing a partial output. No sleep, large fixtures, or
// timing assumptions; the copy is interrupted by the regular context checks.
type cancelWhenCopying struct {
	context.Context
	cancel context.CancelFunc
	path   string
	seen   atomic.Bool
}

func (c *cancelWhenCopying) Err() error {
	if c.Context.Err() == nil {
		buckets, _ := os.ReadDir(c.path)
		for _, bucket := range buckets {
			info, err := os.Stat(filepath.Join(c.path, bucket.Name(), "large"))
			if err == nil && info.Size() > 0 {
				c.seen.Store(true)
				c.cancel()
				break
			}
		}
	}
	return c.Context.Err()
}

func TestAppleExportCancelsWithoutReturningPartialCopy(t *testing.T) {
	dir := appleDirs(t)
	src := filepath.Join(dir, "Inbox", "large")
	put(t, src, strings.Repeat("x", 1<<20))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	hook := &cancelWhenCopying{Context: ctx, cancel: cancel, path: filepath.Join(dir, appleExports)}
	out, err := copyAppleForExport(hook, dir, "inbox", "large")
	if out != "" {
		_ = releaseAppleCopy(out)
		t.Fatal("cancelled export was issued")
	}
	if !hook.seen.Load() || !errors.Is(err, context.Canceled) {
		t.Fatal("partial copy did not cancel", err)
	}
	items, err := os.ReadDir(hook.path)
	if err != nil || len(items) != 0 {
		t.Fatal("cancelled export leaked private files", err)
	}
}

func TestAppleReleaseDoesNotRemoveReusedName(t *testing.T) {
	dir := appleDirs(t)
	put(t, filepath.Join(dir, "Inbox", "x"), "original")
	out, err := copyAppleForExport(context.Background(), dir, "inbox", "x")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(out); err != nil {
		t.Fatal(err)
	}
	put(t, out, "new file")
	if err = releaseAppleCopy(out); !errors.Is(err, errAppleEntry) {
		t.Fatal("expected stale lease", err)
	}
	expectBytes(t, out, "new file")
}

func TestAppleImportRejectsPortableSiblingAliases(t *testing.T) {
	for _, pair := range [][2]string{
		{"Notes.txt", "notes.txt"},
		{"Café.md", "Cafe\u0301.md"},
		{"Σ.txt", "ς.txt"},
		{"Kelvin.txt", "\u212Aelvin.txt"},
	} {
		t.Run(pair[0], func(t *testing.T) {
			dir := appleDirs(t)
			mirror := filepath.Join(dir, appleMirror)
			stage := filepath.Join(dir, appleStaging, sampleStage)
			original := filepath.Join(mirror, pair[0])
			put(t, stage, "first")
			if err := publishApplePrivate(dir, sampleStage, "mirror", pair[0]); err != nil {
				t.Fatal(err)
			}
			put(t, stage, "second")
			if err := publishApplePrivate(dir, sampleStage, "mirror", pair[1]); !errors.Is(err, errAppleCollision) {
				t.Fatalf("portable aliases did not collide: %q and %q: %v", pair[0], pair[1], err)
			}
			expectBytes(t, original, "first")
			expectBytes(t, stage, "second")
			entries, err := os.ReadDir(mirror)
			if err != nil || len(entries) != 1 {
				t.Fatal("mirror has duplicate aliases", entries, err)
			}
			if err := publishApplePrivate(dir, sampleStage, "mirror", "Different.txt"); err != nil {
				t.Fatal(err)
			}
			snapshot, err := syncplan.Scan(mirror)
			if err != nil || len(snapshot) != 2 {
				t.Fatal("mirror is no longer synchronizable", snapshot, err)
			}
		})
	}
}

func TestAppleImportRejectsPortableFolderAndReservedAliases(t *testing.T) {
	dir := appleDirs(t)
	mirror := filepath.Join(dir, appleMirror)
	stage := filepath.Join(dir, appleStaging, sampleStage)
	if err := os.Mkdir(filepath.Join(mirror, "Project"), 0700); err != nil {
		t.Fatal(err)
	}
	put(t, stage, "original staged bytes")
	for _, name := range []string{"project", "PROJECT/new.txt", ".OFFLINEBRIDGE-history", ".OfflineBridge"} {
		if err := publishApplePrivate(dir, sampleStage, "mirror", name); err == nil {
			t.Fatalf("ambiguous publication accepted: %q", name)
		}
		expectBytes(t, stage, "original staged bytes")
	}
	// The correctly spelled parent remains usable. If a case-sensitive
	// volume already contains an alias of the parent, reject publication
	// through either spelling until that mirror is unambiguous.
	if err := os.Mkdir(filepath.Join(mirror, "project"), 0700); err != nil {
		if !os.IsExist(err) {
			t.Fatal(err)
		}
	} else {
		for _, name := range []string{"Project/new.txt", "project/new.txt"} {
			if err := publishApplePrivate(dir, sampleStage, "mirror", name); !errors.Is(err, errAppleCollision) {
				t.Fatal(name, err)
			}
		}
		if err := os.Remove(filepath.Join(mirror, "project")); err != nil {
			t.Fatal(err)
		}
	}
	if err := publishApplePrivate(dir, sampleStage, "mirror", "Project/new.txt"); err != nil {
		t.Fatal(err)
	}
	expectBytes(t, filepath.Join(mirror, "Project", "new.txt"), "original staged bytes")
}

func TestAppleSiblingEnumerationHasHardLimit(t *testing.T) {
	dir := appleDirs(t)
	mirror := filepath.Join(dir, appleMirror)
	for _, name := range []string{"A", "B", "C"} {
		put(t, filepath.Join(mirror, name), "x")
	}
	for _, limit := range []int{2, 3, 4} {
		root, err := openAppleRoot(dir, appleMirror)
		if err != nil {
			t.Fatal(err)
		}
		err = checkAppleSiblings(root, "new", false, limit)
		root.Close()
		if limit < 4 && !errors.Is(err, syncplan.ErrLimit) {
			t.Fatal("bounded check did not reject full directory", err)
		}
		if limit == 4 && err != nil {
			t.Fatal("room for fourth entry refused", err)
		}
	}
}
