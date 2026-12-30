//go:build windows

package syncplan

import (
	"io/fs"
	"syscall"
)

// Reject every FILE_ATTRIBUTE_REPARSE_POINT, including junctions and provider
// placeholders, not just paths whose ModeSymlink bit is set.
func isReparse(st fs.FileInfo) bool {
	s, ok := st.Sys().(*syscall.Win32FileAttributeData)
	return !ok || s.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0
}
