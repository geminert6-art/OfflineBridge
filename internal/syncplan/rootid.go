package syncplan

import (
	"errors"
	"os"
)

var ErrGrantReplaced = errors.New("selected folder identity changed; choose the folder again")

// DirectoryIdentity binds a selected folder grant to its actual local volume
// and directory identity. Renaming the old directory and replacing its path
// should not silently grant access to the replacement. The result is private
// local profile metadata, not an authentication token and never a peer key.
func DirectoryIdentity(path string) (string, error) {
	r, e := openSelected(path)
	if e != nil {
		return "", e
	}
	defer r.Close()
	f, e := r.Open(".")
	if e != nil {
		return "", e
	}
	defer f.Close()
	return directoryID(f)
}

func openSelectedBound(path, wanted string) (*os.Root, error) {
	r, e := openSelected(path)
	if e != nil {
		if wanted != "" {
			return nil, errors.Join(ErrGrantReplaced, e)
		}
		return nil, e
	}
	if wanted == "" {
		return r, nil
	}
	f, e := r.Open(".")
	if e != nil {
		r.Close()
		return nil, e
	}
	actual, e := directoryID(f)
	f.Close()
	if e != nil {
		r.Close()
		return nil, e
	}
	if actual != wanted {
		r.Close()
		return nil, ErrGrantReplaced
	}
	return r, nil
}
