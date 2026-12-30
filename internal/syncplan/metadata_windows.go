//go:build windows

package syncplan

import (
	"io/fs"
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func metadataIdentity(parent *os.Root, dir *os.File, name string, st fs.FileInfo) ([5]uint64, error) {
	var result [5]uint64
	var f *os.File
	var e error
	if safeDirInfo(st) {
		r, er := openSub(parent, name, st)
		if er != nil {
			return result, er
		}
		f, e = r.Open(".")
		r.Close()
	} else {
		f, e = openRegular(parent, dir, name, st)
	}
	if e != nil {
		return result, e
	}
	defer f.Close()
	var info syscall.ByHandleFileInformation
	if e = syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &info); e != nil {
		return result, e
	}
	if info.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0 || info.FileIndexHigh == 0 && info.FileIndexLow == 0 {
		return result, ErrMetadataHintUnavailable
	}
	result[0] = uint64(info.VolumeSerialNumber)
	result[1] = uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow)
	result[2] = uint64(info.CreationTime.HighDateTime)<<32 | uint64(info.CreationTime.LowDateTime)
	// FILE_BASIC_INFO includes change time, unlike the public Go FileInfo.
	// Zero/unsupported: still use stable volume/index, creation and mtime;
	// no hint can postpone a scheduled full scrub indefinitely.
	var basic struct {
		Creation, Access, Write, Change int64
		Attributes, Padding             uint32
	}
	if e = windows.GetFileInformationByHandleEx(windows.Handle(f.Fd()), windows.FileBasicInfo, (*byte)(unsafe.Pointer(&basic)), uint32(unsafe.Sizeof(basic))); e == nil {
		result[3] = uint64(basic.Change)
		result[4] = 1
	}
	return result, nil
}
