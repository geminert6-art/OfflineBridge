//go:build ios

package mobile

import (
	"context"
	"errors"
	"sync"
)

func publishPrivate(dir, stageBase, kind, relative string) error {
	return publishApplePrivate(dir, stageBase, kind, relative)
}

func prepareMobileTransient(dir string) error { return sweepAppleTransient(dir) }

// CopyForExport returns the path to a stable, bounded copy of a single regular
// file in the iOS Inbox or mirror for the native Files export picker. The only
// accepted kinds are "inbox" and "mirror". Select the relative name natively;
// do not expose this function, path, or any engine credential to web content.
// Hold BeginMirrorOperation until CopyForExport returns for a mirror source.
// Call ReleaseExport on either picker completion or cancellation.
func CopyForExport(kind, relative string) (string, error) {
	state.Lock()
	if state.engine == nil || (kind == "mirror" && state.mirrorOwner != state.engine) {
		state.Unlock()
		return "", errors.New("running engine and appropriate private folder access required")
	}
	ctx, dir := state.ctx, state.dir
	state.Unlock()
	return copyAppleForExport(ctx, dir, kind, relative)
}

// ReleaseExport removes only a disposable copy previously returned by
// CopyForExport. It is safe to call after Stop and never deletes originals.
func ReleaseExport(copyPath string) error { return releaseAppleCopy(copyPath) }

// Separate from the engine/IO queue: scene suspension must be able to cut a
// very large snapshot short while Stop is queued behind its picker operation.
var appleCopyLifecycle struct {
	sync.Mutex
	cancel context.CancelFunc
}

func registerCopyCancellation(cancel context.CancelFunc) {
	appleCopyLifecycle.Lock()
	appleCopyLifecycle.cancel = cancel
	appleCopyLifecycle.Unlock()
}

// CancelExportCopies interrupts snapshot copying when iOS backgrounds the
// scene. It does not delete previously presented Files picker copies. The next
// full Stop/Start creates a fresh native session.
func CancelExportCopies() {
	appleCopyLifecycle.Lock()
	cancel := appleCopyLifecycle.cancel
	appleCopyLifecycle.Unlock()
	if cancel != nil {
		cancel()
	}
}
