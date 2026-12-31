//go:build !darwin || ios || !cgo

package identity

import "io/fs"

// These platform protectors return a sealed blob, not a separate per-identity item.
func discardNewSecret(_ []byte) {}

func checkPrivateStateFile(_ fs.FileInfo) error { return nil }
