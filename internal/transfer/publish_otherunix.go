//go:build darwin || freebsd || netbsd || openbsd || dragonfly

package transfer

import (
	"golang.org/x/sys/unix"
	"os"
)

func publishNative(stage *os.Root, part string, source *os.File, parent *os.Root, base string) error {
	s, e := stage.Open(".")
	if e != nil {
		return e
	}
	defer s.Close()
	d, e := parent.Open(".")
	if e != nil {
		return e
	}
	defer d.Close()
	fi, e := stage.Lstat(part)
	if e != nil {
		return e
	}
	si, e := source.Stat()
	if e != nil {
		return e
	}
	if linkLike(fi) || !fi.Mode().IsRegular() || !os.SameFile(fi, si) {
		return ErrUnsafe
	}
	return unix.Linkat(int(s.Fd()), part, int(d.Fd()), base, 0)
}
