//go:build windows

package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// Tests use the filesystem's real alias rather than assuming "~1"; 8.3
// creation can be disabled per volume. Existing short ancestors still count.
func rootSpellings(t *testing.T, dir string) (string, string) {
	t.Helper()
	long, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	p, err := windows.UTF16PtrFromString(long)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]uint16, 32768)
	n, err := windows.GetShortPathName(p, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 || n >= uint32(len(buf)) {
		t.Fatalf("GetShortPathName: size %d, err %v", n, err)
	}
	short := windows.UTF16ToString(buf[:n])
	if strings.EqualFold(short, long) {
		t.Skip("no distinct 8.3 name is available for this directory or any ancestor")
	}
	return long, short
}

func TestWindowsRootShortNameKeepsContainment(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "Project Folder With A Long Name")
	for _, d := range []string{filepath.Join(dir, "child"), filepath.Join(base, "sibling")} {
		if err := os.MkdirAll(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	long, short := rootSpellings(t, dir)
	for _, selection := range []string{short, long} {
		got, err := canonicalRoot(selection)
		if err != nil || got != selection {
			t.Fatalf("ordinary selected folder %q became %q: %v", selection, got, err)
		}
		for _, other := range []string{long, short} {
			child := filepath.Join(other, "child")
			if !inside(selection, other) || !inside(selection, child) || inside(child, selection) {
				t.Fatalf("wrong equality/descendant relation: %q, %q", selection, other)
			}
			if !sameApprovedRoot(selection, other) || sameApprovedRoot(selection, child) {
				t.Fatalf("wrong exact-directory relation: %q, %q", selection, other)
			}
		}
		if inside(selection, filepath.Join(base, "sibling")) || sameApprovedRoot(selection, filepath.Join(base, "sibling")) {
			t.Fatal("unrelated sibling mistaken for selected root")
		}
	}
}

func TestWindowsRootSettingsProtectStateButAllowRealInbox(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Private Application State With Long Name")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	long, short := rootSpellings(t, path)
	// Simulate a configuration created under a user's short-form TEMP.
	a := startTestApp(t, "Local folder selection", short, "")
	inbox := filepath.Join(long, "Inbox")
	if err := a.updateSettings(actionInput{ReceiveRoot: &inbox}); err != nil {
		t.Fatalf("the same configured Inbox selected under its long name: %v", err)
	}
	// Every other subtree, the state directory itself and an ancestor remain
	// excluded even though their spelling differs from the configured path.
	for _, blocked := range []string{filepath.Join(long, "identity"), long, filepath.Dir(long)} {
		if err := a.updateSettings(actionInput{ReceiveRoot: &blocked}); err == nil {
			t.Fatalf("allowed protected folder %q", blocked)
		}
	}
}

func TestWindowsRootRejectsAmbiguousSelection(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "scope")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{root + " ", root + ".", `\\?\` + root, root + `\..\scope`} {
		if _, err := canonicalRoot(path); err == nil {
			t.Fatalf("allowed ambiguous scope %q", path)
		}
	}
	missing := filepath.Join(parent, "missing")
	if !inside(root, missing) || sameApprovedRoot(root, missing) || sameApprovedRoot(missing, missing) {
		t.Fatal("an unknown path must not be treated as outside or as an approved Inbox")
	}
}

func TestWindowsRootRejectsSymbolicLinkSelection(t *testing.T) {
	parent := t.TempDir()
	target := filepath.Join(parent, "target")
	if err := os.MkdirAll(filepath.Join(target, "child"), 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(parent, "link")
	if err := os.Symlink(target, link); err != nil {
		if errors.Is(err, windows.ERROR_PRIVILEGE_NOT_HELD) || errors.Is(err, windows.ERROR_NOT_SUPPORTED) {
			t.Skipf("directory symlink unavailable: %v (junction is separately covered)", err)
		}
		t.Fatal(err)
	}
	for _, selected := range []string{link, filepath.Join(link, "child")} {
		if _, err := canonicalRoot(selected); err == nil {
			t.Fatalf("a real symbolic link cannot form part of a grant: %q", selected)
		}
	}
}
