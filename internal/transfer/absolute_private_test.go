//go:build !windows

package transfer

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPrivateBaseTraversesExecuteOnlyAncestors(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "system-parent")
	leaf := filepath.Join(parent, "private")
	if err := os.MkdirAll(leaf, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(parent, 0100); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(parent, 0700) })
	r, abs, err := privateLeafRoot(leaf)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if abs != leaf {
		t.Fatalf("canonical: %q", abs)
	}
	f, err := r.OpenFile("probe", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("safe")
	_ = f.Close()
	if _, err = r.Open("../outside"); err == nil {
		t.Fatal("relative traversal allowed")
	}
}
func TestPrivateBaseAllowsOSAncestorAliasButRejectsLinkedLeaf(t *testing.T) {
	base := t.TempDir()
	real := filepath.Join(base, "real")
	leaf := filepath.Join(real, "leaf")
	if err := os.MkdirAll(leaf, 0700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(base, "alias")
	if err := os.Symlink(real, alias); err != nil {
		t.Skip(err)
	}
	r, abs, err := privateLeafRoot(filepath.Join(alias, "leaf"))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if abs != filepath.Join(alias, "leaf") {
		t.Fatalf("trusted path spelling changed: %s", abs)
	}
	linked := filepath.Join(base, "linked")
	if err = os.Symlink(leaf, linked); err != nil {
		t.Fatal(err)
	}
	if _, _, err = privateLeafRoot(linked); err == nil {
		t.Fatal("linked final leaf allowed")
	}
}
