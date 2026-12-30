//go:build linux

package syncplan

import (
	"fmt"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

func directoryID(f *os.File) (string, error) {
	var st syscall.Stat_t
	if e := syscall.Fstat(int(f.Fd()), &st); e != nil {
		return "", e
	}
	if st.Ino == 0 {
		return "", ErrGrantReplaced
	}
	// Birth time supplements the inode on filesystems which provide it. Unlike
	// directory ctime/mtime it stays stable when children change, and distinguishes
	// a newly created directory if the kernel reuses the old directory's inode.
	// Older Android kernels may not allow statx/AT_EMPTY_PATH. On those systems
	// retain the verified device/inode scheme and never trust a path alone.
	var sx unix.Statx_t
	if e := unix.Statx(int(f.Fd()), "", unix.AT_EMPTY_PATH|unix.AT_SYMLINK_NOFOLLOW, unix.STATX_BTIME|unix.STATX_INO, &sx); e == nil && sx.Mask&unix.STATX_BTIME != 0 && sx.Ino == uint64(st.Ino) && (sx.Btime.Sec != 0 || sx.Btime.Nsec != 0) {
		return fmt.Sprintf("unix-v2:%x:%x:%x:%x", uint64(st.Dev), uint64(st.Ino), sx.Btime.Sec, sx.Btime.Nsec), nil
	}
	return fmt.Sprintf("unix-v1:%x:%x", uint64(st.Dev), uint64(st.Ino)), nil
}
