//go:build windows

package transfer

import (
	"golang.org/x/sys/windows"
	"os"
	"runtime"
)

func captureMoveNative(root *os.Root, leaf string, held *os.File, raw string) (bool, error) {
	d, e := root.Open(".")
	if e != nil {
		return false, e
	}
	defer d.Close()
	named, e := root.Lstat(leaf)
	if e != nil {
		return false, e
	}
	actual, e := held.Stat()
	if e != nil {
		return false, e
	}
	if linkLike(named) || !named.Mode().IsRegular() || !os.SameFile(named, actual) {
		return false, ErrUnsafe
	}
	h, _, e := reopen.Call(uintptr(held.Fd()), windows.DELETE|windows.FILE_READ_ATTRIBUTES|windows.SYNCHRONIZE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, windows.FILE_FLAG_OPEN_REPARSE_POINT)
	if h == uintptr(windows.InvalidHandle) {
		return false, e
	}
	defer windows.CloseHandle(windows.Handle(h))
	e2 := setRelativeName(windows.Handle(h), windows.Handle(d.Fd()), raw, windows.FileRenameInformation)
	runtime.KeepAlive(held)
	runtime.KeepAlive(d)
	return e2 == nil, e2
}
