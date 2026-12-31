//go:build windows

package transfer

import (
	"errors"
	"os"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// FILE_LINK_INFORMATION and FILE_RENAME_INFORMATION share the classic
// no-replace layout for ordinary leaf names. The root is an open directory
// HANDLE, never an ambient process path.
type relativeNTName struct {
	ReplaceIfExists byte
	Directory       windows.Handle
	Bytes           uint32
	Name            [windows.MAX_PATH]uint16
}

func setRelativeName(source windows.Handle, parent windows.Handle, name string, class uint32) error {
	wide, err := windows.UTF16FromString(name)
	if err != nil {
		return err
	}
	if len(wide) <= 1 || len(wide) > 256 {
		return ErrInvalid
	}
	var info relativeNTName
	info.Directory = parent
	info.Bytes = uint32((len(wide) - 1) * 2)
	copy(info.Name[:], wide)
	var ios windows.IO_STATUS_BLOCK
	// The NT call takes a *buffer* length separately from FileNameLength.
	// A single WCHAR fits before the end of the padded native header; using
	// just its offset + 2 is therefore too short on both 32- and 64-bit NT.
	// As in Go's windows.Linkat/Renameat, pass the full zeroed structure;
	// Bytes still describes just the UTF-16 filename, excluding its NUL.
	err = windows.NtSetInformationFile(source, &ios, (*byte)(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), class)
	if status, ok := err.(windows.NTStatus); ok {
		return status.Errno()
	}
	return err
}

var reopen = windows.NewLazySystemDLL("kernel32.dll").NewProc("ReOpenFile")

func publishNative(_ *os.Root, _ string, source *os.File, parent *os.Root, base string) error {
	d, err := parent.Open(".")
	if err != nil {
		return err
	}
	defer d.Close()
	sh := windows.Handle(source.Fd())
	dh := windows.Handle(d.Fd())
	// 11 is classic FileLinkInformation; 72 is the newer EX flags layout.
	err = setRelativeName(sh, dh, base, 11)
	runtime.KeepAlive(source)
	runtime.KeepAlive(d)
	if err == nil || errors.Is(err, os.ErrExist) {
		return err
	}
	// Acquire DELETE on the exact hashed object. A supported no-replace move
	// permits FAT/exFAT destinations without ever replacing a user file.
	h, _, e := reopen.Call(uintptr(sh), windows.DELETE|windows.FILE_READ_ATTRIBUTES|windows.SYNCHRONIZE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		windows.FILE_FLAG_OPEN_REPARSE_POINT)
	if h == uintptr(windows.InvalidHandle) {
		return e
	}
	defer windows.CloseHandle(windows.Handle(h))
	err = setRelativeName(windows.Handle(h), dh, base, windows.FileRenameInformation)
	runtime.KeepAlive(source)
	runtime.KeepAlive(d)
	return err
}
