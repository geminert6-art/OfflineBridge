//go:build windows

package transfer

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

var kernel = syscall.NewLazyDLL("kernel32.dll")
var procLock = kernel.NewProc("LockFileEx")
var procSpace = kernel.NewProc("GetDiskFreeSpaceExW")

func lockFile(f *os.File) error {
	var ov syscall.Overlapped
	ok, _, e := procLock.Call(f.Fd(), 3, 0, 1, 0, uintptr(unsafe.Pointer(&ov)))
	if ok == 0 {
		return e
	}
	return nil
}
func linkLike(fi os.FileInfo) bool {
	if fi.Mode()&os.ModeSymlink != 0 {
		return true
	}
	if d, ok := fi.Sys().(*syscall.Win32FileAttributeData); ok {
		return d.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0
	}
	return false
}
func linkCount(f *os.File) (uint64, error) {
	var st syscall.ByHandleFileInformation
	e := syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &st)
	return uint64(st.NumberOfLinks), e
}
func spaceAt(name string) (uint64, error) {
	p, e := syscall.UTF16PtrFromString(name)
	if e != nil {
		return 0, e
	}
	var available uint64
	ok, _, e := procSpace.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&available)), 0, 0)
	if ok == 0 {
		return 0, e
	}
	return available, nil
}

// Windows does not provide portable directory fsync. Payload and metadata
// files are flushed. Power-loss durability still depends on the filesystem.
func syncDir(_ *os.Root) error { return nil }

func objectKey(f *os.File) (volume, id string, err error) {
	var st syscall.ByHandleFileInformation
	if err = syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &st); err != nil {
		return "", "", err
	}
	volume = fmt.Sprintf("%x", st.VolumeSerialNumber)
	if st.FileIndexHigh == 0 && st.FileIndexLow == 0 {
		return volume, "", nil
	}
	return volume, fmt.Sprintf("%x:%x:%x", st.VolumeSerialNumber, st.FileIndexHigh, st.FileIndexLow), nil
}
