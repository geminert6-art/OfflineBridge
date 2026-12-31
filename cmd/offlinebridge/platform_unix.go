//go:build !windows

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
)

func defaults() (string, string, error) {
	home, e := os.UserHomeDir()
	if e != nil {
		return "", "", e
	}
	state := os.Getenv("XDG_STATE_HOME")
	if !filepath.IsAbs(state) {
		state = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(state, "OfflineBridge"), filepath.Join(home, "Downloads", "OfflineBridge Inbox"), nil
}
func absoluteLaunchDirectory(path string) (string, error) { return filepath.Abs(path) }
func lookupDirectoryName(path string) (string, bool, error) {
	// A dangling link exists, but it must not be treated like an absent
	// child of an otherwise good prefix.
	if _, e := os.Lstat(path); e != nil {
		if errors.Is(e, os.ErrNotExist) {
			return "", false, nil
		}
		return "", false, e
	}
	n, e := filepath.EvalSymlinks(path)
	return n, true, e
}
func checkStateDirectoryChain(abs string) error {
	info, e := os.Lstat(abs)
	if e != nil {
		return e
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("must be a dedicated real directory, not a link")
	}
	resolved, e := filepath.EvalSymlinks(abs)
	if e != nil {
		return e
	}
	if filepath.Clean(resolved) != abs {
		return errors.New("state directory may not traverse symbolic links")
	}
	return nil
}
func ownerIsSelf(i os.FileInfo) bool {
	s, ok := i.Sys().(*syscall.Stat_t)
	return ok && uint64(s.Uid) == uint64(os.Getuid())
}
func preparePrivateDir(dir string) error {
	if e := os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	if e := realDir(dir); e != nil {
		return e
	}
	i, e := os.Lstat(dir)
	if e != nil {
		return e
	}
	if !ownerIsSelf(i) || i.Mode().Perm()&0077 != 0 {
		return errors.New("state folder must belong to this user and have permissions 0700. Use a new folder rather than sharing one")
	}
	return nil
}
func createPrivateDirectory(path string) error { return os.Mkdir(path, 0700) }
func createPrivateTemp(dir, prefix string) (*os.File, error) {
	return os.CreateTemp(dir, prefix+"*")
}
func openPrivateControl(state string) (*os.File, error) {
	path := filepath.Join(state, controlName)
	i, e := os.Lstat(path)
	if e != nil {
		return nil, e
	}
	if !i.Mode().IsRegular() || i.Size() < 1 || i.Size() > maxControlRecord {
		return nil, errors.New("unrecognized or unsafe desktop launch record")
	}
	if e := checkPrivateRecord(path, i); e != nil {
		return nil, e
	}
	r, e := os.OpenRoot(state)
	if e != nil {
		return nil, e
	}
	defer r.Close()
	f, e := r.Open(controlName)
	if e != nil {
		return nil, e
	}
	actual, e := f.Stat()
	if e != nil || !os.SameFile(i, actual) {
		f.Close()
		return nil, errors.New("desktop launch record changed while opening")
	}
	return f, nil
}
func checkPrivateRecord(_ string, i os.FileInfo) error {
	s, ok := i.Sys().(*syscall.Stat_t)
	if !ok || !ownerIsSelf(i) || i.Mode().Perm()&0077 != 0 || s.Nlink != 1 {
		return errors.New("desktop session file is not private to this user")
	}
	return nil
}
func checkReadyParent(_ string, i os.FileInfo) error {
	if !ownerIsSelf(i) || i.Mode().Perm()&0077 != 0 {
		return errors.New("choose a private readiness directory owned by this user (0700)")
	}
	return nil
}
func protectRecord(b []byte) ([]byte, error)   { return b, nil }
func unprotectRecord(b []byte) ([]byte, error) { return b, nil }
func openUI(s string) error {
	if !validUIURL(s) {
		return errors.New("invalid local launch address")
	}
	app := "xdg-open"
	if runtime.GOOS == "darwin" {
		app = "open"
	}
	cmd := exec.Command(app, s)
	if e := cmd.Start(); e != nil {
		return e
	}
	return cmd.Process.Release()
}
func showError(e error, _ bool) { fmt.Fprintln(os.Stderr, "OfflineBridge:", e) }
