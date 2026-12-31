//go:build !linux && !windows && !darwin

package transfer

import (
	"errors"
	"os"
)

func captureMoveNative(_ *os.Root, _ string, _ *os.File, _ string) (bool, error) {
	return false, errors.New("atomic no-replace capture unavailable on this platform")
}
