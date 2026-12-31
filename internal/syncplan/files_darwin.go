//go:build darwin

package syncplan

import (
	"fmt"
	"io/fs"
	"os"
	"runtime"
	"syscall"

	"golang.org/x/sys/unix"
)

// Bind a persistent grant to its volume, inode and birth time, not its
// path or ctime (ctime can change merely because directory contents changed).
func directoryID(f *os.File) (string, error) {
	var st unix.Stat_t
	err := unix.Fstat(int(f.Fd()), &st)
	runtime.KeepAlive(f)
	if err != nil {
		return "", err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Ino == 0 {
		return "", ErrGrantReplaced
	}
	return fmt.Sprintf("darwin-v1:%x:%x:%x:%x:%x", uint32(st.Dev), st.Ino, st.Btim.Sec, st.Btim.Nsec, st.Gen), nil
}
func openLeaf(_ *os.Root, parent *os.File, leaf string) (*os.File, error) {
	fd, err := unix.Openat(int(parent.Fd()), leaf, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	runtime.KeepAlive(parent)
	if err != nil {
		return nil, &os.PathError{Op: "open file for snapshot", Path: leaf, Err: err}
	}
	return os.NewFile(uintptr(fd), leaf), nil
}
func metadataIdentity(_ *os.Root, _ *os.File, _ string, info fs.FileInfo) ([5]uint64, error) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Ino == 0 {
		return [5]uint64{}, ErrMetadataHintUnavailable
	}
	return [5]uint64{uint64(uint32(st.Dev)), st.Ino, uint64(st.Ctimespec.Sec), uint64(st.Ctimespec.Nsec), 1}, nil
}

// Advisory local storage preflight before copying or preserving old bytes.
// Never disclose a device's exact free capacity on the network.
func freeBytes(r *os.Root) (uint64, bool) {
	f, e := r.Open(".")
	if e != nil {
		return 0, false
	}
	defer f.Close()
	var s unix.Statfs_t
	if e = unix.Fstatfs(int(f.Fd()), &s); e != nil || s.Bsize == 0 {
		return 0, false
	}
	size, blocks := uint64(s.Bsize), uint64(s.Bavail)
	if blocks > ^uint64(0)/size {
		return ^uint64(0), true
	}
	return blocks * size, true
}
