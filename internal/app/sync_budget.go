package app

import (
	"context"
	"errors"
	"net"
	"net/http"
	"time"
)

// A folder compare must hash its authorized tree and a reverse offer must
// privately stage/hash all selected bytes BEFORE writing response headers.
// The generic 30s peer response-header timer is for short control requests;
// it must not silently cut these admitted operations short. Keep the original
// two-minute server WORK cap; allow a bounded extra interval to return its
// result. The enclosing manual/automatic operation and the scoped grant
// context can still cancel earlier. Bulk budgets remain deliberately finite.
type syncWorkBudget struct {
	work          time.Duration
	responseGrace time.Duration
	clientGrace   time.Duration
}

var folderWorkBudget = syncWorkBudget{
	work:          2 * time.Minute,
	responseGrace: 15 * time.Second,
	clientGrace:   30 * time.Second,
}

// The client is newly created by peerClient; TLS identity checks, redirect
// denial, dial/handshake limits and concurrency limits remain unchanged.
// Only the expensive registered routes use this configuration.
func configureSyncWorkClient(c *http.Client, b syncWorkBudget) *http.Client {
	t := c.Transport.(*http.Transport)
	t.ResponseHeaderTimeout = b.work + b.responseGrace
	c.Timeout = b.work + b.clientGrace
	return c
}
func (a *App) syncWorkClient(peer string) *http.Client {
	return configureSyncWorkClient(a.peerClient(peer), folderWorkBudget)
}

// Called only after the body is decoded, the peer/current grant checked and
// the bounded indexing/staging admission acquired. Do not extend body-read
// deadlines or any unrelated peer route. Stop/wait for the cancellation
// hook before the handler returns so a reused connection cannot inherit a
// late write deadline. A revoked request may not continue streaming its
// manifest while the other side stops reading.
func beginSyncWork(parent context.Context, w http.ResponseWriter, b syncWorkBudget) (context.Context, func()) {
	ctrl := http.NewResponseController(w)
	_ = ctrl.SetWriteDeadline(time.Now().Add(b.work + b.responseGrace))
	ctx, cancel := context.WithTimeout(parent, b.work)
	hookDone := make(chan struct{})
	stopHook := context.AfterFunc(parent, func() {
		_ = ctrl.SetWriteDeadline(time.Now())
		close(hookDone)
	})
	return ctx, func() {
		if !stopHook() {
			<-hookDone
		}
		cancel()
	}
}

const syncWorkTimeoutMessage = "Synchronization limit exceeded: verified folder work did not finish within the time budget. Choose a smaller linked folder or use matching exclusions on both devices."
const syncPeerWaitMessage = "The peer did not confirm verified folder work within the allowed wait. Check Activity and the connection; for a large folder use a smaller link or matching exclusions before reviewing again."

// Preserve DeadlineExceeded for cancellation/control flow while presenting a
// specific, path-free explanation to the local user or authenticated peer.
type syncBudgetError struct {
	message string
	cause   error
}

func (e *syncBudgetError) Error() string { return e.message }
func (e *syncBudgetError) Unwrap() error { return e.cause }

var errSyncWorkTimeout = &syncBudgetError{syncWorkTimeoutMessage, context.DeadlineExceeded}

func syncWorkFailure(ctx context.Context, err error) error {
	if err != nil && (errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded)) {
		return errSyncWorkTimeout
	}
	return err
}

// A remote/network timeout is ambiguous; never claim the peer performed no
// work. Confirmed partial receipts still pass through the existing API, and
// revocation cancellation is not rewritten as a timeout.
func syncPeerWaitFailure(ctx context.Context, err error) error {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
		return err
	}
	var timeout net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &timeout) && timeout.Timeout()) {
		return &syncBudgetError{syncPeerWaitMessage, err}
	}
	return err
}
