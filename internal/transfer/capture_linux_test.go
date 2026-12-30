//go:build linux

package transfer

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAtomicCaptureNeverClobbersOccupiedTarget(t *testing.T) {
	root := t.TempDir()
	leaf := "live.txt"
	raw := ".offlinebridge-capture-" + strings.Repeat("a", 32)
	for name, value := range map[string]string{leaf: "original", raw: "already occupied"} {
		if e := os.WriteFile(filepath.Join(root, name), []byte(value), 0600); e != nil {
			t.Fatal(e)
		}
	}
	r, e := os.OpenRoot(root)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	f, e := r.Open(leaf)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	moved, e := CaptureNoReplace(r, leaf, f, raw)
	if moved || !errors.Is(e, os.ErrExist) {
		t.Fatal(moved, e)
	}
	for name, want := range map[string]string{leaf: "original", raw: "already occupied"} {
		b, e := os.ReadFile(filepath.Join(root, name))
		if e != nil || string(b) != want {
			t.Fatal(name, string(b), e)
		}
	}
}
func TestAtomicCaptureRejectsSubstitutedSameBytes(t *testing.T) {
	root := t.TempDir()
	leaf := "live.txt"
	raw := ".offlinebridge-capture-" + strings.Repeat("b", 32)
	if e := os.WriteFile(filepath.Join(root, leaf), []byte("same"), 0600); e != nil {
		t.Fatal(e)
	}
	r, e := os.OpenRoot(root)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	f, e := r.Open(leaf)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	if e = r.Rename(leaf, "other.txt"); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(root, leaf), []byte("same"), 0600); e != nil {
		t.Fatal(e)
	}
	moved, e := CaptureNoReplace(r, leaf, f, raw)
	if moved || !errors.Is(e, ErrUnsafe) {
		t.Fatal(moved, e)
	}
	if _, e = r.Lstat(raw); !errors.Is(e, os.ErrNotExist) {
		t.Fatal(e)
	}
	if _, e = r.Lstat(leaf); e != nil {
		t.Fatal(e)
	}
}
