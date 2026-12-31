//go:build darwin && !ios && cgo

package main

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestMacDefaultLocationsAndParentLease(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	s, i, err := defaults()
	if err != nil || s != filepath.Join(home, "Library", "Application Support", "OfflineBridge") || i != filepath.Join(home, "Downloads", "OfflineBridge Inbox") {
		t.Fatal(s, i, err)
	}
	if _, err = parse([]string{"--parent-lease", "--no-open"}, io.Discard); err == nil {
		t.Fatal("incomplete lease accepted")
	}
	o, err := parse([]string{"--parent-lease", "--no-open", "--ready-json"}, io.Discard)
	if err != nil || !o.parentLease {
		t.Fatal("native lease not accepted", err)
	}
}

func TestMacPhysicalDirectoryIdentities(t *testing.T) {
	home := t.TempDir()
	state := filepath.Join(home, "Privaté State")
	if e := preparePrivateDir(state); e != nil {
		t.Fatal(e)
	}
	if e := checkInbox(state, filepath.Join(home, "Independent")); e != nil {
		t.Fatal("rejected separate future folder", e)
	}
	if e := checkInbox(state, home); e == nil {
		t.Fatal("accepted state ancestor")
	}
	for _, spelling := range []string{"Privaté State", "pRIVATÉ sTATE", "Private\u0301 State"} {
		path := filepath.Join(home, spelling)
		actual, err := os.Stat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		} // Depending on the volume’s true lookup semantics.
		if err != nil {
			t.Fatal(err)
		}
		original, err := os.Stat(state)
		if err != nil {
			t.Fatal(err)
		}
		if !os.SameFile(original, actual) {
			t.Fatal("unexpected initial folder")
		}
		for _, candidate := range []string{path, filepath.Join(path, "future", "Inbox")} {
			if e := checkInbox(state, candidate); e == nil {
				t.Fatalf("accepted private alias %q", candidate)
			}
		}
		if e := nativeInboxCheck(state, path, false); e == nil {
			t.Fatalf("vnode comparison missed alias %q", spelling)
		}
	}
	link := filepath.Join(home, "Alias")
	if err := os.Symlink(state, link); err != nil {
		t.Fatal(err)
	}
	if err := checkInbox(state, filepath.Join(link, "Inbox")); err == nil {
		t.Fatal("followed user-created symbolic link")
	}
	if _, err := os.Stat(filepath.Join(state, "Inbox")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("validation created a destination", err)
	}
}
func TestMacPrivateFolderRejectsExtendedAccess(t *testing.T) {
	dir := ownedDir(t)
	const name = "original.txt"
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("unchanged"), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("/bin/chmod", "+a", "everyone allow list,search", dir).CombinedOutput(); err != nil {
		t.Fatalf("setting synthetic directory ACL: %v: %s", err, out)
	}
	t.Cleanup(func() {
		if out, err := exec.Command("/bin/chmod", "-N", dir).CombinedOutput(); err != nil {
			t.Errorf("clearing synthetic directory ACL: %v: %s", err, out)
		}
	})
	if err := preparePrivateDir(dir); err == nil {
		t.Fatal("accepted private folder with additional access")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "unchanged" {
		t.Fatalf("existing file changed: %v", err)
	}
}
