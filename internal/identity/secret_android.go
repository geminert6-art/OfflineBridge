//go:build android

package identity

import (
	"errors"
	"sync"
)

var androidProtector struct {
	mu        sync.RWMutex
	protect   func([]byte) ([]byte, error)
	unprotect func([]byte) ([]byte, error)
}

// SetSecretProtector registers the Android wrapper's authenticated-encryption
// callbacks. The wrapper must use an Android Keystore-managed, persistent AES-GCM
// key and fresh nonces. There is no plaintext fallback if the callbacks fail,
// are not initialized, return empty output, or the saved key cannot be decrypted.
func SetSecretProtector(protect, unprotect func([]byte) ([]byte, error)) error {
	if protect == nil || unprotect == nil {
		return errors.New("both Android Keystore identity callbacks are required")
	}
	androidProtector.mu.Lock()
	defer androidProtector.mu.Unlock()
	androidProtector.protect = protect
	androidProtector.unprotect = unprotect
	return nil
}
func protectSecret(data []byte) ([]byte, error) {
	androidProtector.mu.RLock()
	f := androidProtector.protect
	androidProtector.mu.RUnlock()
	if f == nil {
		return nil, errors.New("Android Keystore protector not initialized")
	}
	encrypted, err := f(data)
	if err != nil {
		return nil, err
	}
	if len(encrypted) == 0 || len(encrypted) > maxStateBytes {
		return nil, errors.New("invalid Android Keystore protected identity")
	}
	return encrypted, nil
}
func unprotectSecret(data []byte) ([]byte, error) {
	androidProtector.mu.RLock()
	f := androidProtector.unprotect
	androidProtector.mu.RUnlock()
	if f == nil {
		return nil, errors.New("Android Keystore protector not initialized")
	}
	cleartext, err := f(data)
	if err != nil {
		return nil, err
	}
	if len(cleartext) == 0 || len(cleartext) > maxStateBytes {
		return nil, errors.New("invalid Android Keystore decrypted identity")
	}
	return cleartext, nil
}
