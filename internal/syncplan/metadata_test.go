package syncplan

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestMetadataHintTracksStructureAndIdentityNotPrivateNames(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" && runtime.GOOS != "android" && runtime.GOOS != "darwin" && runtime.GOOS != "ios" {
		t.Skip("no reliable native change stamp")
	}
	root := t.TempDir()
	id, e := DirectoryIdentity(root)
	if e != nil {
		t.Fatal(e)
	}
	p := put(t, root, "docs/ideas", "sample")
	stamp := func() string {
		t.Helper()
		s, e := MetadataFingerprintBound(t.Context(), root, id)
		if e != nil || len(s) != 64 {
			t.Fatal(s, e)
		}
		return s
	}
	s := stamp()
	if stamp() != s {
		t.Fatal("read-only observation changed quiet metadata")
	}
	// Only ordinary names matter; root's own mtime is not a filename.
	put(t, root, ".offlinebridge-reserved-example", "not shared")
	if stamp() != s {
		t.Fatal("private root metadata leaked")
	}
	if e = os.Rename(p, filepath.Join(root, "docs", "other")); e != nil {
		t.Fatal(e)
	}
	next := stamp()
	if next == s {
		t.Fatal("rename invisible")
	}
	s = next
	if e = os.Mkdir(filepath.Join(root, "empty"), 0700); e != nil {
		t.Fatal(e)
	}
	next = stamp()
	if next == s {
		t.Fatal("new empty folder not noticed")
	}
	s = next
	q := filepath.Join(root, "docs", "other")
	st, e := os.Stat(q)
	if e != nil {
		t.Fatal(e)
	}
	// Persist the *selected* file identity even for same-sized, same-mtime
	// replacements used by commonplace atomic-save editors.
	put(t, root, "tempfile", "update")
	if e = os.Chtimes(filepath.Join(root, "tempfile"), st.ModTime(), st.ModTime()); e != nil {
		t.Fatal(e)
	}
	if e = os.Remove(q); e != nil {
		t.Fatal(e)
	}
	if e = os.Rename(filepath.Join(root, "tempfile"), q); e != nil {
		t.Fatal(e)
	}
	if stamp() == s {
		t.Fatal("replaced file was not noticed")
	}
	if e = os.Symlink(t.TempDir(), filepath.Join(root, "redirect")); e == nil {
		if _, e = MetadataFingerprintBound(t.Context(), root, id); !errors.Is(e, ErrSpecialFile) {
			t.Fatal("special entry accepted", e)
		}
	}
	ctx, stop := context.WithCancel(t.Context())
	stop()
	if _, e = MetadataFingerprintBound(ctx, root, id); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	if _, e = MetadataFingerprintBound(t.Context(), root, ""); e == nil {
		t.Fatal("unbound root used as cache")
	}
	missing := filepath.Join(t.TempDir(), "missing")
	if _, e = MetadataFingerprintBound(t.Context(), missing, id); e == nil {
		t.Fatal("unavailable root interpreted as empty")
	}
}

func BenchmarkMetadataIdleVsContentScan(b *testing.B) {
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" && runtime.GOOS != "android" && runtime.GOOS != "darwin" && runtime.GOOS != "ios" {
		b.Skip("no native metadata hints")
	}
	root := b.TempDir()
	payload := bytes.Repeat([]byte("offline bridge benchmark bytes!"), 8739)
	const count = 128
	var total int64
	for i := range count {
		name := filepath.Join(root, fmt.Sprintf("%03d.bin", i))
		if e := os.WriteFile(name, payload, 0600); e != nil {
			b.Fatal(e)
		}
		total += int64(len(payload))
	}
	grant, e := DirectoryIdentity(root)
	if e != nil {
		b.Fatal(e)
	}
	b.Run("stat-only", func(b *testing.B) {
		b.ReportMetric(0, "file-body-bytes/op")
		for b.Loop() {
			if _, e := MetadataFingerprintBound(b.Context(), root, grant); e != nil {
				b.Fatal(e)
			}
		}
	})
	b.Run("full-SHA-256", func(b *testing.B) {
		b.SetBytes(total)
		b.ReportMetric(float64(total), "file-body-bytes/op")
		for b.Loop() {
			if _, e := ScanBound(b.Context(), root, grant, ScanOptions{}); e != nil {
				b.Fatal(e)
			}
		}
	})
}

func TestMetadataHintNeverRequiresWholeFileRead(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "android" && runtime.GOOS != "darwin" && runtime.GOOS != "ios" {
		t.Skip("Linux atime observation")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "sparse.bin")
	f, e := os.Create(path)
	if e != nil {
		t.Fatal(e)
	}
	if e = f.Truncate(1 << 30); e != nil {
		f.Close()
		t.Skip("test filesystem cannot create a sparse file", e)
	}
	f.Close()
	day := time.Unix(946684800, 0)
	if e = os.Chtimes(path, day, day.Add(time.Hour)); e != nil {
		t.Fatal(e)
	}
	id, e := DirectoryIdentity(dir)
	if e != nil {
		t.Fatal(e)
	}
	// The test volume need not physically allocate or stream a gigabyte.
	// Separate Linux atime assertion lives in metadata_linux_test.
	if _, e = MetadataFingerprintBound(t.Context(), dir, id); e != nil {
		t.Fatal(e)
	}
}
