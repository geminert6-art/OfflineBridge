//go:build !windows && (!darwin || ios)

package app

import (
	"errors"
	"os"
)

func validateSelectedRoot(root, _ string) error {
	info, err := os.Lstat(root)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("selected folder must be a real directory")
	}
	return validateLocalRootParents(root, info)
}

// Windows has multiple names for the same directory; other platforms keep
// the existing lexical selection and comparison contract.
func directoryComparisonName(path string) (string, error) { return path, nil }
func sameApprovedRoot(a, b string) bool                   { return a == b }
