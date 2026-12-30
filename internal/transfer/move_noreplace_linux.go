//go:build linux

package transfer

import (
	"golang.org/x/sys/unix"
	"os"
	"runtime"
)

func captureMoveNative(root *os.Root, leaf string, held *os.File, raw string) (bool, error) {
	d, e := root.Open(".")
	if e != nil {
		return false, e
	}
	defer d.Close()
	info, e := root.Lstat(leaf)
	if e != nil {
		return false, e
	}
	prior, e := held.Stat()
	if e != nil {
		return false, e
	}
	if linkLike(info) || !info.Mode().IsRegular() || !os.SameFile(info, prior) {
		return false, ErrUnsafe
	}
	fd := int(d.Fd())
	e = unix.Renameat2(fd, leaf, fd, raw, unix.RENAME_NOREPLACE)
	runtime.KeepAlive(held)
	runtime.KeepAlive(d)
	return e == nil, e
}
