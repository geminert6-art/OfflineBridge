package syncplan

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExclusionsCanonicalExactCaseFoldAndBounds(t *testing.T) {
	a, e := CompileExclusions([]string{".git", "node_modules", "NODE_MODULES/cache", "private/Σ", "private/ς", "work/.env"})
	if e != nil {
		t.Fatal(e)
	}
	b, e := CompileExclusions([]string{"work/.ENV", "private/σ", "Node_Modules", ".GIT"})
	if e != nil || a.Digest() == "" || a.Digest() != b.Digest() {
		t.Fatal(a.Digest(), b.Digest(), e)
	}
	for _, p := range []string{".git", ".GIT/objects/tree", "Node_Modules/a", "private/ς/nested", "work/.ENV"} {
		if !a.Excludes(p) || !errors.Is(a.CheckPaths(p), ErrExcluded) {
			t.Fatal("not excluded", p)
		}
	}
	for _, p := range []string{"nested/.git/objects/tree", ".gitignore", "node_modules_old/a", "private/other", "work/.env.sample"} {
		if a.Excludes(p) || a.CheckPaths(p) != nil {
			t.Fatal("overbroad", p)
		}
	}
	n, e := NormalizeExclusions([]string{"node_modules/cache", "node_modules", "NODE_MODULES"})
	if e != nil || len(n) != 1 {
		t.Fatal(n, e)
	}
	empty, e := CompileExclusions(nil)
	if e != nil || empty.Digest() != "" || empty.Excludes("a") {
		t.Fatal(empty, e)
	}
	for _, p := range []string{"", ".", "../x", "/x", "foo/", "a/*", "foo\\bar", "a/b.", ".offlinebridge-private", "CON", "x/y//z", "a\x00b"} {
		if _, e := CompileExclusions([]string{p}); e == nil {
			t.Fatal("invalid accepted", p)
		}
	}
	many := make([]string, MaxExclusions+1)
	for i := range many {
		many[i] = "same"
	}
	if _, e := CompileExclusions(many); e == nil {
		t.Fatal("input count bypass")
	}
	long := make([]string, MaxExclusions)
	for i := range long {
		long[i] = strings.Repeat("x/", 30) + strings.Repeat("y", 240)
	}
	if _, e := CompileExclusions(long); e == nil {
		t.Fatal("input budget bypass")
	}
}
func exclusionWrite(t *testing.T, root, rel, value string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(p, []byte(value), 0600); e != nil {
		t.Fatal(e)
	}
}
func TestExcludedBranchesNeverHashedOrObserved(t *testing.T) {
	root := t.TempDir()
	exclusionWrite(t, root, "work.txt", "shared words")
	exclusionWrite(t, root, "nested/.git/keep", "allowed")
	exclusionWrite(t, root, ".git/data", "private object")
	exclusionWrite(t, root, "Credentials.env", "do not read")
	exclusionWrite(t, root, "private/overflow", "private bytes")
	if e := os.Symlink(filepath.Join(root, "work.txt"), filepath.Join(root, "private", "unsafe-link")); e != nil {
		t.Skip("symlink unavailable", e)
	}
	f, e := CompileExclusions([]string{".git", "credentials.ENV", "private"})
	if e != nil {
		t.Fatal(e)
	}
	if _, e := Scan(root); e == nil {
		t.Fatal("unsafe unfiltered tree indexed")
	}
	id, e := DirectoryIdentity(root)
	if e != nil {
		t.Fatal(e)
	}
	progress := map[string]bool{}
	s, e := ScanBound(context.Background(), root, id, ScanOptions{Exclusions: f, Progress: func(p Progress) {
		progress[p.Path] = true
		if f.Excludes(p.Path) {
			t.Fatal("excluded body read", p.Path)
		}
	}})
	if e != nil || len(s) != 2 || s["work.txt"].Path != "work.txt" || s["nested/.git/keep"].Path != "nested/.git/keep" || len(progress) != 2 {
		t.Fatal(s, progress, e)
	}
	x, e := MetadataFingerprintBound(t.Context(), root, id, f)
	if e != nil {
		t.Fatal(e)
	}
	exclusionWrite(t, root, ".git/data", "bigger private object")
	exclusionWrite(t, root, "private/overflow", "private edit")
	y, e := MetadataFingerprintBound(t.Context(), root, id, f)
	if e != nil || x != y {
		t.Fatal("excluded metadata changed", x, y, e)
	}
	exclusionWrite(t, root, "work.txt", "new shared words")
	z, e := MetadataFingerprintBound(t.Context(), root, id, f)
	if e != nil || z == y {
		t.Fatal("included change missed", z, e)
	}
}
func TestExcludedManifestAndGeneratedConflictName(t *testing.T) {
	s := file("note.txt", "")
	candidate, e := SuggestConflictPath(s.Path, s, Snapshot{s.Path: s})
	if e != nil {
		t.Fatal(e)
	}
	set, e := CompileExclusions([]string{candidate, "secret"})
	if e != nil {
		t.Fatal(e)
	}
	x := s
	x.Path = "SeCrEt/unknown"
	if e = set.ValidateSnapshot(Snapshot{x.Path: x}); !errors.Is(e, ErrExcluded) {
		t.Fatal(e)
	}
	index, e := NewConflictIndex(Snapshot{s.Path: s})
	if e != nil {
		t.Fatal(e)
	}
	target, reused, e := index.TargetFiltered(s.Path, s, true, set)
	if e != nil || reused || target == candidate || set.Excludes(target) {
		t.Fatal(target, reused, e)
	}
}
func TestExactDirectorySpellingCannotReadAlias(t *testing.T) {
	root := t.TempDir()
	exclusionWrite(t, root, "Private/Token", "secret")
	id, e := DirectoryIdentity(root)
	if e != nil {
		t.Fatal(e)
	}
	for _, path := range []string{"private/Token", "Private/token"} {
		f, e := CurrentBound(t.Context(), root, id, path)
		if e == nil || f != nil {
			t.Fatal(path, f, e)
		}
	}
	f, e := CurrentBound(t.Context(), root, id, "Public/nonexistent")
	if e != nil || f != nil {
		t.Fatal("genuine absence failed", f, e)
	}
}
func TestConfirmStagedSourceMovedIntoExcludedBranch(t *testing.T) {
	root := t.TempDir()
	exclusionWrite(t, root, "outgoing/note", "secret")
	id, e := DirectoryIdentity(root)
	if e != nil {
		t.Fatal(e)
	}
	s, e := Scan(root)
	if e != nil {
		t.Fatal(e)
	}
	want := s["outgoing/note"]
	opened, e := OpenCurrentBound(root, id, want)
	if e != nil {
		t.Fatal(e)
	}
	defer opened.Close()
	if e = os.Rename(filepath.Join(root, "outgoing"), filepath.Join(root, "private")); e != nil {
		t.Skip("open directory move unavailable", e)
	}
	if e = ConfirmCurrentBound(root, id, want, opened); e == nil {
		t.Fatal("stale source authorized")
	}
}
