//go:build darwin && !ios

package app

import (
	"errors"
	"offlinebridge/internal/transfer/applepath"
)

func validateSelectedRoot(root, selected string) error {
	if !applepath.Same(root, selected) {
		return errors.New("select a stable real folder, not a symbolic link")
	}
	return nil
}

func inside(root, path string) bool     { return applepath.Contains(root, path) }
func sameApprovedRoot(a, b string) bool { return applepath.Same(a, b) }
