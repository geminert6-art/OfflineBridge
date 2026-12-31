//go:build windows

package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// These tests compile in the Linux cross-build and execute only on a real
// Windows runner. A cross-build is not a claim that DPAPI ran in the cloud.
func TestWindowsPrivateDirectoryAndCurrentUserDPAPI(t *testing.T) {
	private := filepath.Join(t.TempDir(), "OfflineBridge-test-private")
	if e := preparePrivateDir(private); e != nil {
		t.Fatal(e)
	}
	if e := privateACL(private); e != nil {
		t.Fatal(e)
	}
	msg := []byte("synthetic session test data; not a credential")
	sealed, e := protectRecord(msg)
	if e != nil {
		t.Fatal(e)
	}
	if bytes.Equal(sealed, msg) || bytes.Contains(sealed, msg) {
		t.Fatal("DPAPI did not wrap test input")
	}
	opened, e := unprotectRecord(sealed)
	if e != nil || !bytes.Equal(msg, opened) {
		t.Fatal("current-user unwrap failed", e)
	}
	clear(opened)
	sealed[len(sealed)/2] ^= 0x40
	if _, e = unprotectRecord(sealed); e == nil {
		t.Fatal("modified protected blob accepted")
	}
	f, e := os.CreateTemp(private, "test-*")
	if e != nil {
		t.Fatal(e)
	}
	name := f.Name()
	f.Close()
	i, e := os.Lstat(name)
	if e != nil {
		t.Fatal(e)
	}
	if e = checkPrivateRecord(name, i); e != nil {
		t.Fatal("new state files did not inherit restricted access", e)
	}
}
func TestWindowsDefaultPathsAreSeparateKnownFolders(t *testing.T) {
	state, inbox, e := defaults()
	if e != nil {
		t.Fatal(e)
	}
	if !filepath.IsAbs(state) || !filepath.IsAbs(inbox) || containsPath(state, inbox) || containsPath(inbox, state) {
		t.Fatal("invalid default application folders")
	}
}

func TestWindowsShortNameStateKeepsInboxSeparate(t *testing.T) {
	long, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	long = filepath.Join(long, "OfflineBridge private test directory")
	if err = preparePrivateDir(long); err != nil {
		t.Fatal(err)
	}
	p, err := windows.UTF16PtrFromString(long)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]uint16, 32768)
	n, err := windows.GetShortPathName(p, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 || int(n) >= len(buf) {
		t.Fatalf("get short spelling: length=%d error=%v", n, err)
	}
	short := windows.UTF16ToString(buf[:n])
	if strings.EqualFold(short, long) {
		t.Skip("no alternative 8.3 spelling on this filesystem")
	}
	if err = preparePrivateDir(short); err != nil {
		t.Fatalf("ordinary 8.3 spelling of private state rejected: %v", err)
	}
	for _, pair := range [][2]string{
		{short, long}, {long, short},
		{long, filepath.Join(short, "future-inbox")}, {short, filepath.Join(long, "nested", "future-inbox")},
		{short, filepath.Dir(long)},
	} {
		if err = checkInbox(pair[0], pair[1]); err == nil || !strings.Contains(err.Error(), "overlap") {
			t.Errorf("missed state/inbox overlap for %q and %q: %v", pair[0], pair[1], err)
		}
	}
	if err = checkInbox(short, filepath.Join(filepath.Dir(long), "separate inbox")); err != nil {
		t.Fatalf("unrelated inbox rejected: %v", err)
	}
}

func TestWindowsLauncherChecksUncleanedDirectoryArguments(t *testing.T) {
	base := t.TempDir()
	t.Chdir(base)
	if err := preparePrivateDir(`.\private state\`); err != nil {
		t.Fatalf("ordinary relative state path rejected: %v", err)
	}
	for _, path := range []string{`private state.`, `private state `, `a\..\private state`} {
		if err := realDir(path); err == nil {
			t.Errorf("accepted ambiguous spelling %q", path)
		}
	}
	if err := preparePrivateDir(`a\..\new-state`); err == nil {
		t.Fatal("created state through a normalized-away component")
	}
	if _, err := os.Stat(filepath.Join(base, "new-state")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("invalid argument had filesystem side effects: %v", err)
	}
	for _, path := range []string{`missing.\inbox`, `missing\..\inbox`} {
		if err := checkInbox("private state", path); err == nil {
			t.Errorf("accepted ambiguous missing inbox %q", path)
		}
	}
}
