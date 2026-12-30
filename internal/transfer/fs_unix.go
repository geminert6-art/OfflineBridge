//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly

package transfer

import (
	"fmt"
	"os"
	"syscall"
)

func lockFile(f *os.File) error    { return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) }
func linkLike(fi os.FileInfo) bool { return fi.Mode()&os.ModeSymlink != 0 }
func linkCount(f *os.File) (uint64, error) {
	var st syscall.Stat_t
	e := syscall.Fstat(int(f.Fd()), &st)
	return uint64(st.Nlink), e
}
func spaceAt(name string) (uint64, error) {
	var st syscall.Statfs_t
	e := syscall.Statfs(name, &st)
	return uint64(st.Bavail) * uint64(st.Bsize), e
}
func syncDir(r *os.Root) error {
	f, e := r.Open(".")
	if e != nil {
		return e
	}
	defer f.Close()
	return f.Sync()
}

// Stable within a mounted filesystem. Used to recover a committed no-replace
// move after a process interruption without guessing a pathname's owner.
func objectKey(f *os.File) (volume, id string, err error) {
	var st syscall.Stat_t
	if err = syscall.Fstat(int(f.Fd()), &st); err != nil {
		return "", "", err
	}
	return fmt.Sprintf("%x", uint64(st.Dev)), fmt.Sprintf("%x:%x", uint64(st.Dev), uint64(st.Ino)), nil
}
