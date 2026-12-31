//go:build android || ios

package transfer

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// Mobile apps can traverse OS-owned ancestors (e.g. Android /data/user/0)
// without having permission to READ those directory handles. The native app
// supplies its private state directory or a private child; Files/SAF paths
// are never resolved by this function. Verify leaf type, app UID and
// leaf identity without opening rootfs or reading any ancestor.
// This is ONLY a local trusted-base opener. Peer paths still use the same
// strict per-component childDir/regular checks and pinned Root operations.
func absoluteDirMobile(name string) (*os.Root, string, error) {
	if !filepath.IsAbs(name) || filepath.Clean(name) == string(filepath.Separator) {
		return nil, "", fmt.Errorf("%w: private absolute directory expected", ErrInvalid)
	}
	r, abs, err := privateLeafRoot(name)
	if err != nil {
		return nil, "", err
	}
	fi, err := r.Stat(".")
	if err != nil {
		r.Close()
		return nil, "", err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || int(st.Uid) != os.Geteuid() || fi.Mode().Perm()&0077 != 0 {
		r.Close()
		return nil, "", fmt.Errorf("%w: mobile app-private directory ownership or permissions differ", ErrUnsafe)
	}
	return r, abs, nil
}
