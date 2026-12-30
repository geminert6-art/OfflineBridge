package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const controlName = ".offlinebridge-desktop-session-v1"
const maxControlRecord = 16 << 10

type controlRecord struct {
	Version     int    `json:"version"`
	Address     string `json:"address"`
	Instance    string `json:"instance"`
	Certificate []byte `json:"certificate"`
	Token       string `json:"token"`
}
type controlServer struct {
	server   *http.Server
	listener net.Listener
	state    string
	instance string
	once     sync.Once
	done     chan struct{}
}

func secret(n int) (string, error) {
	p := make([]byte, n)
	if _, e := rand.Read(p); e != nil {
		return "", e
	}
	return base64.RawURLEncoding.EncodeToString(p), nil
}
func validSecret(s string, n int) bool {
	b, e := base64.RawURLEncoding.DecodeString(s)
	return e == nil && len(b) == n && base64.RawURLEncoding.EncodeToString(b) == s
}
func loopbackAddr(s string) bool {
	host, p, err := net.SplitHostPort(s)
	if err != nil || host != "127.0.0.1" {
		return false
	}
	n, err := strconv.Atoi(p)
	return err == nil && n > 0 && n < 65536 && strconv.Itoa(n) == p
}
func validUIURL(s string) bool {
	u, e := url.Parse(s)
	if e != nil || u.Scheme != "http" || u.User != nil || !loopbackAddr(u.Host) || u.Path != "/" || u.RawFragment != "" || u.Fragment != "" || u.RawPath != "" {
		return false
	}
	q, e := url.ParseQuery(u.RawQuery)
	if e != nil || len(q) != 1 || len(q["open"]) != 1 {
		return false
	}
	token := q.Get("open")
	return validSecret(token, 24) && u.RawQuery == "open="+token
}
func makeCert() (tls.Certificate, []byte, error) {
	pk, sk, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	sn, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 126))
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	sn.Add(sn, big.NewInt(1))
	now := time.Now()
	t := x509.Certificate{SerialNumber: sn, Subject: pkix.Name{CommonName: "OfflineBridge desktop session"}, NotBefore: now.Add(-time.Minute), NotAfter: now.AddDate(1, 0, 0), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, &t, &t, pk, sk)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: sk}, der, nil
}
func startControl(state string, next func() readyInfo) (*controlServer, error) {
	cert, der, e := makeCert()
	if e != nil {
		return nil, e
	}
	ln, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		return nil, e
	}
	success := false
	defer func() {
		if !success {
			ln.Close()
		}
	}()
	token, e := secret(32)
	if e != nil {
		return nil, e
	}
	inst, e := secret(24)
	if e != nil {
		return nil, e
	}
	rec := controlRecord{Version: 1, Address: ln.Addr().String(), Instance: inst, Certificate: der, Token: token}
	cs := &controlServer{listener: ln, state: state, instance: inst, done: make(chan struct{})}
	cs.server = &http.Server{ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 3 * time.Second, WriteTimeout: 3 * time.Second, IdleTimeout: 3 * time.Second, MaxHeaderBytes: 4096, ErrorLog: log.New(io.Discard, "", 0), TLSConfig: &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}, SessionTicketsDisabled: true}}
	cs.server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		// This listener is for a native process, never a browser endpoint.
		if r.TLS == nil || r.Host != rec.Address || r.URL.Path != "/v1/reopen" || r.URL.RawQuery != "" || r.Method != http.MethodPost || r.ContentLength != 0 || len(r.TransferEncoding) != 0 || r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "" {
			http.Error(w, "unsupported request", http.StatusForbidden)
			return
		}
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+rec.Token)) != 1 {
			http.Error(w, "not authorized", http.StatusUnauthorized)
			return
		}
		x := next()
		x.Reopened = true
		if !validUIURL(x.URL) {
			http.Error(w, "UI unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(x)
	})
	// Only the process holding the app's exclusive state lock can replace this
	// record. If an unrecognized file already exists, never overwrite it.
	if old, e := readControl(state); e != nil && !errors.Is(e, os.ErrNotExist) {
		return nil, e
	} else if e == nil && old.Version != 1 {
		return nil, errors.New("unrecognized desktop state")
	}
	b, e := json.Marshal(rec)
	if e != nil {
		return nil, e
	}
	private, e := protectRecord(b)
	if e != nil {
		return nil, e
	}
	dest := filepath.Join(state, controlName)
	f, e := os.CreateTemp(state, ".launcher-record-*")
	if e != nil {
		return nil, e
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, e = f.Write(private); e != nil {
		f.Close()
		return nil, e
	}
	if e = f.Sync(); e != nil {
		f.Close()
		return nil, e
	}
	if e = f.Close(); e != nil {
		return nil, e
	}
	if e = os.Rename(tmp, dest); e != nil {
		return nil, e
	}
	success = true
	go func() { defer close(cs.done); _ = cs.server.ServeTLS(ln, "", "") }()
	return cs, nil
}
func (c *controlServer) close() {
	c.once.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = c.server.Shutdown(ctx)
		_ = c.listener.Close()
		<-c.done
		// Never erase a successor or an unrelated file.
		if r, e := readControl(c.state); e == nil && r.Instance == c.instance {
			_ = os.Remove(filepath.Join(c.state, controlName))
		}
	})
}
func readControl(state string) (controlRecord, error) {
	var out controlRecord
	path := filepath.Join(state, controlName)
	i, e := os.Lstat(path)
	if e != nil {
		return out, e
	}
	if !i.Mode().IsRegular() || i.Size() < 1 || i.Size() > maxControlRecord {
		return out, errors.New("unrecognized or unsafe desktop launch record")
	}
	if e = checkPrivateRecord(path, i); e != nil {
		return out, e
	}
	r, e := os.OpenRoot(state)
	if e != nil {
		return out, e
	}
	defer r.Close()
	f, e := r.Open(controlName)
	if e != nil {
		return out, e
	}
	defer f.Close()
	openInfo, e := f.Stat()
	if e != nil || !os.SameFile(i, openInfo) {
		return out, errors.New("desktop launch record changed while opening")
	}
	b, e := io.ReadAll(io.LimitReader(f, maxControlRecord+1))
	if e != nil || len(b) > maxControlRecord {
		return out, errors.New("invalid desktop launch record")
	}
	b, e = unprotectRecord(b)
	if e != nil {
		return out, errors.New("desktop launch state is not readable for this user")
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	var extra any
	if e = d.Decode(&out); e != nil || d.Decode(&extra) != io.EOF || out.Version != 1 || !loopbackAddr(out.Address) || !validSecret(out.Token, 32) || !validSecret(out.Instance, 24) || len(out.Certificate) > 2048 {
		return controlRecord{}, errors.New("invalid desktop launch record")
	}
	cert, e := x509.ParseCertificate(out.Certificate)
	if e != nil || len(cert.IPAddresses) != 1 || !cert.IPAddresses[0].Equal(net.IPv4(127, 0, 0, 1)) || cert.VerifyHostname("127.0.0.1") != nil {
		return controlRecord{}, errors.New("unrecognized desktop session certificate")
	}
	return out, nil
}
func reopen(ctx context.Context, state string) (readyInfo, error) {
	var out readyInfo
	rec, e := readControl(state)
	if e != nil {
		return out, e
	}
	pinned, e := x509.ParseCertificate(rec.Certificate)
	if e != nil {
		return out, e
	}
	roots := x509.NewCertPool()
	roots.AddCert(pinned)
	tr := &http.Transport{Proxy: nil, DisableKeepAlives: true, DisableCompression: true, DialContext: (&net.Dialer{Timeout: 600 * time.Millisecond}).DialContext, TLSHandshakeTimeout: 600 * time.Millisecond, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots, ServerName: "127.0.0.1", VerifyConnection: func(cs tls.ConnectionState) error {
		if len(cs.PeerCertificates) != 1 || !bytes.Equal(cs.PeerCertificates[0].Raw, rec.Certificate) {
			return errors.New("desktop session certificate changed")
		}
		return nil
	}}}
	defer tr.CloseIdleConnections()
	c := &http.Client{Transport: tr, Timeout: 1600 * time.Millisecond, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("desktop IPC redirects are not allowed") }}
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+rec.Address+"/v1/reopen", nil)
	if e != nil {
		return out, e
	}
	req.Header.Set("Authorization", "Bearer "+rec.Token)
	r, e := c.Do(req)
	if e != nil {
		return out, errors.New("recorded desktop session is not active")
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return out, errors.New("desktop session did not authorize reopening")
	}
	body, e := io.ReadAll(io.LimitReader(r.Body, 4097))
	if e != nil || len(body) > 4096 {
		return out, errors.New("invalid desktop response")
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	var extra any
	if e = dec.Decode(&out); e != nil || dec.Decode(&extra) != io.EOF || !out.Reopened || out.PID <= 0 || !validUIURL(out.URL) || len(out.DeviceID) != 64 {
		return readyInfo{}, errors.New("invalid desktop response")
	}
	return out, nil
}
func checkReadyTarget(path string) error {
	if path == "" {
		return errors.New("empty readiness file path")
	}
	if _, e := os.Lstat(path); e == nil {
		return errors.New("readiness file already exists; choose a new file")
	} else if !errors.Is(e, os.ErrNotExist) {
		return e
	}
	parent := filepath.Dir(path)
	i, e := os.Lstat(parent)
	if e != nil {
		return fmt.Errorf("readiness directory: %w", e)
	}
	if !i.IsDir() || i.Mode()&os.ModeSymlink != 0 {
		return errors.New("readiness directory is not a real directory")
	}
	return checkReadyParent(parent, i)
}
func writeReady(path string, value readyInfo) error {
	if e := checkReadyTarget(path); e != nil {
		return e
	}
	file, e := os.CreateTemp(filepath.Dir(path), ".offlinebridge-ready-*")
	if e != nil {
		return e
	}
	p := file.Name()
	defer os.Remove(p)
	if e = json.NewEncoder(file).Encode(value); e != nil {
		file.Close()
		return e
	}
	if e = file.Sync(); e != nil {
		file.Close()
		return e
	}
	if e = file.Close(); e != nil {
		return e
	}
	// Hard-linking a complete temporary file is atomic and never replaces the
	// caller's existing file, even if created after our check. Test-only option.
	if e = os.Link(p, path); e != nil {
		return fmt.Errorf("could not safely publish readiness file (requires a private hard-link-capable folder): %w", e)
	}
	return nil
}
func realDir(path string) error {
	info, e := os.Lstat(path)
	if e != nil {
		return e
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("must be a dedicated real directory, not a link")
	}
	resolved, e := filepath.EvalSymlinks(path)
	if e != nil {
		return e
	}
	abs, e := filepath.Abs(path)
	if e != nil {
		return e
	}
	resolved, e = filepath.Abs(resolved)
	if e != nil {
		return e
	}
	if filepath.Clean(resolved) != filepath.Clean(abs) && !caseInsensitiveEqual(filepath.Clean(resolved), filepath.Clean(abs)) {
		return errors.New("state directory may not traverse symbolic links")
	}
	if filepath.Dir(abs) == abs || strings.TrimSpace(path) == "" {
		return errors.New("must choose a dedicated directory, not a disk root")
	}
	return nil
}
