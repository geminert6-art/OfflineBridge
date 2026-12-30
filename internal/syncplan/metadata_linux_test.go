//go:build linux

package syncplan

import (
	"os"
	"syscall"
	"testing"
	"time"
)

func TestMetadataFingerprintReadsNoDocumentContent(t *testing.T) {
	root := t.TempDir()
	p := put(t, root, "pages/book", "some local text")
	old := time.Unix(946684800, 0)
	if e := os.Chtimes(p, old, old.Add(time.Hour)); e != nil {
		t.Fatal(e)
	}
	id, e := DirectoryIdentity(root)
	if e != nil {
		t.Fatal(e)
	}
	var pre, post syscall.Stat_t
	if e = syscall.Stat(p, &pre); e != nil {
		t.Fatal(e)
	}
	if _, e = MetadataFingerprintBound(t.Context(), root, id); e != nil {
		t.Fatal(e)
	}
	if e = syscall.Stat(p, &post); e != nil {
		t.Fatal(e)
	}
	if pre.Atim != post.Atim {
		t.Fatalf("document was accessed by a metadata-only traversal: %v -> %v", pre.Atim, post.Atim)
	}
}
