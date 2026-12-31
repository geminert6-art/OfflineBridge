package app

import (
	"offlinebridge/internal/syncplan"
	"path/filepath"
)

// Both native mobile wrappers own an app-private Inbox and a single sync
// mirror. Browser and peer requests may not select arbitrary storage paths.
func mobileSandbox(platform string) bool { return platform == "android" || platform == "ios" }

// iOS can move a container intact on application update. Rebind only a
// still-enabled grant issued to the precise previous private mirror and only
// if the newly supplied private mirror is demonstrably the SAME filesystem
// object. An external path, cloned/restored mirror, disabled grant or changed
// inode is not a new permission. Never rewrite a transfer's saved approval.
func (a *App) constrainMobileRoots() {
	cfg := a.cfg
	prevInbox := a.disk.Settings.ReceiveRoot
	a.disk.Settings.ReceiveRoot = cfg.ReceiveRoot
	oldMirror, currentID := "", ""
	if cfg.Platform == "ios" && prevInbox != cfg.ReceiveRoot && filepath.IsAbs(prevInbox) &&
		filepath.Clean(prevInbox) == prevInbox && filepath.Base(prevInbox) == "Inbox" &&
		cfg.SyncRoot == filepath.Join(cfg.StateDir, "AppleSync") {
		oldMirror = filepath.Join(filepath.Dir(prevInbox), "AppleSync")
		if safe, e := canonicalRoot(cfg.SyncRoot); e == nil && safe == cfg.SyncRoot {
			if id, e := syncplan.DirectoryIdentity(safe); e == nil {
				currentID = id
			}
		}
	}
	for id, p := range a.disk.Profiles {
		if cfg.SyncRoot != "" && filepath.Clean(p.Root) == filepath.Clean(cfg.SyncRoot) {
			continue
		}
		if oldMirror != "" && p.Root == oldMirror && p.Enabled && currentID != "" && p.RootIdentity == currentID {
			p.Root = cfg.SyncRoot
		} else {
			p.Enabled = false
		}
		a.disk.Profiles[id] = p
	}
}
