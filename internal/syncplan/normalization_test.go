package syncplan

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestNormalizationCollisionAndStableWireFilter(t *testing.T) {
	composed, decomposed := "Café", "Cafe\u0301"
	for _, pair := range [][2]string{{composed, decomposed}, {composed + "/one", decomposed + "/two"}, {composed, decomposed + "/two"}} {
		if err := Validate(snap(file(pair[0], "a"), file(pair[1], "b"))); !errors.Is(err, ErrCollision) {
			t.Fatalf("%q aliases were not rejected: %v", pair, err)
		}
	}
	for _, tc := range []struct{ chosen, enumerated, wire string }{
		{composed, decomposed, "03edce8179c84f6223faac352b87a995d61420dadd9cc491a6ffc255990c651c"},
		{decomposed, composed, "832b42d1f59bbb8adefa6509fdc06f71c62252ff8806526e32022b238e7897d3"},
	} {
		x, e := CompileExclusions([]string{tc.chosen})
		if e != nil || x.Digest() != tc.wire {
			t.Fatal("existing v1 grant digest changed", x.Digest(), e)
		}
		p := tc.enumerated + "/draft.txt"
		if !x.Excludes(p) || !errors.Is(x.CheckPaths(p), ErrExcluded) || x.Excludes(tc.enumerated+"-show/draft.txt") {
			t.Fatal("wrong normalization-aware visibility")
		}
		root := t.TempDir()
		put(t, root, p, "must not be indexed")
		put(t, root, "ok.txt", "index this")
		got, e := ScanWithOptions(t.Context(), root, ScanOptions{Exclusions: x})
		if e != nil || len(got) != 1 || got["ok.txt"].Path != "ok.txt" {
			t.Fatal("excluded name visible", e)
		}
		// Preserve native APFS enumeration spelling: if it has already returned
		// the requested name, choose the other representation for the check.
		ents, e := os.ReadDir(root)
		if e != nil {
			t.Fatal(e)
		}
		for _, d := range ents {
			if d.IsDir() {
				expect := tc.chosen
				if d.Name() == expect {
					expect = tc.enumerated
				}
				r, e := os.OpenRoot(filepath.Clean(root))
				if e != nil {
					t.Fatal(e)
				}
				e = checkCase(r, expect)
				r.Close()
				if !errors.Is(e, ErrCollision) {
					t.Fatal("existing alias not rejected", e)
				}
			}
		}
	}
}
