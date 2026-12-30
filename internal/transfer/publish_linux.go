//go:build linux

package transfer

import (
	"errors"
	"fmt"
	"os"
	"runtime"

	"golang.org/x/sys/unix"
)

// Use the verified open file, not a stage path reconstructed from the user's
// destination. This also pins the destination parent if the tree is renamed.
func publishNative(stage *os.Root, part string, source *os.File, parent *os.Root, base string) error {
	d, err := parent.Open(".")
	if err != nil {
		return err
	}
	defer d.Close()
	dfd := int(d.Fd())
	err = unix.Linkat(unix.AT_FDCWD, fmt.Sprintf("/proc/self/fd/%d", source.Fd()), dfd, base, unix.AT_SYMLINK_FOLLOW)
	runtime.KeepAlive(source)
	if err == nil || errors.Is(err, os.ErrExist) {
		return err
	}
	// Some Android policies or systems hide procfs; stage is app-private,
	// pinned and opened relative to the verified approved root.
	s, err2 := stage.Open(".")
	if err2 != nil {
		return err2
	}
	defer s.Close()
	sfd := int(s.Fd())
	fi, err2 := stage.Lstat(part)
	if err2 != nil {
		return err2
	}
	si, err2 := source.Stat()
	if err2 != nil {
		return err2
	}
	if linkLike(fi) || !fi.Mode().IsRegular() || !os.SameFile(fi, si) {
		return ErrUnsafe
	}
	err = unix.Linkat(sfd, part, dfd, base, 0)
	if err == nil || errors.Is(err, os.ErrExist) {
		return err
	}
	// FAT-like filesystems can lack hardlinks but support no-replace rename.
	// An ordinary replacing rename is never an acceptable fallback.
	return unix.Renameat2(sfd, part, dfd, base, unix.RENAME_NOREPLACE)
}
