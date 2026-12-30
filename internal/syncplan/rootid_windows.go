//go:build windows

package syncplan

import (
	"fmt"
	"os"
	"syscall"
)

func directoryID(f *os.File) (string, error) {
	var st syscall.ByHandleFileInformation
	if e := syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &st); e != nil {
		return "", e
	}
	if st.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return "", ErrSpecialFile
	}
	if st.FileIndexLow == 0 && st.FileIndexHigh == 0 {
		return "", ErrGrantReplaced
	}
	return fmt.Sprintf("win-v2:%08x:%08x%08x:%08x%08x", st.VolumeSerialNumber, st.FileIndexHigh, st.FileIndexLow, st.CreationTime.HighDateTime, st.CreationTime.LowDateTime), nil
}
