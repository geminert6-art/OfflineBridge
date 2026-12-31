//go:build !darwin || ios

package app

import (
	"os"
	"path/filepath"
	"strings"
)

// All callers use this relation to *exclude* a protected overlap. If an
// existing directory cannot be identified, never treat it as outside.
func inside(root, path string) bool {
	root, err := directoryComparisonName(root)
	if err != nil {
		return true
	}
	path, err = directoryComparisonName(path)
	if err != nil {
		return true
	}
	r, err := filepath.Rel(root, path)
	return err == nil && r != ".." && !strings.HasPrefix(r, ".."+string(os.PathSeparator)) && !filepath.IsAbs(r)
}
