//go:build darwin

package mobile

import (
	"golang.org/x/sys/unix"
	"os"
)

// Darwin, including iOS: the kernel rejects any occupied destination.
func moveAppleExclusive(from *os.File, src string, to *os.File, dst string) error {
	return unix.RenameatxNp(int(from.Fd()), src, int(to.Fd()), dst, unix.RENAME_EXCL)
}
