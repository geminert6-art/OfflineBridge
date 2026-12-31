//go:build darwin && !ios && !cgo

package main

import (
	"errors"
	"os"
)

// Compiles for cross-target API checks; never silently runs an unsafe build.
func macNoExtendedGrants(_ *os.File) error {
	return errors.New("native macOS build required for ACL verification")
}
func macDescriptorPath(_ *os.File) (string, error) {
	return "", errors.New("native macOS build required for directory identity")
}
