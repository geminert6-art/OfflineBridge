//go:build darwin && !ios

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

func defaults() (string, string, error) {
	home, e := os.UserHomeDir()
	if e != nil {
		return "", "", e
	}
	if !filepath.IsAbs(home) {
		return "", "", errors.New("home folder is not absolute")
	}
	return filepath.Join(home, "Library", "Application Support", "OfflineBridge"), filepath.Join(home, "Downloads", "OfflineBridge Inbox"), nil
}

func absoluteLaunchDirectory(path string) (string, error) {
	if path == "" || strings.ContainsRune(path, 0) {
		return "", errors.New("empty or invalid directory")
	}
	for _, part := range strings.Split(path, "/") {
		if part == ".." {
			return "", errors.New("choose a directory without parent traversal")
		}
	}
	p, e := filepath.Abs(path)
	if e != nil {
		return "", e
	}
	// The OS itself publishes /var and /tmp as root-owned links into /private.
	// Keep arbitrary symbolic links disallowed. Only translate these exact,
	// root-level system aliases if their actual link target is the expected one.
	for _, alias := range []string{"/var", "/tmp"} {
		if p != alias && !strings.HasPrefix(p, alias+"/") {
			continue
		}
		i, err := os.Lstat(alias)
		if err != nil || i.Mode()&os.ModeSymlink == 0 {
			break
		}
		stat, ok := i.Sys().(*syscall.Stat_t)
		if !ok || stat.Uid != 0 {
			break
		}
		t, err := os.Readlink(alias)
		if err != nil {
			break
		}
		target := filepath.Clean(filepath.Join("/", t))
		if filepath.IsAbs(t) {
			target = filepath.Clean(t)
		}
		if target == "/private"+alias {
			p = "/private" + p
		}
		break
	}
	return p, nil
}

