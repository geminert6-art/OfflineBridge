//go:build android || ios

package app

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// Native Android and iOS wrappers choose these app-private paths. addProfile and
// approveReceive never accept an arbitrary filesystem tree from the WebView or
// a peer. Do not read/list "/" or resolve protected OS-owned ancestors:
// Android commonly grants execute-only traversal to application UID directories.
// Peer-relative children still use pinned directory handles and no-follow opens.
func validateLocalRootParentsMobile(path string, prior fs.FileInfo) error {
	if !filepath.IsAbs(path) || prior == nil || !prior.IsDir() || prior.Mode()&os.ModeSymlink != 0 {
		return errors.New("invalid mobile private directory")
	}
	r, e := os.OpenRoot(path)
	if e != nil {
		return e
	}
	defer r.Close()
	current, e := r.Stat(".")
	if e != nil {
		return e
	}
	again, e := os.Lstat(path)
	if e != nil {
		return e
	}
	if !current.IsDir() || !again.IsDir() || again.Mode()&os.ModeSymlink != 0 || !os.SameFile(prior, current) || !os.SameFile(current, again) {
		return errors.New("selected private directory changed")
	}
	return nil
}
