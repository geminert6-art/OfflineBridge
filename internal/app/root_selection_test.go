package app

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCanonicalRootRequiresExplicitAbsoluteSelection(t *testing.T) {
	for _, path := range []string{".", "..", "relative-folder", "relative-folder/other"} {
		if _, e := canonicalRoot(path); e == nil || !strings.Contains(e.Error(), "absolute") {
			t.Fatalf("relative root %q accepted: %v", path, e)
		}
	}
	parent := t.TempDir()
	folder := filepath.Join(parent, "selected")
	if runtime.GOOS != "windows" {
		folder += " "
	}
	if e := os.Mkdir(folder, 0700); e != nil {
		t.Fatal(e)
	}
	selected, e := canonicalRoot(folder)
	if e != nil || selected != folder {
		t.Fatalf("literal selected root changed: %q %v", selected, e)
	}
}
