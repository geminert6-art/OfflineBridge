//go:build darwin && !ios && cgo

package identity

/*
#cgo LDFLAGS: -framework Security -framework CoreFoundation
#include <CoreFoundation/CoreFoundation.h>
#include <Security/Security.h>
#include <stdlib.h>
#include <string.h>

// Desktop helper binaries have no private access-group entitlement. Use the
// user's local, default macOS keychain, not an iCloud/synchronizable item.
static CFMutableDictionaryRef obIdentityQuery(const char *ref) {
    CFMutableDictionaryRef q = CFDictionaryCreateMutable(NULL, 0,
        &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
    if (!q) return NULL;
    CFStringRef account = CFStringCreateWithCString(NULL, ref, kCFStringEncodingASCII);
    if (!account) { CFRelease(q); return NULL; }
    CFDictionarySetValue(q, kSecClass, kSecClassGenericPassword);
    CFDictionarySetValue(q, kSecAttrService, CFSTR("art.geminert6.offlinebridge.desktop.identity-v1"));
    CFDictionarySetValue(q, kSecAttrAccount, account);
    CFRelease(account);
    return q;
}
static OSStatus obIdentityAdd(const char *ref, const unsigned char *data, long len) {
    CFMutableDictionaryRef q = obIdentityQuery(ref);
    if (!q) return errSecAllocate;
    CFDataRef value = CFDataCreate(NULL, data, len);
    if (!value) { CFRelease(q); return errSecAllocate; }
    CFDictionarySetValue(q, kSecValueData, value);
    CFDictionarySetValue(q, kSecAttrLabel, CFSTR("OfflineBridge device identity"));
    OSStatus status = SecItemAdd(q, NULL); // never replace an existing account
    CFRelease(value);
    CFRelease(q);
    return status;
}
static OSStatus obIdentityRead(const char *ref, unsigned char **out, long *len, long maxLen) {
    *out = NULL; *len = 0;
    CFMutableDictionaryRef q = obIdentityQuery(ref);
    if (!q) return errSecAllocate;
    CFDictionarySetValue(q, kSecReturnData, kCFBooleanTrue);
    CFDictionarySetValue(q, kSecMatchLimit, kSecMatchLimitOne);
    CFTypeRef result = NULL;
    OSStatus status = SecItemCopyMatching(q, &result);
    CFRelease(q);
    if (status == errSecSuccess) {
        if (!result || CFGetTypeID(result) != CFDataGetTypeID()) status = errSecDecode;
        else {
            CFDataRef data = (CFDataRef)result;
            CFIndex n = CFDataGetLength(data);
            if (n < 1 || n > maxLen) status = errSecDecode;
            else {
                unsigned char *buf = (unsigned char *)malloc((size_t)n);
                if (!buf) status = errSecAllocate;
                else { CFDataGetBytes(data, CFRangeMake(0,n), buf); *out=buf; *len=n; }
            }
        }
    }
    if (result) CFRelease(result);
    return status;
}
static void obClearFree(unsigned char *buf, long n) {
    if (buf) { volatile unsigned char *p = buf; while (n-- > 0) *p++=0; free(buf); }
}
static void obIdentityDiscard(const char *ref) {
    CFMutableDictionaryRef q = obIdentityQuery(ref);
    if (q) { (void)SecItemDelete(q); CFRelease(q); }
}
*/
import "C"

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"syscall"
	"unsafe"
)

const keychainPrefix = "OfflineBridge-Keychain-v1:"

func keychainRef(raw []byte) (string, error) {
	id, found := strings.CutPrefix(string(raw), keychainPrefix)
	if !found || len(id) != 32 || strings.ToLower(id) != id {
		return "", errors.New("invalid macOS identity reference; original file was not changed")
	}
	if _, err := hex.DecodeString(id); err != nil {
		return "", errors.New("malformed macOS identity reference")
	}
	return id, nil
}

func SetSecretProtector(_, _ func([]byte) ([]byte, error)) error {
	return errors.New("macOS uses the local Keychain; external identity callbacks are not accepted")
}

func protectSecret(raw []byte) ([]byte, error) {
	if len(raw) == 0 || len(raw) > maxStateBytes {
		return nil, errors.New("invalid identity length")
	}
	var stamp [16]byte
	if _, e := rand.Read(stamp[:]); e != nil {
		return nil, e
	}
	ref := hex.EncodeToString(stamp[:])
	id := C.CString(ref)
	defer C.free(unsafe.Pointer(id))
	if status := C.obIdentityAdd(id, (*C.uchar)(unsafe.Pointer(&raw[0])), C.long(len(raw))); status != 0 {
		return nil, fmt.Errorf("macOS Keychain could not save the device identity (OSStatus %d); check that your local keychain is available and unlocked", int(status))
	}
	return []byte(keychainPrefix + ref), nil
}

func unprotectSecret(raw []byte) ([]byte, error) {
	ref, err := keychainRef(raw)
	if err != nil {
		return nil, err
	}
	id := C.CString(ref)
	defer C.free(unsafe.Pointer(id))
	var result *C.uchar
	var n C.long
	if status := C.obIdentityRead(id, &result, &n, C.long(maxStateBytes)); status != 0 {
		return nil, fmt.Errorf("macOS Keychain could not read the saved device identity (OSStatus %d); unlock or restore its original keychain item", int(status))
	}
	defer C.obClearFree(result, n)
	if result == nil || n < 1 || n > maxStateBytes {
		return nil, errors.New("invalid macOS identity length")
	}
	return C.GoBytes(unsafe.Pointer(result), C.int(n)), nil
}

// Only remove an item added by this process if persisting its NEW reference
// failed. Never use this to clean up an existing store or migrate a broken one.
func discardNewSecret(raw []byte) {
	ref, e := keychainRef(raw)
	if e != nil {
		return
	}
	id := C.CString(ref)
	defer C.free(unsafe.Pointer(id))
	C.obIdentityDiscard(id)
}

// Refuse legacy files with extra hard links: replacing just one name would
// silently leave the old plaintext identity in another location.
func checkPrivateStateFile(info fs.FileInfo) error {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Nlink != 1 || int(st.Uid) != os.Geteuid() {
		return errors.New("macOS identity state must be a single-link file owned by this user")
	}
	return nil
}
