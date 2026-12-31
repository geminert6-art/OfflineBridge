//go:build windows

package syncplan

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestWindowsConcurrentCheckpointReadersWriters(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	a, b := variant("a"), variant("b")
	if err := SaveCheckpoint(p, a); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	const writers, readers = 3, 4
	var wg sync.WaitGroup
	failures := make(chan error, writers+readers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < 20; j++ {
				s := a
				if (i+j)%2 != 0 {
					s = b
				}
				if err := SaveCheckpoint(p, s); err != nil {
					failures <- fmt.Errorf("writer %d: %w", i, err)
					return
				}
			}
		}()
	}
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < 60; j++ {
				s, err := LoadCheckpoint(p)
				if err != nil {
					failures <- fmt.Errorf("reader %d: %w", i, err)
					return
				}
				if !reflect.DeepEqual(s, a) && !reflect.DeepEqual(s, b) {
					failures <- fmt.Errorf("reader %d: missing or torn checkpoint", i)
					return
				}
			}
		}()
	}
	close(start)
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Error(err)
	}
}

// Hold a handle that explicitly denies delete-sharing, just like a concurrent
// non-cooperating reader. Ordinary checkpoint readers use the local gate.
func openCheckpointWithoutDeleteShare(t *testing.T, p string) *os.File {
	t.Helper()
	name, err := windows.UTF16PtrFromString(p)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING,
		windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	f := os.NewFile(uintptr(h), p)
	t.Cleanup(func() { f.Close() })
	return f
}

func TestWindowsCheckpointHeldReaderDoesNotLoseOldSnapshot(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	a, b := variant("a"), variant("b")
	if err := SaveCheckpoint(p, a); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	held := openCheckpointWithoutDeleteShare(t, p)
	// If this external reader never releases its handle, publication must fail
	// in bounded time, keeping the old checkpoint entirely unchanged.
	started := time.Now()
	err = SaveCheckpoint(p, b)
	if err == nil || !(errors.Is(err, windows.ERROR_ACCESS_DENIED) || errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_LOCK_VIOLATION)) {
		t.Fatalf("expected a real native sharing error, got %v", err)
	}
	if elapsed := time.Since(started); elapsed > 10*time.Second {
		t.Fatalf("held reader blocked checkpoint save too long: %v", elapsed)
	}
	stillHeld, err := io.ReadAll(held)
	if err != nil || !bytes.Equal(stillHeld, original) {
		t.Fatalf("failed save altered open snapshot: %v", err)
	}
	if got, err := os.ReadFile(p); err != nil || !bytes.Equal(got, original) {
		t.Fatalf("failed save altered named snapshot: %v", err)
	}
	if temps, err := filepath.Glob(filepath.Join(filepath.Dir(p), ".offlinebridge-baseline-*.tmp")); err != nil || len(temps) != 0 {
		t.Fatalf("abandoned staging files: %v (%v)", temps, err)
	}
	// A short-lived denial must be retried. Release the same external handle
	// while an independent writer is preparing or retrying the atomic move.
	released := make(chan error, 1)
	go func() {
		time.Sleep(80 * time.Millisecond)
		released <- held.Close()
	}()
	saveErr := SaveCheckpoint(p, b)
	if err := <-released; err != nil {
		t.Fatal(err)
	}
	if saveErr != nil {
		t.Fatalf("transient denied replacement: %v", saveErr)
	}
	if got, err := LoadCheckpoint(p); err != nil || !reflect.DeepEqual(got, b) {
		t.Fatalf("replacement after reader closed is not whole: %v", err)
	}
}
