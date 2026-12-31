//go:build !darwin || ios

package transfer

import (
	"path/filepath"
	"strings"
)

func overlap(a, b string) bool {
	isBelow := func(parent, child string) bool {
		rel, e := filepath.Rel(parent, child)
		return e == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
	}
	return isBelow(a, b) || isBelow(b, a)
}
