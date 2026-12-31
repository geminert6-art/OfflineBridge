//go:build !android && !windows && !darwin

package app

import (
	"errors"
	"io/fs"
	"path/filepath"
)

// On desktop the user may select arbitrary existing folders. Reject
// symlinked ancestor paths before binding the selected native directory.
func validateLocalRootParents(root string, _ fs.FileInfo) error {
	evaluated, e := filepath.EvalSymlinks(root)
	if e != nil {
		return e
	}
	if filepath.Clean(evaluated) != filepath.Clean(root) {
		return errors.New("folder may not traverse a symbolic link")
	}
	return nil
}