// Traverse and, if requested, create one directory at a time relative to an
// already-open parent. O_NOFOLLOW rejects a link even during a path race.
func macDirectory(path string, create bool) (*os.File, error) {
	p, e := absoluteLaunchDirectory(path)
	if e != nil {
		return nil, e
	}
	f, e := os.Open("/")
	if e != nil {
		return nil, e
	}
	for _, part := range strings.Split(p, "/") {
		if part == "" {
			continue
		}
		flags := unix.O_RDONLY | unix.O_CLOEXEC | unix.O_DIRECTORY | unix.O_NOFOLLOW
		fd, err := unix.Openat(int(f.Fd()), part, flags, 0)
		if create && errors.Is(err, unix.ENOENT) {
			err = unix.Mkdirat(int(f.Fd()), part, 0700)
			if err == nil || errors.Is(err, unix.EEXIST) {
				fd, err = unix.Openat(int(f.Fd()), part, flags, 0)
			}
		}
		f.Close()
		if err != nil {
			return nil, &os.PathError{Op: "open directory", Path: p, Err: err}
		}
		f = os.NewFile(uintptr(fd), p)
	}
	return f, nil
}
func lookupDirectoryName(path string) (string, bool, error) {
	f, e := macDirectory(path, false)
	if errors.Is(e, os.ErrNotExist) {
		return "", false, nil
	}
	if e != nil {
		return "", false, e
	}
	defer f.Close()
	n, e := macDescriptorPath(f)
	return n, e == nil, e
}
func checkStateDirectoryChain(path string) error {
	f, e := macDirectory(path, false)
	if e != nil {
		return e
	}
	defer f.Close()
	return macPrivate(f, true)
}
func preparePrivateDir(path string) error {
	p, e := absoluteLaunchDirectory(path)
	if e != nil {
		return e
	}
	if p == "/" {
		return errors.New("choose a dedicated private state folder")
	}
	f, e := macDirectory(p, true)
	if e != nil {
		return e
	}
	defer f.Close()
	return macPrivate(f, true)
}
func createPrivateDirectory(path string) error {
	dir, e := macDirectory(filepath.Dir(path), false)
	if e != nil {
		return e
	}
	defer dir.Close()
	if e = macPrivate(dir, true); e != nil {
		return e
	}
	return unix.Mkdirat(int(dir.Fd()), filepath.Base(path), 0700)
}
func createPrivateTemp(dir, prefix string) (*os.File, error) {
	d, e := macDirectory(dir, false)
	if e != nil {
		return nil, e
	}
	defer d.Close()
	if e = macPrivate(d, true); e != nil {
		return nil, e
	}
	for i := 0; i < 32; i++ {
		token, e := secret(16)
		if e != nil {
			return nil, e
		}
		name := prefix + token
		fd, e := unix.Openat(int(d.Fd()), name, unix.O_RDWR|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
		if errors.Is(e, unix.EEXIST) {
			continue
		}
		if e != nil {
			return nil, e
		}
		f := os.NewFile(uintptr(fd), filepath.Join(dir, name))
		if e = macPrivate(f, false); e != nil {
			f.Close()
			_ = unix.Unlinkat(int(d.Fd()), name, 0)
			return nil, e
		}
		return f, nil
	}
	return nil, errors.New("could not allocate private session file")
}
func ownerIsSelf(i os.FileInfo) bool {
	s, ok := i.Sys().(*syscall.Stat_t)
	return ok && uint64(s.Uid) == uint64(os.Getuid())
}
func macPrivate(f *os.File, dir bool) error {
	i, e := f.Stat()
	if e != nil {
		return e
	}
	st, ok := i.Sys().(*syscall.Stat_t)
	if !ok || !ownerIsSelf(i) || i.Mode().Perm()&0077 != 0 || (dir && !i.IsDir()) || (!dir && (!i.Mode().IsRegular() || st.Nlink != 1)) {
		return errors.New("choose a private, user-owned folder (0700) and session file (0600)")
	}
	return macNoExtendedGrants(f)
}
func openPrivateControl(state string) (*os.File, error) {
	d, e := macDirectory(state, false)
	if e != nil {
		return nil, e
	}
	defer d.Close()
	if e = macPrivate(d, true); e != nil {
		return nil, e
	}
	fd, e := unix.Openat(int(d.Fd()), controlName, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if e != nil {
		return nil, e
	}
	f := os.NewFile(uintptr(fd), filepath.Join(state, controlName))
	if e = macPrivate(f, false); e != nil {
		f.Close()
		return nil, e
	}
	return f, nil
}
func checkReadyParent(path string, _ os.FileInfo) error { return checkStateDirectoryChain(path) }

// The ephemeral desktop reopen record is local-only, owner checked, ACL
// checked, and single link. Long-lived pairing identity uses Keychain.
func protectRecord(b []byte) ([]byte, error)   { return b, nil }
func unprotectRecord(b []byte) ([]byte, error) { return b, nil }
func openUI(s string) error {
	if !validUIURL(s) {
		return errors.New("invalid local launch address")
	}
	cmd := exec.Command("/usr/bin/open", s)
	if e := cmd.Start(); e != nil {
		return e
	}
	return cmd.Process.Release()
}
func showError(e error, _ bool) { fmt.Fprintln(os.Stderr, "OfflineBridge:", e) }

// APFS aliases (case, normalization, firmlinks) can name the very same
// directory using different strings. Verify both directions by vnode identity
// rather than guessing which spellings the particular volume normalizes.
func nativeInboxCheck(state, existingInboxPrefix string, inboxExists bool) error {
	stateFD, e := macDirectory(state, false)
	if e != nil {
		return e
	}
	defer stateFD.Close()
	inboxFD, e := macDirectory(existingInboxPrefix, false)
	if e != nil {
		return e
	}
	defer inboxFD.Close()
	stateInfo, e := stateFD.Stat()
	if e != nil {
		return e
	}
	overlap, e := macAncestryIncludes(inboxFD, stateInfo)
	if e != nil {
		return e
	}
	if !overlap && inboxExists {
		inboxInfo, err := inboxFD.Stat()
		if err != nil {
			return err
		}
		overlap, e = macAncestryIncludes(stateFD, inboxInfo)
		if e != nil {
			return e
		}
	}
	if overlap {
		return errors.New("receive folder and private app state folder must not overlap")
	}
	return nil
}

func macAncestryIncludes(start *os.File, want os.FileInfo) (bool, error) {
	// Start with an independently owned FD so the caller's FD stays open.
	flags := unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	fd, e := unix.Openat(int(start.Fd()), ".", flags, 0)
	if e != nil {
		return false, e
	}
	current := os.NewFile(uintptr(fd), ".")
	defer func() { _ = current.Close() }()
	for depth := 0; depth < 1024; depth++ {
		info, err := current.Stat()
		if err != nil {
			return false, err
		}
		if os.SameFile(info, want) {
			return true, nil
		}
		fd, err = unix.Openat(int(current.Fd()), "..", flags, 0)
		if err != nil {
			return false, err
		}
		parent := os.NewFile(uintptr(fd), "..")
		parentInfo, err := parent.Stat()
		if err != nil {
			parent.Close()
			return false, err
		}
		root := os.SameFile(info, parentInfo)
		current.Close()
		current = parent
		if root {
			return false, nil
		}
	}
	return false, errors.New("cannot verify directory ancestry")
}
