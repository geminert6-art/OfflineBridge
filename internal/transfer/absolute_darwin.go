//go:build darwin && !ios

package transfer

import (
	"offlinebridge/internal/transfer/applepath"
	"os"
)

func absoluteDir(path string) (*os.Root, string, error) { return applepath.Open(path) }
func overlap(a, b string) bool                          { return applepath.Contains(a, b) || applepath.Contains(b, a) }
