//go:build windows

package app

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"

	"golang.org/x/sys/windows"

	"offlinebridge/internal/winpath"
)

func validateSelectedRoot(root, selected string) error {
	// Validate the original spelling before Win32 cleans ambiguous names.
	// Each actual directory component is opened relative to a checked handle.
	bound, err := winpath.OpenDirectoryChain(filepath.FromSlash(selected))
	if err != nil {
		return err
	}
	defer bound.Close()

	// Re-open the exact path the caller will store through the *same*
	// no-follow walk, then compare pinned objects. Never perform even Lstat
	// on an unchecked UNC/device path: it could make a network request.
	current, err := winpath.OpenDirectoryChain(root)
	if err != nil {
		return err
	}
	defer current.Close()
	if !sameDirectoryObject(directoryObject(bound), directoryObject(current)) {
		return errors.New("selected folder changed during validation")
	}
	return nil
}

func directoryObject(f *os.File) *windows.ByHandleFileInformation {
	var info windows.ByHandleFileInformation
	err := windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info)
	runtime.KeepAlive(f)
	if err != nil || info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 ||
		info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 ||
		info.FileIndexHigh == 0 && info.FileIndexLow == 0 {
		return nil
	}
	return &info
}

func sameDirectoryObject(a, b *windows.ByHandleFileInformation) bool {
	return a != nil && b != nil && a.VolumeSerialNumber == b.VolumeSerialNumber &&
		a.FileIndexHigh == b.FileIndexHigh && a.FileIndexLow == b.FileIndexLow && a.CreationTime == b.CreationTime
}

// Compare selections, configured application data and legacy persisted paths
// in one namespace. The kernel's normalized long name with a volume GUID has
// neither an 8.3 alias nor a drive-letter dependency. Never compare the
// original strings as a fallback if the filesystem cannot identify a path.
func directoryComparisonName(path string) (string, error) {
	f, err := winpath.OpenDirectoryChain(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return winpath.DirectoryName(f)
}

// The one exception inside private state is the explicitly configured Inbox.
// Compare the *opened objects*, not case-folded names: NTFS directories can
// be case sensitive. Uncertain identity must never grant this exception.
func sameApprovedRoot(a, b string) bool {
	x, err := winpath.OpenDirectoryChain(a)
	if err != nil {
		return false
	}
	defer x.Close()
	y, err := winpath.OpenDirectoryChain(b)
	if err != nil {
		return false
	}
	defer y.Close()
	xName, err := winpath.DirectoryName(x)
	if err != nil {
		return false
	}
	yName, err := winpath.DirectoryName(y)
	if err != nil || xName != yName {
		return false
	}
	return sameDirectoryObject(directoryObject(x), directoryObject(y))
}
