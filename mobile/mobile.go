// Package mobile exposes the shared OfflineBridge engine to Android through
// gomobile. Only the Android app controls directories and the secret protector.
package mobile

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"offlinebridge/internal/app"
	"offlinebridge/internal/identity"
)

// SecretProtector is implemented by the Android platform using a nonexportable
// AES key in AndroidKeyStore and an authenticated encryption envelope.
type SecretProtector interface {
	Protect(data []byte) ([]byte, error)
	Unprotect(data []byte) ([]byte, error)
}

var state struct {
	sync.Mutex
	engine      *app.App
	dir         string
	protector   SecretProtector
	mirrorOwner *app.App
}

// SetSecretProtector must run before Start on Android. No plaintext fallback.
func SetSecretProtector(p SecretProtector) error {
	if p == nil {
		return errors.New("secret protector required")
	}
	state.Lock()
	defer state.Unlock()
	if state.engine != nil {
		return errors.New("secret protector cannot change while running")
	}
	if runtime.GOOS != "android" {
		return errors.New("Android secret protector is platform-specific")
	}
	if err := identity.SetSecretProtector(p.Protect, p.Unprotect); err != nil {
		return err
	}
	state.protector = p // keep the platform implementation alive while bound
	return nil
}

// Start loads or resumes one app-owned engine. dir must be an absolute
// noBackupFilesDir child chosen by the native Activity, never by a peer or JS.
func Start(dir, name string) (string, error) {
	state.Lock()
	defer state.Unlock()
	if !filepath.IsAbs(dir) || filepath.Clean(dir) == string(filepath.Separator) {
		return "", errors.New("private app state directory required")
	}
	dir = filepath.Clean(dir)
	if state.engine != nil {
		if state.dir != dir {
			return "", errors.New("engine already running with different state")
		}
		return state.engine.URL(), nil
	}
	if runtime.GOOS == "android" && state.protector == nil {
		return "", errors.New("Android KeyStore unavailable; cannot unlock device identity")
	}
	if name == "" {
		name = "Android"
	}
	inbox := filepath.Join(dir, "Inbox")
	mirror := filepath.Join(dir, "AndroidSync")
	for _, path := range []string{dir, inbox, mirror} {
		if err := os.MkdirAll(path, 0700); err != nil {
			return "", err
		}
		if err := os.Chmod(path, 0700); err != nil {
			return "", err
		}
		fi, err := os.Lstat(path)
		if err != nil {
			return "", err
		}
		if !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
			return "", errors.New("private app directory is not a regular directory")
		}
	}
	core, err := app.Start(app.Config{
		StateDir: dir, Name: name, ReceiveRoot: inbox,
		Platform: "android", SyncRoot: mirror,
	})
	if err != nil {
		return "", err
	}
	state.engine, state.dir = core, dir
	return core.URL(), nil
}

// URL returns a freshly issued single-use local UI login URL.
func URL() (string, error) {
	state.Lock()
	defer state.Unlock()
	if state.engine == nil {
		return "", errors.New("engine is not running")
	}
	return state.engine.URL(), nil
}

// Stop pauses networking. Received and staged data remain on the device.
func Stop() error {
	state.Lock()
	defer state.Unlock()
	if state.engine == nil {
		return nil
	}
	if state.mirrorOwner != nil {
		return errors.New("Android mirror operation is still active")
	}
	core := state.engine
	err := core.Close()
	state.engine, state.dir = nil, ""
	return err
}

// BeginMirrorOperation excludes concurrent peer sync reads/writes while the
// Android SAF adapter imports or exports its private folder mirror.
func BeginMirrorOperation() error {
	state.Lock()
	defer state.Unlock()
	if state.engine == nil {
		return errors.New("engine is not running")
	}
	if state.mirrorOwner != nil {
		return errors.New("mirror operation already active")
	}
	if err := state.engine.BeginNativeMirrorOperation(); err != nil {
		return err
	}
	state.mirrorOwner = state.engine
	return nil
}
func EndMirrorOperation() {
	state.Lock()
	defer state.Unlock()
	if state.mirrorOwner != nil {
		state.mirrorOwner.EndNativeMirrorOperation()
		state.mirrorOwner = nil
	}
}

// SetNativeAddresses accepts local IPv4 address hints from Android's own
// ConnectivityManager and NetworkInterface APIs. The core validates each.
func SetNativeAddresses(csv string) error {
	state.Lock()
	defer state.Unlock()
	if state.engine == nil {
		return errors.New("engine is not running")
	}
	if len(csv) > 1024 {
		return errors.New("native address list too long")
	}
	state.engine.SetNativeAddresses(strings.Split(csv, ","))
	return nil
}

// PublishPrivateFile performs atomic no-clobber publication from the fixed
// Android SAF staging directory into the app-owned mirror/history. The
// native adapter must already hold the exclusive mirror operation gate.
func PublishPrivateFile(stageBase, kind, relative string) error {
	state.Lock()
	defer state.Unlock()
	if state.engine == nil || state.mirrorOwner != state.engine {
		return errors.New("exclusive Android mirror operation required")
	}
	return publishPrivate(state.dir, stageBase, kind, relative)
}
