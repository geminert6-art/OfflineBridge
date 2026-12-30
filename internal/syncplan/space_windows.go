//go:build windows

package syncplan

import (
	"os"
	"syscall"
	"unsafe"
)

var diskFreeBytesProc = syscall.NewLazyDLL("kernel32.dll").NewProc("GetDiskFreeSpaceExW")

func freeBytes(r *os.Root) (uint64, bool) {
	p, e := syscall.UTF16PtrFromString(r.Name())
	if e != nil {
		return 0, false
	}
	var avail uint64
	ok, _, _ := diskFreeBytesProc.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&avail)), 0, 0)
	return avail, ok != 0
}
