// Package app integrates the separately tested identity, transfer and sync
// engines. Peer HTTPS and the loopback-only user interface are distinct.
package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"offlinebridge/internal/identity"
	"offlinebridge/internal/syncplan"
	"offlinebridge/internal/transfer"
	"offlinebridge/web"
)

const Version = "1.0.0-rc.1"
const maxJSON = 4 << 20
const chunkSize = 4 << 20
const maxStage = int64(64) << 30

type Config struct {
	StateDir, Name, ReceiveRoot, Platform, SyncRoot, ListenAddr string
	DisableDiscovery                                            bool
}

type Settings struct {
	DeviceName   string `json:"deviceName"`
	Discovery    bool   `json:"discovery"`
	ReceiveRoot  string `json:"receiveRoot"`
	Theme        string `json:"theme"`
	SendLimitKiB int    `json:"sendLimitKiB"`
}
type PeerView struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Address  string    `json:"address"`
	Online   bool      `json:"online"`
	Trusted  bool      `json:"trusted"`
	LastSeen time.Time `json:"lastSeen"`
}
type PairRequest struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Address   string    `json:"address"`
	Status    string    `json:"status"`
	Direction string    `json:"direction"`
	RequestID string    `json:"-"`
	Attempt   string    `json:"-"`
	Expiry    time.Time `json:"-"`
}
type Stage struct {
	ID        string    `json:"id"`
	Path      string    `json:"path"`
	Size      int64     `json:"size"`
	SHA256    string    `json:"sha256"`
	Group     string    `json:"group,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}
type SendJob struct {
	FilterDigest  string                       `json:"filterDigest,omitempty"`
	ID            string                       `json:"id"`
	PeerID        string                       `json:"peerId"`
	RemoteID      string                       `json:"remoteId,omitempty"`
	Status        string                       `json:"status"`
	Direction     string                       `json:"direction"`
	Files         []transfer.File              `json:"files"`
	Progress      map[string]transfer.Progress `json:"progress"`
	Error         string                       `json:"error,omitempty"`
	CreatedAt     time.Time                    `json:"createdAt"`
	UpdatedAt     time.Time                    `json:"updatedAt"`
	StageIDs      []string                     `json:"-"`
	SourceRoot    string                       `json:"-"`
	Profile       string                       `json:"profile,omitempty"`
	ProfileID     string                       `json:"profileId,omitempty"`
	RemoteGrantID string                       `json:"remoteGrantId,omitempty"`
	Auto          *AutoSendPermit              `json:"auto,omitempty"`
	Ancestors     map[string]*syncplan.File    `json:"ancestors,omitempty"`
}
type Profile struct {
	Exclusions    []string  `json:"exclusions,omitempty"`
	FilterDigest  string    `json:"filterDigest,omitempty"`
	RootIdentity  string    `json:"rootIdentity,omitempty"`
	AutoMode      string    `json:"autoMode,omitempty"`
	AutoEpoch     string    `json:"autoEpoch,omitempty"`
	RemoteGrantID string    `json:"remoteGrantId,omitempty"`
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	PeerID        string    `json:"peerId"`
	Root          string    `json:"root"`
	Enabled       bool      `json:"enabled"`
	LastSync      time.Time `json:"lastSync"`
}
type SyncAncestorPair struct {
	Sender   *syncplan.File `json:"sender"`
	Receiver *syncplan.File `json:"receiver"`
}
type diskState struct {
	Version            int
	Settings           Settings
	Addresses          map[string]string
	Stages             map[string]Stage
	Jobs               map[string]diskJob
	Profiles           map[string]Profile
	SyncOffers         map[string]string
	SyncSourceGrants   map[string]string
	SyncAncestors      map[string]map[string]SyncAncestorPair
	SyncAncestorDigest map[string]string
	DiscardedSync      map[string]bool
	AppliedSync        map[string]bool
	AutoOffers         map[string]AutoOfferPermit
	OfferKeys          map[string]string
	RetiredOfferKeys   map[string]time.Time
}
type diskJob struct {
	SendJob
	StageIDs   []string `json:"stageIDs,omitempty"`
	SourceRoot string   `json:"sourceRoot,omitempty"`
}
type App struct {
	cfg                             Config
	id                              *identity.Store
	rx                              *transfer.Manager
	ctx                             context.Context
	cancel                          context.CancelFunc
	mu                              sync.Mutex
	peerGate                        sync.RWMutex
	syncGate                        sync.RWMutex
	requestMu                       sync.Mutex
	peerRequests                    map[string]map[string]func()
	profileRequests                 map[string]map[string]profileReq
	profileClosing                  map[string]closingProfile
	revoking                        map[string]bool
	mirrorMu                        sync.Mutex
	autoMu                          sync.Mutex
	idle                            syncIdleState
	checkpointRevisions             sync.Map
	localRecoveries                 map[string]localRecoveryGrant
	autoSessions                    map[string]*autoSession
	autoStatus                      map[string]AutoStatus
	autoRunning                     map[string]bool
	autoOfferRunning                map[string]bool
	autoBlocked                     map[string]string
	mirrorHeld                      bool
	nativeAddrMu                    sync.RWMutex
	nativeAddresses                 []string
	handlerMu                       sync.Mutex
	closing                         bool
	handlerWG                       sync.WaitGroup
	stageActive, stageReservedCount int
	stageReservedBytes              int64
	disk                            diskState
	pairing                         map[string]PairRequest
	nearby                          map[string]PeerView
	seen                            map[string]time.Time
	boot                            map[string]time.Time
	sessions                        map[string]time.Time
	running                         map[string]context.CancelFunc
	previews                        map[string]syncPreview
	local, lan                      *http.Server
	localListener, lanListener      net.Listener
	localOrigin                     string
	lanPort                         int
	discoveryWake                   chan struct{}
	discoveryState                  string
	pingCursor                      int
	closeOnce                       sync.Once
	wg                              sync.WaitGroup
}

func randomID() string {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		panic("crypto/rand failed")
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func Start(cfg Config) (*App, error) {
	if cfg.Platform == "" {
		cfg.Platform = runtime.GOOS
	}
	// The shipped iOS target does not request the restricted raw multicast
	// entitlement. Unicast LAN invitations still work after local network consent.
	if cfg.Platform == "ios" {
		cfg.DisableDiscovery = true
	}
	if cfg.Name == "" {
		cfg.Name = "OfflineBridge device"
		if h, e := os.Hostname(); e == nil && h != "" && len(h) < 100 {
			cfg.Name = h
		}
	}
	if cfg.StateDir == "" {
		return nil, errors.New("state directory required")
	}
	var err error
	cfg.StateDir, err = filepath.Abs(cfg.StateDir)
	if err != nil {
		return nil, err
	}
	if cfg.Platform == "ios" {
		// Only native Files pickers handle external URLs. The engine has no
		// permission to receive into, expose or link an arbitrary user tree.
		inbox, mirror := filepath.Join(cfg.StateDir, "Inbox"), filepath.Join(cfg.StateDir, "AppleSync")
		if (cfg.ReceiveRoot != "" && cfg.ReceiveRoot != inbox) || (cfg.SyncRoot != "" && cfg.SyncRoot != mirror) {
			return nil, errors.New("iOS requires its private Inbox and AppleSync directories")
		}
		cfg.ReceiveRoot, cfg.SyncRoot = inbox, mirror
	}
	if cfg.ReceiveRoot == "" {
		cfg.ReceiveRoot = filepath.Join(cfg.StateDir, "Inbox")
	}
	cfg.ReceiveRoot, err = filepath.Abs(cfg.ReceiveRoot)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(cfg.StateDir, 0700); err != nil {
		return nil, err
	}
	if err = os.MkdirAll(cfg.ReceiveRoot, 0700); err != nil {
		return nil, err
	}
	if cfg.SyncRoot != "" {
		cfg.SyncRoot, err = filepath.Abs(cfg.SyncRoot)
		if err != nil {
			return nil, err
		}
		if err = os.MkdirAll(cfg.SyncRoot, 0700); err != nil {
			return nil, err
		}
	}
	for _, name := range []string{"staging", "sync-incoming", "checkpoints", "versions"} {
		if err = os.MkdirAll(filepath.Join(cfg.StateDir, name), 0700); err != nil {
			return nil, err
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	a := &App{cfg: cfg, ctx: ctx, cancel: cancel, pairing: map[string]PairRequest{}, nearby: map[string]PeerView{}, seen: map[string]time.Time{}, boot: map[string]time.Time{}, sessions: map[string]time.Time{}, running: map[string]context.CancelFunc{}, previews: map[string]syncPreview{}}
	a.disk = diskState{Version: 1, Settings: Settings{DeviceName: cfg.Name, Discovery: !cfg.DisableDiscovery, ReceiveRoot: cfg.ReceiveRoot, Theme: "system"}}
	a.rx, err = transfer.Open(filepath.Join(cfg.StateDir, "receiving"))
	if err != nil {
		cancel()
		return nil, err
	}
	ready := false
	defer func() {
		if !ready {
			_ = a.rx.Close()
		}
	}()
	if err = a.load(); err != nil {
		cancel()
		return nil, err
	}
	if err = a.recoverReceiptPins(); err != nil {
		cancel()
		return nil, fmt.Errorf("recover protected receipts: %w", err)
	}
	if err = a.cleanStagingAfterRestart(); err != nil {
		cancel()
		return nil, fmt.Errorf("recover private staging: %w", err)
	}
	if mobileSandbox(cfg.Platform) {
		a.constrainMobileRoots()
	}
	if cfg.DisableDiscovery {
		a.disk.Settings.Discovery = false
	}
	a.id, err = identity.Open(filepath.Join(cfg.StateDir, "identity"), a.disk.Settings.DeviceName)
	if err != nil {
		cancel()
		return nil, err
	}
	if cfg.ListenAddr == "" {
		cfg.ListenAddr = ":0"
	}
	a.lanListener, err = net.Listen("tcp", cfg.ListenAddr)
	if err != nil {
		cancel()
		return nil, err
	}
	a.lanPort = a.lanListener.Addr().(*net.TCPAddr).Port
	a.lanListener = limitListener(a.lanListener, 64)
	a.localListener, err = net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		a.lanListener.Close()
		cancel()
		return nil, err
	}
	a.localOrigin = "http://" + a.localListener.Addr().String()
	a.localListener = limitListener(a.localListener, 32)
	a.lan = &http.Server{Handler: http.HandlerFunc(a.handlePeer), TLSConfig: a.id.ServerTLS(), ReadHeaderTimeout: 8 * time.Second, ReadTimeout: 2 * time.Minute, WriteTimeout: 2 * time.Minute, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10}
	a.local = &http.Server{Handler: http.HandlerFunc(a.handleLocal), ReadHeaderTimeout: 8 * time.Second, IdleTimeout: 45 * time.Second, MaxHeaderBytes: 24 << 10}
	a.wg.Add(2)
	go func() { defer a.wg.Done(); _ = a.lan.ServeTLS(a.lanListener, "", "") }()
	go func() { defer a.wg.Done(); _ = a.local.Serve(a.localListener) }()
	a.startDiscovery()
	a.mu.Lock()
	for jobID, d := range a.disk.Jobs {
		if d.Status == "sending" || d.Status == "waiting" || d.Status == "queued" || d.Status == "reconnecting" {
			d.Status = "paused"
			d.Error = "Interrupted. Retry to resume."
			d.UpdatedAt = time.Now()
			a.disk.Jobs[jobID] = d
		}
	}
	err = a.saveLocked()
	a.mu.Unlock()
	if err != nil {
		_ = a.Close()
		return nil, fmt.Errorf("save startup state: %w", err)
	}
	a.startBackground()
	ready = true
	return a, nil
}
func (a *App) URL() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	for key, expiry := range a.boot {
		if now.After(expiry) {
			delete(a.boot, key)
		}
	}
	if len(a.boot) > 32 {
		a.boot = map[string]time.Time{}
	}
	token := randomID()
	a.boot[token] = now.Add(5 * time.Minute)
	return a.localOrigin + "/?open=" + token
}
func (a *App) PeerAddress() string {
	addresses := a.addresses()
	if len(addresses) == 0 {
		return fmt.Sprintf("127.0.0.1:%d", a.lanPort)
	}
	return addresses[0]
}
func (a *App) LocalDevice() identity.Device { return a.id.Local() }
func (a *App) Close() error {
	a.closeOnce.Do(func() {
		a.handlerMu.Lock()
		a.closing = true
		a.handlerMu.Unlock()
		a.cancel()
		a.cancelAllNetworkRequests()

		ctx, done := context.WithTimeout(context.Background(), 5*time.Second)
		defer done()
		_ = a.local.Shutdown(ctx)
		_ = a.lan.Shutdown(ctx)
		_ = a.local.Close()
		_ = a.lan.Close()
		a.handlerWG.Wait()
		a.wg.Wait()
		_ = a.rx.Close()
	})
	return nil
}
func (a *App) load() error {
	path := filepath.Join(a.cfg.StateDir, "state.json")
	f, err := os.Open(path)
	var b []byte
	if err == nil {
		b, err = io.ReadAll(io.LimitReader(f, (32<<20)+1))
		f.Close()
	}
	if err == nil {
		if len(b) > 32<<20 {
			return errors.New("state file too large")
		}
		if err = json.Unmarshal(b, &a.disk); err != nil {
			return fmt.Errorf("state is invalid: %w", err)
		}
		if a.disk.Version != 1 {
			return errors.New("state version not supported")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if a.disk.Addresses == nil {
		a.disk.Addresses = map[string]string{}
	}
	if a.disk.Stages == nil {
		a.disk.Stages = map[string]Stage{}
	}
	if a.disk.Jobs == nil {
		a.disk.Jobs = map[string]diskJob{}
	}
	if a.disk.Profiles == nil {
		a.disk.Profiles = map[string]Profile{}
	}
	if a.disk.SyncOffers == nil {
		a.disk.SyncOffers = map[string]string{}
	}
	if a.disk.SyncAncestors == nil {
		a.disk.SyncAncestors = map[string]map[string]SyncAncestorPair{}
	}
	if a.disk.SyncAncestorDigest == nil {
		a.disk.SyncAncestorDigest = map[string]string{}
	}
	if a.disk.SyncSourceGrants == nil {
		a.disk.SyncSourceGrants = map[string]string{}
	}
	if a.disk.DiscardedSync == nil {
		a.disk.DiscardedSync = map[string]bool{}
	}
	if a.disk.AutoOffers == nil {
		a.disk.AutoOffers = map[string]AutoOfferPermit{}
	}
	if a.disk.AppliedSync == nil {
		a.disk.AppliedSync = map[string]bool{}
	}
	if a.disk.RetiredOfferKeys == nil {
		a.disk.RetiredOfferKeys = map[string]time.Time{}
	}
	if a.disk.OfferKeys == nil {
		a.disk.OfferKeys = map[string]string{}
	}
	for id, p := range a.disk.Profiles {
		if p.AutoMode != "review" && p.AutoMode != "safe" {
			p.AutoMode = "off"
		}
		if !validGrantWire(p.AutoEpoch) {
			p.AutoEpoch = randomID()
		}
		a.disk.Profiles[id] = p
	}
	if a.disk.Settings.DeviceName == "" {
		a.disk.Settings.DeviceName = a.cfg.Name
	}
	if a.disk.Settings.ReceiveRoot == "" {
		a.disk.Settings.ReceiveRoot = a.cfg.ReceiveRoot
	}
	if a.disk.Settings.Theme == "" {
		a.disk.Settings.Theme = "system"
	}
	return nil
}
func (a *App) saveLocked() error {
	removed := a.compactOutgoingLocked()
	saved := false
	defer func() {
		if !saved {
			for id, j := range removed {
				a.disk.Jobs[id] = j
			}
		}
	}()

	b, err := json.MarshalIndent(a.disk, "", " ")
	if err != nil {
		return err
	}
	if len(b) > 32<<20 {
		return errors.New("local history metadata limit; clear finished staging/history before retrying")
	}
	f, err := os.CreateTemp(a.cfg.StateDir, ".state-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if _, err = f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	err = os.Rename(name, filepath.Join(a.cfg.StateDir, "state.json"))
	saved = err == nil
	return err
}
func (a *App) addresses() []string {
	addresses := []string{}
	a.nativeAddrMu.RLock()
	for _, ip := range a.nativeAddresses {
		addresses = append(addresses, net.JoinHostPort(ip, fmt.Sprint(a.lanPort)))
	}
	a.nativeAddrMu.RUnlock()
	if !mobileSandbox(a.cfg.Platform) {
		interfaces, _ := net.Interfaces()
		for _, iface := range interfaces {
			if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
				continue
			}
			addrs, _ := iface.Addrs()
			for _, addr := range addrs {
				ip, _, err := net.ParseCIDR(addr.String())
				if err != nil {
					continue
				}
				p, ok := netip.AddrFromSlice(ip)
				if !ok {
					continue
				}
				p = p.Unmap()
				if !p.Is4() || !p.IsPrivate() {
					continue
				}
				addresses = append(addresses, net.JoinHostPort(p.String(), fmt.Sprint(a.lanPort)))
			}
		}
	}
	sort.Strings(addresses)
	unique := addresses[:0]
	for _, v := range addresses {
		if len(unique) == 0 || unique[len(unique)-1] != v {
			unique = append(unique, v)
		}
	}
	addresses = unique
	// Explicit loopback bind is useful for disposable two-peer tests.
	if tcp, ok := a.lanListener.Addr().(*net.TCPAddr); ok && tcp.IP.IsLoopback() {
		return []string{net.JoinHostPort("127.0.0.1", fmt.Sprint(a.lanPort))}
	}
	addresses = append(addresses, net.JoinHostPort("127.0.0.1", fmt.Sprint(a.lanPort)))
	return addresses
}
func validAddress(address string) bool {
	host, port, err := net.SplitHostPort(address)
	if err != nil || port == "" {
		return false
	}
	p, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	p = p.Unmap()
	if !p.IsPrivate() && !p.IsLoopback() && !p.IsLinkLocalUnicast() {
		return false
	}
	// Reject a service-name port and unusual inputs.
	var n int
	if _, err = fmt.Sscanf(port, "%d", &n); err != nil || n < 1 || n > 65535 || fmt.Sprint(n) != port {
		return false
	}
	return true
}
func sameHost(address, remote string) bool {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return false
	}
	theirHost, _, err := net.SplitHostPort(remote)
	if err != nil {
		return false
	}
	x, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	y, err := netip.ParseAddr(theirHost)
	if err != nil {
		return false
	}
	return x.Unmap() == y.Unmap()
}
func readJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		return errors.New("JSON content type required")
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxJSON)
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return errors.New("JSON exceeds limit or could not be read")
	}
	return decodeStrict(raw, dst, true)
}

// Reject duplicate object keys and pathological nesting before decoding into
// structs. Never interpret different fields across two JSON implementations.
func decodeStrict(raw []byte, dst any, disallowUnknown bool) error {
	if len(raw) > maxJSON {
		return errors.New("JSON exceeds limit")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var value func(int) error
	value = func(depth int) error {
		if depth > 64 {
			return errors.New("JSON nesting exceeds limit")
		}
		token, e := d.Token()
		if e != nil {
			return e
		}
		if delim, ok := token.(json.Delim); ok {
			switch delim {
			case '{':
				keys := map[string]bool{}
				for d.More() {
					k, e := d.Token()
					if e != nil {
						return e
					}
					key, ok := k.(string)
					if !ok {
						return errors.New("invalid JSON field")
					}
					folded := foldJSONKey(key)
					if keys[folded] {
						return errors.New("duplicate or case-ambiguous JSON field")
					}
					keys[folded] = true
					if e = value(depth + 1); e != nil {
						return e
					}
				}
				t, e := d.Token()
				if e != nil || t != json.Delim('}') {
					return errors.New("invalid JSON object")
				}
			case '[':
				for d.More() {
					if e := value(depth + 1); e != nil {
						return e
					}
				}
				t, e := d.Token()
				if e != nil || t != json.Delim(']') {
					return errors.New("invalid JSON array")
				}
			default:
				return errors.New("unexpected JSON delimiter")
			}
		}
		return nil
	}
	if err := value(0); err != nil {
		return errors.New("invalid JSON: " + err.Error())
	}
	if _, err := d.Token(); err != io.EOF {
		return errors.New("unexpected trailing JSON")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if disallowUnknown {
		dec.DisallowUnknownFields()
	}
	if err := dec.Decode(dst); err != nil {
		return errors.New("invalid JSON: " + err.Error())
	}
	return nil
}
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
func method(w http.ResponseWriter, r *http.Request, expected string) bool {
	if r.Method != expected {
		w.Header().Set("Allow", expected)
		fail(w, http.StatusMethodNotAllowed, errors.New("method not allowed"))
		return false
	}
	return true
}
func (a *App) cookieName() string {
	return "ob_session_" + strings.ReplaceAll(strings.TrimPrefix(a.localOrigin, "http://"), ":", "_")
}
func (a *App) localAuth(r *http.Request) bool {
	cookie, err := r.Cookie(a.cookieName())
	if err != nil {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	expiry, ok := a.sessions[cookie.Value]
	if !ok || time.Now().After(expiry) {
		delete(a.sessions, cookie.Value)
		return false
	}
	return true
}
func (a *App) handleLocal(w http.ResponseWriter, r *http.Request) {
	if !a.beginHandler() {
		fail(w, 503, errors.New("OfflineBridge shutting down"))
		return
	}
	defer a.handlerWG.Done()
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self'; connect-src 'self'; object-src 'none'; frame-src 'none'; child-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
	w.Header().Set("Permissions-Policy", "camera=(self), microphone=(), geolocation=()")
	w.Header().Set("Cache-Control", "no-store")
	if r.Host != strings.TrimPrefix(a.localOrigin, "http://") {
		fail(w, 403, errors.New("unexpected host"))
		return
	}
	if r.URL.Path == "/" && r.Method == "GET" && r.URL.Query().Get("open") != "" {
		token := r.URL.Query().Get("open")
		a.mu.Lock()
		expiry, ok := a.boot[token]
		delete(a.boot, token)
		if ok && time.Now().Before(expiry) {
			for key, exp := range a.sessions {
				if time.Now().After(exp) {
					delete(a.sessions, key)
				}
			}
			if len(a.sessions) >= 64 {
				a.sessions = map[string]time.Time{}
			}
			session := randomID()
			a.sessions[session] = time.Now().Add(7 * 24 * time.Hour)
			a.mu.Unlock()
			http.SetCookie(w, &http.Cookie{Name: a.cookieName(), Value: session, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: 86400 * 7})
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		a.mu.Unlock()
		fail(w, 403, errors.New("launch link expired; reopen OfflineBridge"))
		return
	}
	if !a.localAuth(r) {
		fail(w, 401, errors.New("Open OfflineBridge from its launcher"))
		return
	}
	if r.Method != "GET" && r.Method != "HEAD" {
		origin := r.Header.Get("Origin")
		if subtle.ConstantTimeCompare([]byte(origin), []byte(a.localOrigin)) != 1 {
			fail(w, 403, errors.New("cross-origin request denied"))
			return
		}
	}
	switch r.URL.Path {
	case "/api/state":
		if method(w, r, "GET") {
			compact := r.URL.Query().Get("view") == "compact"
			if check := r.Header.Values(stateCheckHeader); compact && len(check) == 1 && check[0] == "1" {
				a.writeConditionalCompactState(w, r)
			} else {
				writeJSON(w, 200, a.stateView(compact))
			}
		}
		return
	case "/api/action":
		if method(w, r, "POST") {
			a.handleAction(w, r)
		}
		return
	case "/api/stage":
		if method(w, r, "POST") {
			a.handleStage(w, r)
		}
		return
	default:
		if strings.HasPrefix(r.URL.Path, "/api/") {
			fail(w, 404, errors.New("unknown endpoint"))
			return
		}
		if r.Method != "GET" && r.Method != "HEAD" {
			fail(w, 405, errors.New("method not allowed"))
			return
		}
		http.FileServer(http.FS(web.Files)).ServeHTTP(w, r)
	}
}

// Done closes when the user asks the desktop application to stop or the app closes.
func (a *App) Done() <-chan struct{} { return a.ctx.Done() }
func (a *App) BeginNativeMirrorOperation() error {
	if !mobileSandbox(a.cfg.Platform) {
		return errors.New("native mirror unavailable")
	}
	a.mirrorMu.Lock()
	defer a.mirrorMu.Unlock()
	if a.mirrorHeld || !a.syncGate.TryLock() {
		return errors.New("Synchronization is busy; wait for current operation")
	}
	a.mirrorHeld = true
	return nil
}
func (a *App) EndNativeMirrorOperation() {
	a.mirrorMu.Lock()
	defer a.mirrorMu.Unlock()
	if a.mirrorHeld {
		a.mirrorHeld = false
		a.syncGate.Unlock()
	}
}

// SetNativeAddresses supplies local Wi-Fi/Ethernet hints from the authenticated
// native wrapper. Do not advertise VPN or cellular addresses by generic enumeration.
// Only private, non-loopback IPv4 LAN addresses are accepted; no remote hostname.
func (a *App) SetNativeAddresses(ips []string) {
	if !mobileSandbox(a.cfg.Platform) {
		return
	}
	filtered := []string{}
	seen := map[string]bool{}
	for _, ip := range ips {
		p, err := netip.ParseAddr(strings.TrimSpace(ip))
		if err != nil {
			continue
		}
		p = p.Unmap()
		if p.Is4() && (p.IsPrivate() || p.IsLinkLocalUnicast()) && !p.IsLoopback() && !seen[p.String()] {
			seen[p.String()] = true
			filtered = append(filtered, p.String())
			if len(filtered) >= 16 {
				break
			}
		}
	}
	a.nativeAddrMu.Lock()
	changed := strings.Join(a.nativeAddresses, ",") != strings.Join(filtered, ",")
	a.nativeAddresses = filtered
	a.nativeAddrMu.Unlock()
	if changed {
		a.notifyDiscoveryChange()
	}
}
func (a *App) beginHandler() bool {
	a.handlerMu.Lock()
	defer a.handlerMu.Unlock()
	if a.closing {
		return false
	}
	a.handlerWG.Add(1)
	return true
}

// Only terminal history with no remaining private staging references may be
// compacted. Keep live/resumable jobs and all user-controlled file copies.
func (a *App) compactOutgoingLocked() map[string]diskJob {
	removed := map[string]diskJob{}
	if len(a.disk.Jobs) <= 256 {
		return removed
	}
	type candidate struct {
		id      string
		updated time.Time
	}
	eligible := []candidate{}
	terminal := 0
	for id, j := range a.disk.Jobs {
		if !terminalJob(j.Status) {
			continue
		}
		terminal++
		referenced := false
		for _, stage := range j.StageIDs {
			if _, ok := a.disk.Stages[stage]; ok {
				referenced = true
				break
			}
		}
		if !referenced {
			eligible = append(eligible, candidate{id, j.UpdatedAt})
		}
	}
	if terminal <= 256 {
		return removed
	}
	sort.Slice(eligible, func(i, j int) bool { return eligible[i].updated.Before(eligible[j].updated) })
	for _, c := range eligible {
		if terminal <= 256 {
			break
		}
		removed[c.id] = a.disk.Jobs[c.id]
		delete(a.disk.Jobs, c.id)
		terminal--
	}
	return removed
}

func foldJSONKey(s string) string {
	return strings.Map(func(r rune) rune {
		min := r
		for n := unicode.SimpleFold(r); n != r; n = unicode.SimpleFold(n) {
			if n < min {
				min = n
			}
		}
		return min
	}, s)
}
