//go:build !linux && !windows && !darwin

package syncplan

import (
	"io/fs"
	"os"
)

// Unsupported platform: simply run the full sync comparison.
func metadataIdentity(_ *os.Root, _ *os.File, _ string, _ fs.FileInfo) ([5]uint64, error) {
	return [5]uint64{}, ErrMetadataHintUnavailable
}
