//go:build android

package identity

// SetSecretProtector registers the callbacks owned by the native android wrapper.
// The shared mobile implementation fails closed if the device key is unavailable.
func SetSecretProtector(p, u func([]byte) ([]byte, error)) error { return setMobileProtector(p, u) }
func protectSecret(b []byte) ([]byte, error)                     { return protectMobileSecret(b) }
func unprotectSecret(b []byte) ([]byte, error)                   { return unprotectMobileSecret(b) }
