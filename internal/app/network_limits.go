package app

import (
	"context"
	"io"
	"net"
	"net/http"
	"sync"
	"time"
)

// Limit total sockets before TLS handshake; this bounds a hostile or faulty
// LAN client's ability to allocate unbounded connection goroutines.
type limitedListener struct {
	net.Listener
	slots chan struct{}
	done  chan struct{}
	once  sync.Once
}
type limitedConn struct {
	net.Conn
	release func()
	once    sync.Once
}

func limitListener(l net.Listener, n int) net.Listener {
	return &limitedListener{Listener: l, slots: make(chan struct{}, n), done: make(chan struct{})}
}
func (l *limitedListener) Accept() (net.Conn, error) {
	select {
	case l.slots <- struct{}{}:
	case <-l.done:
		return nil, net.ErrClosed
	}
	c, err := l.Listener.Accept()
	if err != nil {
		<-l.slots
		return nil, err
	}
	return &limitedConn{Conn: c, release: func() { <-l.slots }}, nil
}
func (l *limitedListener) Close() error {
	l.once.Do(func() { close(l.done) })
	return l.Listener.Close()
}
func (c *limitedConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(c.release)
	return err
}

type profileReq struct {
	automatic bool
	cancel    func()
}
type closingProfile struct{ all, automatic int }

// Register profile-specific work before acquiring the long-running read gate.
// Mode withdrawal cancels background work only; removing a folder link cancels
// all work for that grant. Underlying connection read deadlines wake a slow
// body; local disk/index work must cooperate with the derived context.
func (a *App) beginProfileRequest(id string, automatic bool, w http.ResponseWriter, r *http.Request) (context.Context, func(), bool) {
	a.requestMu.Lock()
	defer a.requestMu.Unlock()
	closing := a.profileClosing[id]
	if closing.all > 0 || automatic && closing.automatic > 0 {
		return nil, nil, false
	}
	if a.profileRequests == nil {
		a.profileRequests = map[string]map[string]profileReq{}
	}
	if a.profileRequests[id] == nil {
		a.profileRequests[id] = map[string]profileReq{}
	}
	if len(a.profileRequests[id]) >= 12 {
		return nil, nil, false
	}
	ctx, cancel := context.WithCancel(r.Context())
	key := randomID()
	a.profileRequests[id][key] = profileReq{automatic: automatic, cancel: func() { cancel(); _ = http.NewResponseController(w).SetReadDeadline(time.Now()) }}
	var once sync.Once
	done := func() {
		once.Do(func() {
			cancel()
			a.requestMu.Lock()
			delete(a.profileRequests[id], key)
			if len(a.profileRequests[id]) == 0 {
				delete(a.profileRequests, id)
			}
			a.requestMu.Unlock()
		})
	}
	return ctx, done, true
}
func (a *App) beginProfileClose(id string, automaticOnly bool) func() {
	a.requestMu.Lock()
	if a.profileClosing == nil {
		a.profileClosing = map[string]closingProfile{}
	}
	closing := a.profileClosing[id]
	if automaticOnly {
		closing.automatic++
	} else {
		closing.all++
	}
	a.profileClosing[id] = closing
	for _, r := range a.profileRequests[id] {
		if !automaticOnly || r.automatic {
			r.cancel()
		}
	}
	a.requestMu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			a.requestMu.Lock()
			defer a.requestMu.Unlock()
			closing := a.profileClosing[id]
			if automaticOnly {
				closing.automatic--
			} else {
				closing.all--
			}
			if closing.all == 0 && closing.automatic == 0 {
				delete(a.profileClosing, id)
			} else {
				a.profileClosing[id] = closing
			}
		})
	}
}
func (a *App) cancelAllNetworkRequests() {
	a.requestMu.Lock()
	defer a.requestMu.Unlock()
	for _, requests := range a.peerRequests {
		for _, cancel := range requests {
			cancel()
		}
	}
	for _, requests := range a.profileRequests {
		for _, r := range requests {
			r.cancel()
		}
	}
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (c contextReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := c.r.Read(p)
	if err == nil && c.ctx.Err() != nil {
		err = context.Canceled
	}
	return n, err
}
