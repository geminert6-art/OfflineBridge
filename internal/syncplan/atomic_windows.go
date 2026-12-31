//go:build windows

package syncplan

import (
	"errors"
	"os"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Same-volume replacement with requested write-through. Directory fsync via an
// ordinary Go os.File is generally unsupported on Windows.
var moveFileExW = syscall.NewLazyDLL("kernel32.dll").NewProc("MoveFileExW")

// An ordinary os.Open reader can prevent replacement of an open destination
// on Windows. Serialize just the local checkpoint file I/O (not encoding,
// validation or decoding), including different spellings of the same path.
// This does not replace the caller's per-share transaction coordination.
var checkpointIO sync.RWMutex

func lockCheckpointRead() func() {
	checkpointIO.RLock()
	return checkpointIO.RUnlock
}

func lockCheckpointWrite() func() {
	checkpointIO.Lock()
	return checkpointIO.Unlock
}

// Other processes (including antivirus scanners) can briefly deny access or
// share modes despite our local coordination. Bound the retry interval and
// return the final real error for a persistent denial; never delete the old
// checkpoint or switch to an in-place write as a fallback.
func retryCheckpointIO(op func() error) error {
	deadline := time.Now().Add(time.Second)
	delay := 10 * time.Millisecond
	for {
		err := op()
		if err == nil || !(errors.Is(err, windows.ERROR_ACCESS_DENIED) || errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_LOCK_VIOLATION)) {
			return err
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return err
		}
		time.Sleep(min(delay, remaining))
		delay = min(2*delay, 100*time.Millisecond)
	}
}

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
