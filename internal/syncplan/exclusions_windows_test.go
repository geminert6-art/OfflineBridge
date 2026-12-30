//go:build windows

package syncplan

import (
	"errors"
	"golang.org/x/sys/windows"
	"path/filepath"
	"strings"
	"testing"
)

func TestWindowsShortNameIsNotAnAuthorizedAlias(t *testing.T) {
	root := t.TempDir()
	name := "Private credential archive.txt"
	exclusionWrite(t, root, name, "secret")
	ptr, e := windows.UTF16PtrFromString(filepath.Join(root, name))
	if e != nil {
		t.Fatal(e)
	}
	buf := make([]uint16, 32768)
	n, e := windows.GetShortPathName(ptr, &buf[0], uint32(len(buf)))
	if e != nil || n == 0 || int(n) >= len(buf) {
		t.Skip("DOS aliases unavailable", e)
	}
	alias := filepath.Base(windows.UTF16ToString(buf[:n]))
	if strings.EqualFold(alias, name) {
		t.Skip("no distinct DOS alias")
	}
	id, e := DirectoryIdentity(root)
	if e != nil {
		t.Fatal(e)
	}
	got, e := CurrentBound(t.Context(), root, id, alias)
	if got != nil || !errors.Is(e, ErrCollision) {
		t.Fatal(alias, got, e)
	}
	want := file(alias, "secret")
	f, e := OpenCurrentBound(root, id, want)
	if f != nil {
		f.Close()
		t.Fatal("alias opened via pull")
	}
	if !errors.Is(e, ErrCollision) {
		t.Fatal(e)
	}
}
