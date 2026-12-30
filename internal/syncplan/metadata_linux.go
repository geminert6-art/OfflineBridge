//go:build linux

package syncplan

import (
	"io/fs"
	"os"
	"syscall"
)

// Capturing ctime in addition to mtime catches normal Unix rewrites that
// restore user-controllable mtime. Network/removable volumes can still have
// coarse metadata; the periodic full scrub is always required.
func metadataIdentity(_ *os.Root, _ *os.File, _ string, info fs.FileInfo) ([5]uint64, error) {
	var result [5]uint64
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Ino == 0 {
		return result, ErrMetadataHintUnavailable
	}
	result = [5]uint64{uint64(st.Dev), uint64(st.Ino), uint64(st.Ctim.Sec), uint64(st.Ctim.Nsec), 1}
	return result, nil
}
