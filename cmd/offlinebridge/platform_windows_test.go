//go:build windows

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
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
