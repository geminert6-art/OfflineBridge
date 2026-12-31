//go:build !android && !darwin

package transfer

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// A user-selected local root is allowed to be an ordinary absolute path only.
// Check all ancestry without following paths into a replacement destination.
func absoluteDir(name string) (*os.Root, string, error) {
	if strings.TrimSpace(name) == "" {
		return nil, "", fmt.Errorf("%w: no destination", ErrInvalid)
	}
	abs, err := filepath.Abs(name)
	if err != nil {
		return nil, "", err
	}
	abs = filepath.Clean(abs)
	vol := filepath.VolumeName(abs)
	anchor := vol + string(filepath.Separator)
	if !filepath.IsAbs(abs) {
		return nil, "", fmt.Errorf("%w: not absolute", ErrInvalid)
	}
	r, err := os.OpenRoot(anchor)
	if err != nil {
		return nil, "", err
	}
	rest := strings.TrimPrefix(abs, anchor)
	for _, c := range strings.Split(rest, string(filepath.Separator)) {
		if c == "" {
			continue
		}
		next, e := childDir(r, c, false)
		r.Close()
		if e != nil {
			return nil, "", e
		}
		r = next
	}
	return r, abs, nil
}
