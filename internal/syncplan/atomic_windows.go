//go:build windows

package syncplan

import (
	"os"
	"syscall"
	"unsafe"
)

// Same-volume replacement with requested write-through. Directory fsync via an
// ordinary Go os.File is generally unsupported on Windows.
var moveFileExW = syscall.NewLazyDLL("kernel32.dll").NewProc("MoveFileExW")

func replaceCheckpoint(src, dst string) error {
	a, e := syscall.UTF16PtrFromString(src)
	if e != nil {
		return e
	}
	b, e := syscall.UTF16PtrFromString(dst)
	if e != nil {
		return e
	}
	const replaceExisting = 1
	const writeThrough = 8
	ok, _, e := moveFileExW.Call(uintptr(unsafe.Pointer(a)), uintptr(unsafe.Pointer(b)), replaceExisting|writeThrough)
	if ok == 0 {
		return e
	}
	return nil
}
func syncDirectory(_ string) error { return nil }

func syncDirHandle(_ *os.File) error { return nil }
