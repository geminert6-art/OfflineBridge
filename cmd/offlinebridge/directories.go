package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const ownershipMarker = ".offlinebridge-desktop-state-v1"

// Never turn an unrelated existing private folder (for example someone's
// home directory) into the application's database. An empty marker directory
// is atomic even when two desktop shortcuts are launched simultaneously.
func dedicatedState(dir string) error {
	marker := filepath.Join(dir, ownershipMarker)
	check := func() error {
		i, e := os.Lstat(marker)
		if e != nil {
			return e
		}
		if !i.IsDir() || i.Mode()&os.ModeSymlink != 0 {
			return errors.New("unrecognized desktop state ownership marker")
		}
		return checkReadyParent(marker, i)
	}
	if e := check(); e == nil {
		return nil
	} else if !errors.Is(e, os.ErrNotExist) {
		return e
	}
	d, e := os.Open(dir)
	if e != nil {
		return e
	}
	names, e := d.Readdirnames(1)
	d.Close()
	if e != nil && e != io.EOF {
		return e
	}
	if len(names) != 0 {
		if e = check(); e == nil {
			return nil
		}
		// Accept migration only from the previous same-app state layout, not
		// arbitrary user content that happened to include a file called state.json.
		for _, name := range []string{"state.json", filepath.Join("identity", "identity.json"), filepath.Join("receiving", ".offlinebridge-receiver.lock")} {
			i, e := os.Lstat(filepath.Join(dir, name))
			if e != nil || !i.Mode().IsRegular() {
				return errors.New("state folder already contains unrelated data. Choose a new empty dedicated folder")
			}
		}
	}
	if e = createPrivateDirectory(marker); e != nil && !errors.Is(e, os.ErrExist) {
		return e
	}
	return check()
}
func containsPath(root, child string) bool {
	rel, e := filepath.Rel(root, child)
	return e == nil && !filepath.IsAbs(rel) && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}
func checkInbox(state, inbox string) error {
	var e error
	if state, e = absoluteLaunchDirectory(state); e != nil {
		return e
	}
	if inbox, e = absoluteLaunchDirectory(inbox); e != nil {
		return e
	}
	if filepath.Dir(inbox) == inbox {
		return errors.New("choose a specific receive folder, not a disk root")
	}
	// Resolve the longest existing prefix, so an alias cannot make a private
	// state child appear to be a separate future receive destination.
	path := inbox
	var tail []string
	var resolved string
	for {
		n, exists, e := lookupDirectoryName(path)
		if e != nil {
			return e
		}
		if exists {
			resolved = n
			break
		}
		parent := filepath.Dir(path)
		if parent == path {
			return errors.New("receive folder has no available parent")
		}
		tail = append(tail, filepath.Base(path))
		path = parent
	}
	for i := len(tail) - 1; i >= 0; i-- {
		resolved = filepath.Join(resolved, tail[i])
	}
	s, exists, e := lookupDirectoryName(state)
	if e != nil {
		return e
	}
	if !exists {
		return os.ErrNotExist
	}
	if containsPath(s, resolved) || containsPath(resolved, s) {
		return errors.New("receive folder and private app state folder must not overlap")
	}
	return nativeInboxCheck(state, path, len(tail) == 0)
}
