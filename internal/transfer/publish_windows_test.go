//go:build windows

package transfer

import (
	"errors"
	"os"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func windowsTestRoot(t *testing.T) *os.Root {
	t.Helper()
	r, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

func expectWindowsFile(t *testing.T, r *os.Root, name, want string) {
	t.Helper()
	got, err := r.ReadFile(name)
	if err != nil || string(got) != want {
		t.Fatalf("read %q: got %q, error %v; want %q", name, got, err, want)
	}
}

// Test the classic classes separately: a successful rename fallback must not
// hide a malformed link request on NTFS, or vice versa on the rename path.
func TestWindowsNativeClassesShortLeaf(t *testing.T) {
	for _, tc := range []struct {
		name  string
		class uint32
	}{{"link", 11}, {"rename", windows.FileRenameInformation}} {
		t.Run(tc.name, func(t *testing.T) {
			r := windowsTestRoot(t)
			if err := r.WriteFile("source", []byte("verified"), 0600); err != nil {
				t.Fatal(err)
			}
			f, err := r.Open("source")
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			d, err := r.Open(".")
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			if tc.class == 11 {
				var flags uint32
				if err := windows.GetVolumeInformationByHandle(windows.Handle(f.Fd()), nil, 0, nil, nil, &flags, nil, 0); err != nil {
					t.Fatal(err)
				}
				if flags&windows.FILE_SUPPORTS_HARD_LINKS == 0 {
					t.Skip("test volume does not support hard links")
				}
			}
			h, _, reopenErr := reopen.Call(f.Fd(), windows.DELETE|windows.FILE_WRITE_ATTRIBUTES|windows.FILE_READ_ATTRIBUTES|windows.SYNCHRONIZE,
				windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, windows.FILE_FLAG_OPEN_REPARSE_POINT)
			if h == uintptr(windows.InvalidHandle) {
				t.Fatal(reopenErr)
			}
			defer windows.CloseHandle(windows.Handle(h))
			publish := func() error {
				return setRelativeName(windows.Handle(h), windows.Handle(d.Fd()), "x", tc.class)
			}
			if err := r.WriteFile("x", []byte("occupied"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := publish(); !errors.Is(err, os.ErrExist) {
				t.Fatalf("occupied: %v", err)
			}
			expectWindowsFile(t, r, "x", "occupied")
			expectWindowsFile(t, r, "source", "verified")
			if err := r.Remove("x"); err != nil {
				t.Fatal(err)
			}
			if err := publish(); err != nil {
				t.Fatalf("vacant: %v", err)
			}
			expectWindowsFile(t, r, "x", "verified")
			if tc.class == 11 {
				expectWindowsFile(t, r, "source", "verified")
			} else if _, err := r.Lstat("source"); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("rename did not consume original name: %v", err)
			}
		})
	}
}

func TestWindowsPublishNoReplaceLeafLengths(t *testing.T) {
	for _, tc := range []struct{ label, leaf string }{
		{"one-ascii", "x"}, {"one-bmp", "旅"}, {"surrogate-pair", "🌉"},
		{"mixed", "a🌉旅"}, {"long", strings.Repeat("a", 240)},
	} {
		t.Run(tc.label, func(t *testing.T) {
			stage, dest := windowsTestRoot(t), windowsTestRoot(t)
			const part = ".offlinebridge-new-0123456789abcdef0123456789abcdef"
			if err := stage.WriteFile(part, []byte("verified"), 0600); err != nil {
				t.Fatal(err)
			}
			source, err := stage.Open(part)
			if err != nil {
				t.Fatal(err)
			}
			defer source.Close()
			if err := dest.WriteFile(tc.leaf, []byte("occupied"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := PublishNoReplace(stage, part, source, dest, tc.leaf); !errors.Is(err, os.ErrExist) {
				t.Fatalf("publish to occupied %q: %v", tc.leaf, err)
			}
			expectWindowsFile(t, dest, tc.leaf, "occupied")
			expectWindowsFile(t, stage, part, "verified")
			if err := dest.Remove(tc.leaf); err != nil {
				t.Fatal(err)
			}
			if err := PublishNoReplace(stage, part, source, dest, tc.leaf); err != nil {
				t.Fatalf("publish to vacant %q: %v", tc.leaf, err)
			}
			expectWindowsFile(t, dest, tc.leaf, "verified")
		})
	}
}

func TestWindowsCaptureAndRestoreOneCharacterLeaf(t *testing.T) {
	r := windowsTestRoot(t)
	const live = "x"
	const capture = ".offlinebridge-capture-0123456789abcdef0123456789abcdef"
	if err := r.WriteFile(live, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	source, err := r.Open(live)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	if err := r.WriteFile(capture, []byte("prior capture"), 0600); err != nil {
		t.Fatal(err)
	}
	if moved, err := CaptureNoReplace(r, live, source, capture); moved || !errors.Is(err, os.ErrExist) {
		t.Fatalf("capture to occupied name: moved %t, error %v", moved, err)
	}
	expectWindowsFile(t, r, live, "original")
	expectWindowsFile(t, r, capture, "prior capture")
	if err := r.Remove(capture); err != nil {
		t.Fatal(err)
	}
	if moved, err := CaptureNoReplace(r, live, source, capture); !moved || err != nil {
		t.Fatalf("capture to vacant name: moved %t, error %v", moved, err)
	}
	if _, err := r.Lstat(live); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("live name still present or inaccessible: %v", err)
	}
	// A new occupant must survive recovery, and the captured file must remain
	// available for another attempt, even after the original name was reused.
	if err := r.WriteFile(live, []byte("later edit"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := PublishNoReplace(r, capture, source, r, live); !errors.Is(err, os.ErrExist) {
		t.Fatalf("restore to occupied name: %v", err)
	}
	expectWindowsFile(t, r, live, "later edit")
	expectWindowsFile(t, r, capture, "original")
	if err := r.Remove(live); err != nil {
		t.Fatal(err)
	}
	if err := PublishNoReplace(r, capture, source, r, live); err != nil {
		t.Fatalf("restore to vacant name: %v", err)
	}
	expectWindowsFile(t, r, live, "original")
}
