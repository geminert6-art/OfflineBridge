//go:build darwin && !ios

package applepath

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDesktopGrantsTrackSystemAliasesButNotUserSymlinks(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "Café")
	child := filepath.Join(dir, "child")
	sibling := filepath.Join(base, "other")
	for _, p := range []string{child, sibling} {
		if e := os.MkdirAll(p, 0700); e != nil {
			t.Fatal(e)
		}
	}
	hold, e := os.Stat(dir)
	if e != nil {
		t.Fatal(e)
	}
	for _, spelling := range []string{dir, filepath.Join(base, "café"), filepath.Join(base, "Cafe\u0301")} {
		actual, e := os.Stat(spelling)
		if e != nil || !os.SameFile(hold, actual) {
			continue
		} // actual filesystem decides equivalence
		if !Same(dir, spelling) || !Contains(spelling, child) || Contains(child, spelling) || Contains(spelling, sibling) || Same(child, spelling) {
			t.Fatal("mis-identified local folder", spelling)
		}
	}
	link := filepath.Join(base, "picked link")
	if e = os.Symlink(dir, link); e != nil {
		t.Fatal(e)
	}
	if r, _, e := Open(filepath.Join(link, "child")); e == nil {
		r.Close()
		t.Fatal("user-controlled symlink accepted")
	}
	if r, _, e := Open(dir + "/../other"); e == nil {
		r.Close()
		t.Fatal("ambiguous parent traversal accepted")
	}
	if Same(dir, link) || !Contains(dir, link) {
		t.Fatal("unverified alias should be denied")
	}
	if real, e := filepath.EvalSymlinks("/tmp"); e == nil && real == "/private/tmp" && !Same("/tmp", real) {
		t.Fatal("macOS' fixed /tmp alias failed identity comparison")
	}
}
