//go:build darwin && !ios && !cgo

package identity

import "errors"

var errKeychainRequiresCGO = errors.New("the macOS build requires Security.framework; build with cgo enabled")

func protectSecret([]byte) ([]byte, error)                       { return nil, errKeychainRequiresCGO }
func unprotectSecret([]byte) ([]byte, error)                     { return nil, errKeychainRequiresCGO }
func SetSecretProtector(_, _ func([]byte) ([]byte, error)) error { return errKeychainRequiresCGO }
