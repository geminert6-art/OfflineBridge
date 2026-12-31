//go:build windows

package winpath

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestDirectoryChainRefusesAmbiguousNames(t *testing.T) {
	for _, p := range []string{
		`C:relative`, `\\server\share\dir`, `\\?\C:\dir`, `C:\dir\..\dir`,
		`C:\dir\file:stream`, `C:\dir.\child`, `C:\dir \child`, `C:\dir\NUL`,
	} {
		if err := CheckDirectoryChain(p); !errors.Is(err, errAmbiguous) {
			t.Errorf("invalid path %q was not rejected before lookup: %v", p, err)
		}
	}
}

func TestDirectoryChainPinsRealDirectoryAndRefusesJunction(t *testing.T) {
	base := t.TempDir()
	target := filepath.Join(base, "target")
	child := filepath.Join(target, "child")
	if err := os.MkdirAll(child, 0700); err != nil {
		t.Fatal(err)
	}
	verified, err := OpenDirectoryChain(child)
	if err != nil {
		t.Fatal(err)
	}
	defer verified.Close()
	got, err := verified.Stat()
	if err != nil {
		t.Fatal(err)
	}
	ordinary, err := os.Open(child)
	if err != nil {
		t.Fatal(err)
	}
	defer ordinary.Close()
	want, err := ordinary.Stat()
	if err != nil || !os.SameFile(got, want) {
		t.Fatalf("opened handle does not identify the selected directory: %v", err)
	}
	if err := CheckDirectoryChain(child + `\`); err != nil {
		t.Fatalf("ordinary directory with trailing separator rejected: %v", err)
	}
	if e := CheckDirectoryChain(filepath.Join(target, "absent")); !errors.Is(e, os.ErrNotExist) {
		t.Fatalf("genuinely missing component was not distinguishable: %v", e)
	}
	sys, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	// Junctions don't require symlink-creation privileges on NTFS. Pass
	// only fixed literal relative paths through the command interpreter.
	cmd := exec.Command(filepath.Join(sys, "cmd.exe"), "/d", "/c", "mklink", "/J", "junction", "target")
	cmd.Dir = base
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("cannot create junction fixture: %v: %s", err, b)
	}
	link := filepath.Join(base, "junction")
	t.Cleanup(func() { os.Remove(link) })
	for _, p := range []string{link, filepath.Join(link, "child"), filepath.Join(link, "absent")} {
		err := CheckDirectoryChain(p)
		if err == nil || errors.Is(err, os.ErrNotExist) {
			t.Errorf("junction ancestor incorrectly passed validation or appeared missing: %s (%v)", p, err)
		}
	}
}
