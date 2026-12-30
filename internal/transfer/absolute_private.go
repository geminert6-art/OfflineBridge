package transfer

import (
	"fmt"
	"os"
	"path/filepath"
)

// Open a trusted base by its leaf, without requiring READ or even getattr
// access on OS-controlled ancestry. Used by Android only; compiled on
// desktop so tests can exercise execute-only ancestry and alias handling.
// The native caller must provide one consistent absolute path spelling for
// its private state/inbox/mirror roots. Never use this for a peer-provided
// path or to relax the peer-relative directory/filename checks.
func privateLeafRoot(name string) (*os.Root, string, error) {
	abs := filepath.Clean(name)
	if !filepath.IsAbs(abs) || abs == filepath.VolumeName(abs)+string(os.PathSeparator) {
		return nil, "", fmt.Errorf("%w: private base must be absolute and not volume root", ErrInvalid)
	}
	before, err := os.Lstat(abs)
	if err != nil {
		return nil, "", err
	}
	if !before.IsDir() || linkLike(before) {
		return nil, "", fmt.Errorf("%w: private base leaf is linked or not directory", ErrUnsafe)
	}
	r, err := os.OpenRoot(abs)
	if err != nil {
		return nil, "", err
	}
	opened, err := r.Stat(".")
	after, check := os.Lstat(abs)
	if err != nil || check != nil || !opened.IsDir() || !after.IsDir() || linkLike(after) || !os.SameFile(before, opened) || !os.SameFile(opened, after) {
		r.Close()
		return nil, "", fmt.Errorf("%w: private base changed on open", ErrUnsafe)
	}
	return r, abs, nil
}
