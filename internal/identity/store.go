// Package identity owns local device identities, explicit peer trust and invitations.
// A peer certificate proves possession of its private key; trust is established
// separately by a user-approved pairing, never by network discovery.
package identity

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	identityFile  = "identity.json"
	peersFile     = "peers.json"
	maxStateBytes = 4 << 20
	maxPeers      = 1024
	InvitationTTL = 2 * time.Minute
)

var (
	ErrInvalidID         = errors.New("invalid device ID")
	ErrInvalidName       = errors.New("invalid device name")
	ErrInvalidInvitation = errors.New("invalid, expired or already used invitation")
	ErrUntrustedPeer     = errors.New("peer certificate does not match pinned device ID")
)

// Device.ID is the lowercase hex SHA-256 digest of the exact DER leaf certificate.
type Device struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Invitation is the QR/manual pairing payload. Token is sensitive until expiry.
type Invitation struct {
	Version   int       `json:"version"`
	Device    Device    `json:"device"`
	Address   string    `json:"address"`
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type diskIdentity struct {
	Version     int    `json:"version"`
	Certificate []byte `json:"certificate"`
	PrivateKey  []byte `json:"privateKey"`
}
type diskPeers struct {
	Version int      `json:"version"`
	Peers   []Device `json:"peers"`
}

type Store struct {
	mu           sync.RWMutex
	dir          string
	local        Device
	cert         tls.Certificate
	peers        map[string]Device
	inviteHash   [32]byte
	inviteExpiry time.Time
	// All invitations live only in memory. A restarted service must reissue one.
	now func() time.Time
}

func FingerprintDER(der []byte) string {
	hash := sha256.Sum256(der)
	return hex.EncodeToString(hash[:])
}

func ValidID(id string) bool {
	if len(id) != 64 {
		return false
	}
	for _, c := range id {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func validName(name string) bool {
	if name == "" || strings.TrimSpace(name) != name || len(name) > 128 || !utf8.ValidString(name) {
		return false
	}
	for _, c := range name {
		if unicode.IsControl(c) || unicode.Is(unicode.Cf, c) {
			return false
		}
	}
	return true
}

// Open loads a device's identity in a caller-owned private directory, creating
// it on first launch. Never replace a corrupt or unprotectable existing identity:
// it would invalidate every pin. A single running service should own the directory.
func Open(dir, name string) (*Store, error) {
	name = strings.TrimSpace(name)
	if !validName(name) {
		return nil, ErrInvalidName
	}
	if dir == "" {
		return nil, errors.New("identity directory required")
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("identity directory must be a real directory")
	}
	if err = os.Chmod(dir, 0700); err != nil {
		return nil, fmt.Errorf("secure identity directory: %w", err)
	}
	s := &Store{dir: dir, peers: make(map[string]Device), now: time.Now}
	raw, err := readPrivate(filepath.Join(dir, identityFile))
	legacyMac := false
	if errors.Is(err, os.ErrNotExist) {
		var data diskIdentity
		data, err = newIdentity(time.Now())
		if err != nil {
			return nil, err
		}
		raw, err = json.Marshal(data)
		if err != nil {
			return nil, err
		}
		protected, err := protectSecret(raw)
		if err != nil {
			return nil, fmt.Errorf("protect identity: %w", err)
		}
		if err = writeAtomic(dir, identityFile, protected); err != nil {
			discardNewSecret(protected)
			return nil, fmt.Errorf("persist identity: %w", err)
		}
	} else if err != nil {
		return nil, fmt.Errorf("load identity: %w", err)
	} else if runtime.GOOS == "darwin" && bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{")) {
		// Before the first native Apple release, the portable Go CLI stored a
		// private JSON identity. Migrate only after the entire keypair, signature and
		// validity interval below are verified. Never replace it on Keychain failure.
		legacyMac = true
	} else {
		raw, err = unprotectSecret(raw)
		if err != nil {
			return nil, fmt.Errorf("unprotect identity: %w", err)
		}
	}
	var data diskIdentity
	if err = strictJSON(raw, &data); err != nil {
		return nil, fmt.Errorf("invalid identity: %w", err)
	}
	if data.Version != 1 {
		return nil, errors.New("unsupported identity format")
	}
	cert, err := x509.ParseCertificate(data.Certificate)
	if err != nil {
		return nil, fmt.Errorf("invalid certificate: %w", err)
	}
	parsed, err := x509.ParsePKCS8PrivateKey(data.PrivateKey)
	if err != nil {
		return nil, fmt.Errorf("invalid key: %w", err)
	}
	key, ok := parsed.(ed25519.PrivateKey)
	if !ok || len(key) != ed25519.PrivateKeySize {
		return nil, errors.New("invalid identity key type")
	}
	pub, ok := cert.PublicKey.(ed25519.PublicKey)
	if !ok || !pub.Equal(key.Public()) {
		return nil, errors.New("certificate/private key mismatch")
	}
	if err := cert.CheckSignature(cert.SignatureAlgorithm, cert.RawTBSCertificate, cert.Signature); err != nil {
		return nil, fmt.Errorf("invalid self-signature: %w", err)
	}
	now := time.Now()
	if now.Before(cert.NotBefore) || now.After(cert.NotAfter) {
		return nil, errors.New("local identity certificate outside validity period; do not regenerate automatically")
	}
	if legacyMac {
		protected, err := protectSecret(raw)
		if err != nil {
			return nil, fmt.Errorf("migrate old identity to macOS Keychain (original retained): %w", err)
		}
		if err = writeAtomic(dir, identityFile, protected); err != nil {
			discardNewSecret(protected)
			return nil, fmt.Errorf("persist migrated macOS Keychain reference (original retained): %w", err)
		}
	}
	s.cert = tls.Certificate{Certificate: [][]byte{data.Certificate}, PrivateKey: key, Leaf: cert}
	s.local = Device{ID: FingerprintDER(data.Certificate), Name: name}
	raw, err = readPrivate(filepath.Join(dir, peersFile))
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load peers: %w", err)
	}
	var p diskPeers
	if err = strictJSON(raw, &p); err != nil {
		return nil, fmt.Errorf("invalid trust store: %w", err)
	}
	if p.Version != 1 || len(p.Peers) > maxPeers {
		return nil, errors.New("unsupported or oversized trust store")
	}
	for _, peer := range p.Peers {
		if !ValidID(peer.ID) || peer.ID == s.local.ID || !validName(peer.Name) {
			return nil, errors.New("invalid trust record")
		}
		if _, exists := s.peers[peer.ID]; exists {
			return nil, errors.New("duplicate trust record")
		}
		s.peers[peer.ID] = peer
	}
	return s, nil
}

func newIdentity(now time.Time) (diskIdentity, error) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return diskIdentity{}, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return diskIdentity{}, err
	}
	serial.Add(serial, big.NewInt(1))
	template := x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: "OfflineBridge Device"},
		NotBefore: now.Add(-24 * time.Hour), NotAfter: now.AddDate(20, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true, IsCA: false,
	}
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, pub, key)
	if err != nil {
		return diskIdentity{}, err
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return diskIdentity{}, err
	}
	return diskIdentity{Version: 1, Certificate: der, PrivateKey: pkcs8}, nil
}

