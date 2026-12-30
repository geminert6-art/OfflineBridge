//go:build linux

package syncplan

import (
	"os"
	"syscall"
)

// dirFile is an already pinned directory. O_NOFOLLOW checks the actual final
// entry atomically, and O_NONBLOCK prevents a swap to a FIFO from blocking.
func openLeaf(_ *os.Root, dirFile *os.File, name string) (*os.File, error) {
	fd, e := syscall.Openat(int(dirFile.Fd()), name, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC|syscall.O_NONBLOCK, 0)
	if e != nil {
		return nil, &os.PathError{Op: "open file for snapshot", Path: name, Err: e}
	}
	return os.NewFile(uintptr(fd), name), nil
}
