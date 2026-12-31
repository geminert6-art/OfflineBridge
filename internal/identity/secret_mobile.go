//go:build android || ios

package identity

import (
	"errors"
	"sync"
)

var mobileProtector struct {
	mu        sync.RWMutex
	protect   func([]byte) ([]byte, error)
	unprotect func([]byte) ([]byte, error)
}

// setMobileProtector registers the native mobile wrapper's authenticated-encryption
// callbacks. The wrapper must use a platform-managed (Android Keystore or iOS Keychain) AES-GCM
// key and fresh nonces. There is no plaintext fallback if the callbacks fail,
// are not initialized, return empty output, or the saved key cannot be decrypted.
func setMobileProtector(protect, unprotect func([]byte) ([]byte, error)) error {
	if protect == nil || unprotect == nil {
		return errors.New("both mobile identity callbacks are required")
	}
	mobileProtector.mu.Lock()
	defer mobileProtector.mu.Unlock()
	mobileProtector.protect = protect
	mobileProtector.unprotect = unprotect
	return nil
}
func protectMobileSecret(data []byte) ([]byte, error) {
	mobileProtector.mu.RLock()
	f := mobileProtector.protect
	mobileProtector.mu.RUnlock()
	if f == nil {
		return nil, errors.New("mobile identity protector not initialized")
	}
	encrypted, err := f(data)
	if err != nil {
		return nil, err
	}
	if len(encrypted) == 0 || len(encrypted) > maxStateBytes {
		return nil, errors.New("invalid protected mobile identity")
	}
	return encrypted, nil
}
func unprotectMobileSecret(data []byte) ([]byte, error) {
	mobileProtector.mu.RLock()
	f := mobileProtector.unprotect
	mobileProtector.mu.RUnlock()
	if f == nil {
		return nil, errors.New("mobile identity protector not initialized")
	}
	cleartext, err := f(data)
	if err != nil {
		return nil, err
	}
	if len(cleartext) == 0 || len(cleartext) > maxStateBytes {
		return nil, errors.New("invalid decrypted mobile identity")
	}
	return cleartext, nil
}
