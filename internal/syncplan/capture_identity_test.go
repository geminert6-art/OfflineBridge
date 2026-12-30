package syncplan

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestApplyOccupiedPrivateCaptureRemainsUntouched(t *testing.T) {
	root := t.TempDir()
	put(t, root, "doc", "old")
	prev := file("doc", "old")
	var raw string
	r, e := applyCopy(t.Context(), root, &prev, file("doc", "new"), strings.NewReader("new"), func(at string) {
		if at == "before-capture" {
			entries, er := os.ReadDir(root)
			if er != nil {
				t.Fatal(er)
			}
			for _, x := range entries {
				if strings.HasPrefix(x.Name(), ".offlinebridge-receipt-") {
					id := strings.TrimSuffix(strings.TrimPrefix(x.Name(), ".offlinebridge-receipt-"), ".json")
					raw = capturedName(id)
				}
			}
			if raw == "" {
				t.Fatal("missing intent")
			}
			put(t, root, raw, "other writer")
		}
	})
	if e == nil || r.Replaced || contents(t, root, "doc") != "old" || contents(t, root, raw) != "other writer" {
		t.Fatal(r, e)
	}
}
func TestForgetVersionRefusesSubstitutedSameBytesObject(t *testing.T) {
	for _, target := range []string{"raw", "frozen"} {
		t.Run(target, func(t *testing.T) {
			root := t.TempDir()
			put(t, root, "doc", "old")
			prev := file("doc", "old")
			r, e := ApplyCopy(context.Background(), root, &prev, file("doc", "new"), strings.NewReader("new"))
			if e != nil {
				t.Fatal(e)
			}
			name := oldName(r.VersionID)
			if target == "raw" {
				name = capturedName(r.VersionID)
			}
			if e = os.Rename(filepath.Join(root, name), filepath.Join(root, "other-object")); e != nil {
				t.Fatal(e)
			}
			put(t, root, name, "old")
			if e = ForgetVersion(t.Context(), root, "doc", r.VersionID); !errors.Is(e, ErrRecovery) {
				t.Fatal(e)
			}
			if contents(t, root, name) != "old" || contents(t, root, "doc") != "new" {
				t.Fatal("substituted/local data removed")
			}
		})
	}
}