func (s *Store) Local() Device { return s.local }

// TLSCertificate returns a copy of the immutable TLS material's slice headers.
// Treat the contained private key and certificate bytes as read-only.
func (s *Store) TLSCertificate() tls.Certificate { return s.cert }

func (s *Store) Peer(id string) (Device, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.peers[id]
	return p, ok
}
func listPeers(peers map[string]Device) []Device {
	out := make([]Device, 0, len(peers))
	for _, p := range peers {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
func (s *Store) Peers() []Device {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return listPeers(s.peers)
}

func (s *Store) persistPeersLocked(next map[string]Device) error {
	raw, err := json.MarshalIndent(diskPeers{Version: 1, Peers: listPeers(next)}, "", "  ")
	if err != nil {
		return err
	}
	if err = writeAtomic(s.dir, peersFile, raw); err != nil {
		return err
	}
	s.peers = next
	return nil
}
func clonePeers(peers map[string]Device) map[string]Device {
	out := make(map[string]Device, len(peers)+1)
	for k, v := range peers {
		out[k] = v
	}
	return out
}

// Trust persists an explicit, already-approved pin. Pairing UI/controller must
// verify the current TLS peer's real fingerprint and obtain consent first.
func (s *Store) Trust(device Device) error {
	if !ValidID(device.ID) || device.ID == s.local.ID {
		return ErrInvalidID
	}
	device.Name = strings.TrimSpace(device.Name)
	if !validName(device.Name) {
		return ErrInvalidName
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.peers[device.ID]; !ok && len(s.peers) >= maxPeers {
		return errors.New("too many peers")
	}
	next := clonePeers(s.peers)
	next[device.ID] = device
	return s.persistPeersLocked(next)
}

func (s *Store) Revoke(id string) error {
	if !ValidID(id) || id == s.local.ID {
		return ErrInvalidID
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.peers[id]; !ok {
		return nil
	}
	next := clonePeers(s.peers)
	delete(next, id)
	return s.persistPeersLocked(next)
}

// ServerTLS requires proof-of-possession for a client certificate, not CA trust.
// Unknown certificates may reach only the invitation endpoint. The HTTP/controller
// layer MUST authorize every other connection by Peer(real TLS certificate hash).
// Disable tickets to avoid resuming a previously revoked or stale session.
func (s *Store) ServerTLS() *tls.Config {
	return &tls.Config{
		Certificates:           []tls.Certificate{s.TLSCertificate()},
		MinVersion:             tls.VersionTLS13,
		ClientAuth:             tls.RequireAnyClientCert,
		SessionTicketsDisabled: true,
	}
}

// ClientTLS permits the explicitly expected fingerprint, which may be an
// out-of-band invitation pin or trusted peer. Private LAN peers do not have DNS
// certificates. Standard TLS still verifies the handshake possession signature;
// VerifyConnection replaces public-PKI hostname/chain checks with an exact pin.
func (s *Store) ClientTLS(expectedID string) *tls.Config {
	return &tls.Config{
		Certificates: []tls.Certificate{s.TLSCertificate()},
		MinVersion:   tls.VersionTLS13,
		// See VerifyConnection below: an exact cert pin is mandatory.
		InsecureSkipVerify: true,
		VerifyConnection: func(cs tls.ConnectionState) error {
			if !ValidID(expectedID) || len(cs.PeerCertificates) == 0 {
				return ErrUntrustedPeer
			}
			cert := cs.PeerCertificates[0]
			actual := FingerprintDER(cert.Raw)
			if subtle.ConstantTimeCompare([]byte(expectedID), []byte(actual)) != 1 {
				return ErrUntrustedPeer
			}
			now := time.Now()
			if now.Before(cert.NotBefore) || now.After(cert.NotAfter) {
				return errors.New("peer certificate outside validity period")
			}
			return nil
		},
		SessionTicketsDisabled: true,
	}
}

// CreateInvitation replaces any previous invitation, returning QR data.
func (s *Store) CreateInvitation(address string) (Invitation, error) {
	if address == "" || len(address) > 1024 || strings.TrimSpace(address) != address || !utf8.ValidString(address) {
		return Invitation{}, errors.New("invalid invitation address")
	}
	for _, r := range address {
		if unicode.IsControl(r) {
			return Invitation{}, errors.New("invalid invitation address")
		}
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return Invitation{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.inviteHash = sha256.Sum256(raw)
	s.inviteExpiry = s.now().Add(InvitationTTL)
	return Invitation{Version: 1, Device: s.local, Address: address, Token: token, ExpiresAt: s.inviteExpiry.UTC()}, nil
}

// RedeemInvitation consumes a valid token atomically. It never trusts a device;
// user approval after token redemption is an independent application operation.
func (s *Store) RedeemInvitation(token string) error {
	if len(token) != 43 {
		return ErrInvalidInvitation
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(raw) != 32 {
		return ErrInvalidInvitation
	}
	hash := sha256.Sum256(raw)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inviteExpiry.IsZero() || !s.now().Before(s.inviteExpiry) || subtle.ConstantTimeCompare(hash[:], s.inviteHash[:]) != 1 {
		return ErrInvalidInvitation
	}
	s.inviteExpiry = time.Time{}
	s.inviteHash = [32]byte{}
	return nil
}

// CancelInvitation invalidates the QR token when the user closes pairing.
func (s *Store) CancelInvitation() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.inviteHash = [32]byte{}
	s.inviteExpiry = time.Time{}
}

func strictJSON(raw []byte, out any) error {
	d := json.NewDecoder(strings.NewReader(string(raw)))
	d.DisallowUnknownFields()
	if err := d.Decode(out); err != nil {
		return err
	}
	var extra any
	if err := d.Decode(&extra); !errors.Is(err, io.EOF) {
		return errors.New("unexpected trailing JSON data")
	}
	return nil
}

func readPrivate(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("state file must be a regular non-symlink file")
	}
	if info.Size() > maxStateBytes {
		return nil, errors.New("oversized state file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	actual, e := f.Stat()
	if e != nil {
		return nil, e
	}
	again, e := os.Lstat(path)
	if e != nil {
		return nil, e
	}
	if !actual.Mode().IsRegular() || !again.Mode().IsRegular() || !os.SameFile(info, actual) || !os.SameFile(actual, again) {
		return nil, errors.New("state file changed while opening")
	}
	if err = checkPrivateStateFile(actual); err != nil {
		return nil, err
	}
	if runtime.GOOS == "windows" {
		// Retain the original Windows attribute behavior (read-only handles
		// cannot set attributes for a file marked DOS read-only).
		err = os.Chmod(path, 0600)
	} else {
		err = f.Chmod(0600)
	}
	if err != nil {
		return nil, err
	}
	buf, err := io.ReadAll(io.LimitReader(f, maxStateBytes+1))
	if err != nil {
		return nil, err
	}
	if len(buf) > maxStateBytes {
		return nil, errors.New("oversized state file")
	}
	return buf, nil
}

func writeAtomic(dir, name string, raw []byte) error {
	dst := filepath.Join(dir, name)
	if info, err := os.Lstat(dst); err == nil && !info.Mode().IsRegular() {
		return errors.New("state target is not a regular file")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	f, err := os.CreateTemp(dir, ".identity-stage-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	defer f.Close()
	if err = f.Chmod(0600); err != nil {
		return err
	}
	if _, err = f.Write(raw); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Rename(tmp, dst); err != nil {
		return err
	}
	// Best effort directory fsync. Windows and some providers do not support it.
	if d, e := os.Open(dir); e == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}
