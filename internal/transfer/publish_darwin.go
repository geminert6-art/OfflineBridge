//go:build darwin

package transfer

import (
	"os"
	"runtime"

	"golang.org/x/sys/unix"
)

// Apple provides atomic no-replace rename between held directory handles.
// Refuse unsupported providers/volumes; never fall back to ordinary rename
// or removal of an occupied destination. The caller verifies final identity.
func moveAppleNoReplace(src *os.Root, leaf string, held *os.File, dst *os.Root, base string) error {
	s, e := src.Open(".")
	if e != nil {
		return e
	}
	defer s.Close()
	d, e := dst.Open(".")
	if e != nil {
		return e
	}
	defer d.Close()
	i, e := src.Lstat(leaf)
	if e != nil {
		return e
	}
	prev, e := held.Stat()
	if e != nil {
		return e
	}
	if linkLike(i) || !i.Mode().IsRegular() || !os.SameFile(i, prev) {
		return ErrUnsafe
	}
	e = unix.RenameatxNp(int(s.Fd()), leaf, int(d.Fd()), base, unix.RENAME_EXCL)
	runtime.KeepAlive(held)
	return e
}
func publishNative(stage *os.Root, part string, source *os.File, parent *os.Root, base string) error {
	return moveAppleNoReplace(stage, part, source, parent, base)
}
func captureMoveNative(root *os.Root, leaf string, held *os.File, raw string) (bool, error) {
	e := moveAppleNoReplace(root, leaf, held, root, raw)
	return e == nil, e
}
