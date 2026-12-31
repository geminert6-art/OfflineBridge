//go:build windows

package winpath

import (
	"errors"
	"os"
	"runtime"

	"golang.org/x/sys/windows"
)

// DirectoryName returns the normalized long path of an opened local
// directory in the volume-GUID namespace, independent of the drive letter.
func DirectoryName(f *os.File) (string, error) {
	name, err := directoryName(windows.Handle(f.Fd()))
	runtime.KeepAlive(f)
	return name, err
}

func directoryName(h windows.Handle) (string, error) {
	// FILE_NAME_NORMALIZED (0) | VOLUME_NAME_GUID (1); network shares have
	// no local volume GUID. A too-small buffer result includes the NUL.
	const volumeNameGUID = 1
	buf := make([]uint16, windows.MAX_PATH)
	for {
		n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), volumeNameGUID)
		if err != nil {
			return "", err
		}
		if n == 0 || n > 32768 {
			return "", errors.New("invalid normalized directory path")
		}
		if n < uint32(len(buf)) {
			return windows.UTF16ToString(buf[:n]), nil
		}
		buf = make([]uint16, n+1)
	}
}
