package transfer

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := io.ReadFull(rand.Reader, b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func stageName(id string) string { return ".offlinebridge-partials-" + id }
func partName(index int) string  { return fmt.Sprintf("%04d.part", index) }

// Inspect before, open relative to the held parent, then compare identities.
// os.Root is the actual escape barrier, not a string prefix test.
func childDir(parent *os.Root, component string, create bool) (*os.Root, error) {
	info, err := parent.Lstat(component)
	if create && errors.Is(err, fs.ErrNotExist) {
		if e := parent.Mkdir(component, 0700); e != nil && !errors.Is(e, fs.ErrExist) {
			return nil, e
		}
		if e := syncDir(parent); e != nil {
			return nil, e
		}
		info, err = parent.Lstat(component)
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || linkLike(info) {
		return nil, fmt.Errorf("%w: linked or non-directory component", ErrUnsafe)
	}
	next, err := parent.OpenRoot(component)
	if err != nil {
		return nil, err
	}
	opened, err := next.Stat(".")
	if err != nil || !opened.IsDir() || !os.SameFile(info, opened) {
		next.Close()
		return nil, fmt.Errorf("%w: directory changed", ErrUnsafe)
	}
	return next, nil
}

func openSubdir(r *os.Root, rel string, create bool) (*os.Root, error) {
	cur, err := r.OpenRoot(".")
	if err != nil {
		return nil, err
	}
	if rel == "." || rel == "" {
		return cur, nil
	}
	for _, c := range strings.Split(rel, "/") {
		n, e := childDir(cur, c, create)
		cur.Close()
		if e != nil {
			return nil, e
		}
		cur = n
	}
	return cur, nil
}

func overlap(a, b string) bool {
	isBelow := func(parent, child string) bool {
		rel, e := filepath.Rel(parent, child)
		return e == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
	}
	return isBelow(a, b) || isBelow(b, a)
}

func writeSmall(r *os.Root, name string, p []byte) error {
	f, e := r.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	if _, e = f.Write(p); e == nil {
		e = f.Sync()
	}
	if ce := f.Close(); e == nil {
		e = ce
	}
	if e != nil {
		_ = r.Remove(name)
	}
	return e
}

// Open the currently named regular file without creating/truncating it, then
// check that the opened object is the one inspected. Staging writers also
// reject hard-linked files, so a planted link cannot modify a different file.
func regular(r *os.Root, name string, flags int, singleLink bool) (*os.File, error) {
	info, e := r.Lstat(name)
	if e != nil {
		return nil, e
	}
	if !info.Mode().IsRegular() || linkLike(info) {
		return nil, fmt.Errorf("%w: expected ordinary file", ErrUnsafe)
	}
	f, e := r.OpenFile(name, flags, 0)
	if e != nil {
		return nil, e
	}
	actual, e := f.Stat()
	if e != nil || !actual.Mode().IsRegular() || !os.SameFile(info, actual) {
		f.Close()
		return nil, fmt.Errorf("%w: staging object changed", ErrUnsafe)
	}
	if singleLink {
		n, e := linkCount(f)
		if e != nil || n != 1 {
			f.Close()
			return nil, fmt.Errorf("%w: staging file has extra links", ErrUnsafe)
		}
	}
	return f, nil
}

func ownedStage(root *os.Root, id, marker string) (*os.Root, error) {
	s, e := childDir(root, stageName(id), false)
	if e != nil {
		return nil, e
	}
	f, e := regular(s, "owner", os.O_RDONLY, true)
	if e != nil {
		s.Close()
		return nil, e
	}
	b, e := io.ReadAll(io.LimitReader(f, 65))
	f.Close()
	if e != nil || subtle.ConstantTimeCompare(b, []byte(marker)) != 1 {
		s.Close()
		return nil, fmt.Errorf("%w: destination ownership marker changed", ErrUnsafe)
	}
	return s, nil
}
