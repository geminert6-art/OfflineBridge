//go:build windows

package identity

import (
	"errors"
	"fmt"
	"runtime"
	"syscall"
	"unsafe"
)

type dataBlob struct {
	size uint32
	data *byte
}

var (
	crypt32            = syscall.NewLazyDLL("crypt32.dll")
	cryptProtectData   = crypt32.NewProc("CryptProtectData")
	cryptUnprotectData = crypt32.NewProc("CryptUnprotectData")
	localFree          = syscall.NewLazyDLL("kernel32.dll").NewProc("LocalFree")
)

const cryptProtectUIForbidden = 1

// DPAPI uses the current Windows user scope (not machine scope). No fallback to
// unprotected identity is permitted if encryption or decryption is unavailable.
func protectSecret(data []byte) ([]byte, error)   { return dpapi(data, false) }
func unprotectSecret(data []byte) ([]byte, error) { return dpapi(data, true) }

func dpapi(data []byte, decrypt bool) ([]byte, error) {
	if len(data) == 0 || len(data) > maxStateBytes {
		return nil, errors.New("invalid DPAPI state length")
	}
	in := dataBlob{size: uint32(len(data)), data: &data[0]}
	var out dataBlob
	var r uintptr
	var callErr error
	if decrypt {
		r, _, callErr = cryptUnprotectData.Call(uintptr(unsafe.Pointer(&in)), 0, 0, 0, 0, cryptProtectUIForbidden, uintptr(unsafe.Pointer(&out)))
	} else {
		r, _, callErr = cryptProtectData.Call(uintptr(unsafe.Pointer(&in)), 0, 0, 0, 0, cryptProtectUIForbidden, uintptr(unsafe.Pointer(&out)))
	}
	runtime.KeepAlive(data)
	runtime.KeepAlive(in)
	if r == 0 {
		return nil, fmt.Errorf("DPAPI failure: %w", callErr)
	}
	if out.data != nil {
		defer localFree.Call(uintptr(unsafe.Pointer(out.data)))
	}
	if out.data == nil || out.size == 0 || out.size > maxStateBytes {
		return nil, errors.New("invalid DPAPI result")
	}
	raw := unsafe.Slice(out.data, int(out.size))
	copyOf := append([]byte(nil), raw...)
	// Do not leave a DPAPI-provided plaintext copy behind when decrypting.
	if decrypt {
		clear(raw)
	}
	return copyOf, nil
}

// Windows always uses current-user DPAPI. The callback API exists on all
// platforms so mobile bindings can compile portable interfaces.
func SetSecretProtector(protect, unprotect func([]byte) ([]byte, error)) error {
	return errors.New("external identity protection is supported only on Android and iOS")
}
