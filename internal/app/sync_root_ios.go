//go:build ios

package app

import "io/fs"

// The native ios launcher supplies an app-private root, not a picker URL.
func validateLocalRootParents(path string, prior fs.FileInfo) error {
	return validateLocalRootParentsMobile(path, prior)
}
