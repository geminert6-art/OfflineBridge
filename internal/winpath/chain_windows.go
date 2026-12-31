//go:build windows

// Package winpath validates user-selected Windows directories without treating
// a different spelling of an ordinary NTFS directory as a symbolic link.
package winpath

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var errAmbiguous = errors.New("choose an unambiguous absolute Windows drive path")

// CheckDirectoryChain verifies the drive root and every existing directory
// up to and including abs. A missing component returns an os.ErrNotExist
// compatible error. No directory data is listed or modified.
func CheckDirectoryChain(abs string) error {
	f, err := OpenDirectoryChain(abs)
	if err != nil {
		return err
	}
	return f.Close()
}

// AbsoluteLocalDirectory preserves normal relative CLI paths, but validates
// their original components before Win32 can clean away ambiguous names.
// The directory may not yet exist.
func AbsoluteLocalDirectory(raw string) (string, error) {
	p := filepath.FromSlash(raw)
	if p == "" {
		return "", errAmbiguous
	}
	if filepath.VolumeName(p) == "" && !strings.HasPrefix(p, `\`) {
		wd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		for strings.HasPrefix(p, `.\`) {
			p = p[2:]
		}
		if p == "." || p == "" {
			p = wd
		} else {
			// Join would erase ".." before the check.
			p = strings.TrimRight(wd, `\`) + `\` + p
		}
	}
	path, _, err := directoryParts(p)
	return path, err
}

func directoryParts(abs string) (string, []string, error) {
	path := filepath.FromSlash(abs)
	// An ordinary trailing separator means "directory", which this API
	// already requires. Do not trim dots or spaces in any component.
	for len(path) > 3 && strings.HasSuffix(path, `\`) {
		path = path[:len(path)-1]
	}
	vol := filepath.VolumeName(path)
	if len(vol) != 2 || vol[1] != ':' || !((vol[0] >= 'a' && vol[0] <= 'z') || (vol[0] >= 'A' && vol[0] <= 'Z')) ||
		!filepath.IsAbs(path) || filepath.Clean(path) != path {
		return "", nil, errAmbiguous
	}
	var parts []string
	if tail := path[3:]; tail != "" {
		parts = strings.Split(tail, `\`)
	}
	for _, part := range parts {
		// Do not let a Win32 trim, device name or alternate data stream
		// make a later path-based operation address a different entry.
		if part == "." || part == ".." || !filepath.IsLocal(part) || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") ||
			strings.ContainsAny(part, `<>:"|?*`) || strings.IndexFunc(part, func(r rune) bool { return r < 32 }) >= 0 {
			return "", nil, errAmbiguous
		}
	}
	return path, parts, nil
}

// OpenDirectoryChain performs the same verification and returns the checked
// final handle for identity and path comparisons. The caller must close it.
func OpenDirectoryChain(abs string) (*os.File, error) {
	path, parts, err := directoryParts(abs)
	if err != nil {
		return nil, err
	}
	root, err := windows.UTF16PtrFromString(path[:3])
	if err != nil {
		return nil, err
	}
	if windows.GetDriveType(root) == windows.DRIVE_REMOTE {
		return nil, errors.New("choose a local Windows directory, not a network drive")
	}
	const access = windows.FILE_READ_ATTRIBUTES | windows.FILE_TRAVERSE | windows.SYNCHRONIZE
	const share = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	h, err := windows.CreateFile(root, access, share, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	defer func() {
		if h != windows.InvalidHandle {
			windows.CloseHandle(h)
		}
	}()
	for i := 0; ; i++ {
		var info windows.ByHandleFileInformation
		if err := windows.GetFileInformationByHandle(h, &info); err != nil {
			return nil, err
		}
		if info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 || info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return nil, errors.New("folder may not traverse a symbolic link, junction, reparse point or non-directory")
		}
		if i == 0 {
			// A SUBST mapping can begin *inside* a directory tree, hiding
			// ancestors from this walk. Start only at a real volume root.
			n, err := directoryName(h)
			if err != nil {
				return nil, err
			}
			if strings.TrimRight(n, `\`) != filepath.VolumeName(n) {
				return nil, errors.New("choose a directory on its actual local volume, not a substituted drive")
			}
		}
		if i == len(parts) {
			f := os.NewFile(uintptr(h), abs)
			if f == nil {
				return nil, os.ErrInvalid
			}
			h = windows.InvalidHandle // ownership transferred to f
			return f, nil
		}
		// Only one component, relative to an already-checked handle. The
		// short (8.3) and long names both address the real entry. Opening
		// the reparse point itself rather than its target lets us reject
		// *every* reparse tag, including provider-specific tags.
		name, err := windows.NewNTUnicodeString(parts[i])
		if err != nil {
			return nil, err
		}
		oa := windows.OBJECT_ATTRIBUTES{RootDirectory: h, ObjectName: name, Attributes: windows.OBJ_CASE_INSENSITIVE}
		oa.Length = uint32(unsafe.Sizeof(oa))
		var child windows.Handle
		err = windows.NtCreateFile(&child, access, &oa, &windows.IO_STATUS_BLOCK{}, nil,
			windows.FILE_ATTRIBUTE_NORMAL, share, windows.FILE_OPEN,
			windows.FILE_OPEN_REPARSE_POINT|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0)
		if err != nil {
			if status, ok := err.(windows.NTStatus); ok {
				err = status.Errno()
			}
			return nil, &os.PathError{Op: "check directory", Path: parts[i], Err: err}
		}
		windows.CloseHandle(h)
		h = child
	}
}
