// Package mobile exposes the shared OfflineBridge engine to app-owned Android
// and iOS adapters. Directory grants and platform key protection stay native.
package mobile

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"offlinebridge/internal/app"
	"offlinebridge/internal/identity"
)

// SecretProtector wraps identity material using authenticated encryption.
// Native adapters keep their keys in AndroidKeyStore or the iOS Keychain.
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
	ctx         context.Context
	cancel      context.CancelFunc
}

// SetSecretProtector must run before Start on Android/iOS. No plaintext fallback.
func SetSecretProtector(p SecretProtector) error {
	if p == nil {
		return errors.New("secret protector required")
	}
	state.Lock()
	defer state.Unlock()
	if state.engine != nil {
		return errors.New("secret protector cannot change while running")
	}
	if runtime.GOOS != "android" && runtime.GOOS != "ios" {
		return errors.New("mobile secret protector is platform-specific")
	}
	if err := identity.SetSecretProtector(p.Protect, p.Unprotect); err != nil {
		return err
	}
	state.protector = p // keep the platform implementation alive while bound
	return nil
}

// Start loads or resumes one app-owned engine. dir is a private child of
// Android noBackupFilesDir or iOS Application Support, chosen by the native
// app (never by a web view or peer). The native parent must already exist.
func Start(dir, name string) (string, error) {
	state.Lock()
	defer state.Unlock()
	cfg, err := mobileConfig(runtime.GOOS, dir, name, state.protector != nil)
	if err != nil {
		return "", err
	}
	if state.engine != nil {
		if state.dir != cfg.StateDir {
			return "", errors.New("engine already running with different state")
		}
		return state.engine.URL(), nil
	}
	if err := preparePrivateDirs(cfg); err != nil {
		return "", err
	}
	if err := prepareMobileTransient(cfg.StateDir); err != nil {
		return "", err
	}
	core, err := app.Start(cfg)
	if err != nil {
		return "", err
	}
	state.engine, state.dir = core, cfg.StateDir
	state.ctx, state.cancel = context.WithCancel(context.Background())
	registerCopyCancellation(state.cancel)
	return core.URL(), nil
}

func mobileConfig(platform, dir, name string, protected bool) (app.Config, error) {
	cfg := app.Config{}
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || filepath.Dir(dir) == dir {
		return cfg, errors.New("private app state directory required")
	}
	cfg = app.Config{StateDir: dir, Name: name, ReceiveRoot: filepath.Join(dir, "Inbox"), Platform: platform}
	switch platform {
	case "android":
		if !protected {
			return app.Config{}, errors.New("Android KeyStore unavailable; cannot unlock device identity")
		}
		if cfg.Name == "" {
			cfg.Name = "Android"
		}
		cfg.SyncRoot = filepath.Join(dir, "AndroidSync")
	case "ios":
		if !protected {
			return app.Config{}, errors.New("iOS Keychain unavailable; cannot unlock device identity")
		}
		if cfg.Name == "" {
			cfg.Name = "iPhone or iPad"
		}
		cfg.SyncRoot = filepath.Join(dir, "AppleSync")
		// The app does not request Apple's restricted multicast entitlement.
		// Pairing uses user-initiated invitations over ordinary LAN TCP.
		cfg.DisableDiscovery = true
	default:
		return app.Config{}, errors.New("mobile engine requires iOS or Android")
	}
	return cfg, nil
}

// Pin each directory before changing mode. Do not chmod a target reached by a
// symlink. Do not walk sandbox ancestors which may permit traversal only.
func preparePrivateDirs(cfg app.Config) error {
	folders := []string{cfg.StateDir, cfg.ReceiveRoot, cfg.SyncRoot}
	if cfg.Platform == "ios" {
		folders = append(folders, filepath.Join(cfg.StateDir, "AppleStaging"), filepath.Join(cfg.StateDir, "AppleExports"))
	}
	for _, name := range folders {
		if err := os.Mkdir(name, 0700); err != nil && !os.IsExist(err) {
			return err
		}
		if err := protectDir(name); err != nil {
			return err
		}
	}
	return nil
}

func protectDir(name string) error {
	before, err := os.Lstat(name)
	if err != nil {
		return err
	}
	if !before.IsDir() || before.Mode()&os.ModeSymlink != 0 {
		return errors.New("private app directory is not a regular directory")
	}
	root, err := os.OpenRoot(name)
	if err != nil {
		return err
	}
	defer root.Close()
	fd, err := root.Open(".")
	if err != nil {
		return err
	}
	defer fd.Close()
	held, err := fd.Stat()
	if err != nil {
		return err
	}
	after, err := os.Lstat(name)
	if err != nil {
		return err
	}
	if !os.SameFile(before, held) || !os.SameFile(after, held) || !after.IsDir() || after.Mode()&os.ModeSymlink != 0 {
		return errors.New("private app directory changed while opening")
	}
	return fd.Chmod(0700)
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
		return errors.New("mobile mirror operation is still active")
	}
	state.cancel() // abort in-progress native copies before closing network listeners
	core := state.engine
	err := core.Close()
	state.engine, state.dir = nil, ""
	state.ctx, state.cancel = nil, nil
	registerCopyCancellation(nil)
	return err
}

// BeginMirrorOperation excludes concurrent peer sync reads/writes while the
// native Files or SAF adapter imports or exports its private folder mirror.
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

// SetNativeAddresses accepts local IPv4 interface hints from the native app.
// The core validates and bounds each address before advertising it.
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
// native staging directory into the app-owned mirror. The
// native adapter must already hold the exclusive mirror operation gate.
func PublishPrivateFile(stageBase, kind, relative string) error {
	state.Lock()
	defer state.Unlock()
	if state.engine == nil || state.mirrorOwner != state.engine {
		return errors.New("exclusive native mirror operation required")
	}
	return publishPrivate(state.dir, stageBase, kind, relative)
}
