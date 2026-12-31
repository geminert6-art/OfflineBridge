//go:build !linux && !windows && !darwin

package syncplan

import (
	"errors"
	"os"
)

func directoryID(_ *os.File) (string, error) {
	return "", errors.New("directory grant identity is unsupported on this operating system")
}
