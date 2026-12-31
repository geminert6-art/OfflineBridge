//go:build linux && !android

package mobile

import (
	"golang.org/x/sys/unix"
	"os"
)

// Linux validation harness for the same native no-replace contract.
func moveAppleExclusive(from *os.File, src string, to *os.File, dst string) error {
	return unix.Renameat2(int(from.Fd()), src, int(to.Fd()), dst, unix.RENAME_NOREPLACE)
}
