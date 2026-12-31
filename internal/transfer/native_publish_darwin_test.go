//go:build darwin

package transfer

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAppleNativePublicationNeverReplaces(t *testing.T) {
	rootDir := t.TempDir()
	r, e := os.OpenRoot(rootDir)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	ref := strings.Repeat("a", 32)
	source := ".offlinebridge-new-" + ref
	orig := []byte("original")
	incoming := []byte("incoming")
	for name, v := range map[string][]byte{source: incoming, "keep.txt": orig} {
		if e = os.WriteFile(filepath.Join(rootDir, name), v, 0600); e != nil {
			t.Fatal(e)
		}
	}
	held, e := r.Open(source)
	if e != nil {
		t.Fatal(e)
	}
	defer held.Close()
	if e = PublishNoReplace(r, source, held, r, "keep.txt"); !errors.Is(e, os.ErrExist) {
		t.Fatal("occupied destination must produce EEXIST", e)
	}
	if b, e := os.ReadFile(filepath.Join(rootDir, "keep.txt")); e != nil || string(b) != string(orig) {
		t.Fatal("original was not retained", e)
	}
	if e = PublishNoReplace(r, source, held, r, "fresh.txt"); e != nil {
		t.Fatal(e)
	}
	if b, e := os.ReadFile(filepath.Join(rootDir, "fresh.txt")); e != nil || string(b) != string(incoming) {
		t.Fatal("wrong published content", e)
	}
	fresh, e := r.Open("fresh.txt")
	if e != nil {
		t.Fatal(e)
	}
	defer fresh.Close()
	capture := ".offlinebridge-capture-" + ref
	if e = os.WriteFile(filepath.Join(rootDir, capture), orig, 0600); e != nil {
		t.Fatal(e)
	}
	if moved, e := CaptureNoReplace(r, "fresh.txt", fresh, capture); moved || !errors.Is(e, os.ErrExist) {
		t.Fatal("occupied capture overwritten", moved, e)
	}
	if b, e := os.ReadFile(filepath.Join(rootDir, "fresh.txt")); e != nil || string(b) != string(incoming) {
		t.Fatal("occupied capture consumed live object", e)
	}
}
