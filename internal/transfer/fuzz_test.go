package transfer

import (
	"crypto/sha256"
	"encoding/hex"
	"path"
	"strings"
	"testing"
	"unicode/utf8"
)

func FuzzManifestPathSafety(f *testing.F) {
	for _, s := range []string{"notes/hello.txt", "../../private", "C:/Windows/system.ini", "//host/share", "NUL.txt", "COM¹.bin", "a/../b", "foo/", "foo.", "foo ", "a/\x00b", "α/文.txt", ".offlinebridge", "name\u202e.exe", "valid/empty", "A/ß.txt", "file:stream", "Ａ.txt"} {
		f.Add(s, s+"/x", int64(1))
	}
	f.Fuzz(func(t *testing.T, a, b string, n int64) {
		if len(a) > 4096 || len(b) > 4096 {
			t.Skip()
		}
		err := ValidatePath(a)
		if err == nil {
			if a == "" || !utf8.ValidString(a) || path.IsAbs(a) || path.Clean(a) != a || strings.ContainsAny(a, "\\:\x00") {
				t.Fatalf("unsafe path accepted: %q", a)
			}
			for _, part := range strings.Split(a, "/") {
				if part == "" || part == "." || part == ".." || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
					t.Fatalf("unsafe path component %q", part)
				}
			}
		}
		sum := sha256.Sum256([]byte("X"))
		hash := hex.EncodeToString(sum[:])
		if n == 0 {
			z := sha256.Sum256(nil)
			hash = hex.EncodeToString(z[:])
		}
		files := []File{{Path: a, Size: n, SHA256: hash}, {Path: b, Size: 1, SHA256: hex.EncodeToString(sum[:])}}
		checked, e := ValidateManifest(files)
		if e != nil {
			return
		}
		if len(checked) != 2 || checked[0] != files[0] || checked[1] != files[1] || ValidatePath(a) != nil || ValidatePath(b) != nil || n < 0 || n > MaxFileSize || n > MaxOfferSize-1 {
			t.Fatal("invalid accepted manifest")
		}
		ka, kb := foldKey(a), foldKey(b)
		if ka == kb || strings.HasPrefix(ka, kb+"/") || strings.HasPrefix(kb, ka+"/") {
			t.Fatalf("alias/prefix collision accepted: %q %q", a, b)
		}
		if again, e := ValidateManifest(checked); e != nil || len(again) != 2 || again[0] != checked[0] || again[1] != checked[1] {
			t.Fatal("non-idempotent validation")
		}
	})
}
