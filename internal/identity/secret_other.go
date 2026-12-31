//go:build !windows && !android && !darwin

package identity

import "errors"

// The service uses owner-only directory/file modes on this platform. No
// hardware-backed encryption is implied.
func protectSecret(data []byte) ([]byte, error)   { return data, nil }
func unprotectSecret(data []byte) ([]byte, error) { return data, nil }

func SetSecretProtector(protect, unprotect func([]byte) ([]byte, error)) error {
	return errors.New("external identity protection is supported only on Android and iOS")
}
