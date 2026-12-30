package identity

import (
	"bytes"
	"crypto/tls"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func openTest(t *testing.T, name string) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	s, err := Open(dir, name)
	if err != nil {
		t.Fatal(err)
	}
	return s, dir
}

func TestIdentityPersistenceAndPrivateModes(t *testing.T) {
	s, dir := openTest(t, "My device")
	device := s.Local()
	if !ValidID(device.ID) || FingerprintDER(s.TLSCertificate().Certificate[0]) != device.ID {
		t.Fatal(device)
	}
	reopened, err := Open(dir, "Renamed device")
	if err != nil {
		t.Fatal(err)
	}
	if reopened.Local().ID != device.ID || reopened.Local().Name != "Renamed device" {
		t.Fatal(reopened.Local())
	}
	if runtime.GOOS != "windows" {
		for path, want := range map[string]os.FileMode{dir: 0700, filepath.Join(dir, identityFile): 0600} {
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != want {
				t.Fatalf("%s mode %o; want %o", path, info.Mode().Perm(), want)
			}
		}
	} else {
		disk, err := os.ReadFile(filepath.Join(dir, identityFile))
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(disk, []byte("privateKey")) {
			t.Fatal("unprotected JSON on Windows")
		}
	}
}

func TestTrustPersistenceRevokeAndSort(t *testing.T) {
	a, dir := openTest(t, "A")
	b, _ := openTest(t, "B")
	c, _ := openTest(t, "C")
	if err := a.Trust(c.Local()); err != nil {
		t.Fatal(err)
	}
	if err := a.Trust(b.Local()); err != nil {
		t.Fatal(err)
	}
	peers := a.Peers()
	if len(peers) != 2 || peers[0].ID >= peers[1].ID {
		t.Fatal(peers)
	}
	peers[0].Name = "mutate"
	if p, _ := a.Peer(peers[0].ID); p.Name == "mutate" {
		t.Fatal("alias leak")
	}
	reopened, err := Open(dir, "A")
	if err != nil {
		t.Fatal(err)
	}
	if p, ok := reopened.Peer(b.Local().ID); !ok || p != b.Local() {
		t.Fatal(p, ok)
	}
	if err := reopened.Revoke(b.Local().ID); err != nil {
		t.Fatal(err)
	}
	again, err := Open(dir, "A")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := again.Peer(b.Local().ID); ok {
		t.Fatal("not revoked on disk")
	}
	if p, ok := again.Peer(c.Local().ID); !ok || p != c.Local() {
		t.Fatal("unrelated peer lost")
	}
}

func TestMalformedIDsAndNames(t *testing.T) {
	s, _ := openTest(t, "A")
	other, _ := openTest(t, "B")
	for _, bad := range []string{"", "1", strings.Repeat("A", 64), strings.Repeat("z", 64), strings.Repeat("a", 63), strings.Repeat("a", 65), s.Local().ID} {
		if err := s.Trust(Device{ID: bad, Name: "Valid"}); !errors.Is(err, ErrInvalidID) {
			t.Fatal(bad, err)
		}
		if err := s.Revoke(bad); !errors.Is(err, ErrInvalidID) {
			t.Fatal(bad, err)
		}
	}
	for _, name := range []string{"", "\n", "newline\nhere", "\x00", string([]byte{0xff}), "abc\u202Edef", strings.Repeat("x", 129)} {
		if err := s.Trust(Device{ID: other.Local().ID, Name: name}); !errors.Is(err, ErrInvalidName) {
			t.Fatalf("%q: %v", name, err)
		}
	}
}

func TestCorruptIdentityNotReplaced(t *testing.T) {
	_, dir := openTest(t, "A")
	path := filepath.Join(dir, identityFile)
	data := []byte("not a valid identity")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir, "A"); err == nil {
		t.Fatal("accepted corruption")
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("corrupt identity was overwritten: %v %q", err, got)
	}
}

func TestTrustAtomicFailureDoesNotChangeMemory(t *testing.T) {
	a, dir := openTest(t, "A")
	b, _ := openTest(t, "B")
	if err := os.Mkdir(filepath.Join(dir, peersFile), 0700); err != nil {
		t.Fatal(err)
	}
	if err := a.Trust(b.Local()); err == nil {
		t.Fatal("wanted error")
	}
	if _, ok := a.Peer(b.Local().ID); ok {
		t.Fatal("trust changed before durable commit")
	}
}

func TestSymlinkStateFileRefused(t *testing.T) {
	a, dir := openTest(t, "A")
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation usually requires developer mode on Windows")
	}
	target := filepath.Join(t.TempDir(), "outside")
	original := []byte("do not touch")
	if err := os.WriteFile(target, original, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, peersFile)); err != nil {
		t.Fatal(err)
	}
	b, _ := openTest(t, "B")
	if err := a.Trust(b.Local()); err == nil {
		t.Fatal("accepted symbolic link")
	}
	if _, err := Open(dir, "A"); err == nil {
		t.Fatal("loaded symbolic link")
	}
	got, err := os.ReadFile(target)
	if err != nil || !bytes.Equal(got, original) {
		t.Fatal("modified outside state", err)
	}
}

func TestInvitationOneUseExpiryReplacementAndCancel(t *testing.T) {
	s, _ := openTest(t, "A")
	now := time.Now()
	s.now = func() time.Time { return now }
	invite, err := s.CreateInvitation("127.0.0.1:9000")
	if err != nil {
		t.Fatal(err)
	}
	if invite.Version != 1 || invite.Device != s.Local() || len(invite.Token) != 43 || !invite.ExpiresAt.Equal(now.Add(InvitationTTL)) {
		t.Fatal("invalid invitation payload")
	}
	for _, bad := range []string{"", invite.Token[:42], strings.Repeat("!", 43), strings.Repeat("A", 43)} {
		if err := s.RedeemInvitation(bad); !errors.Is(err, ErrInvalidInvitation) {
			t.Fatal("accepted", bad, err)
		}
	}
	if err = s.RedeemInvitation(invite.Token); err != nil {
		t.Fatal(err)
	}
	if err = s.RedeemInvitation(invite.Token); !errors.Is(err, ErrInvalidInvitation) {
		t.Fatal("replay accepted")
	}
	if len(s.Peers()) != 0 {
		t.Fatal("invitation created a trust record without approval")
	}
	first, err := s.CreateInvitation("127.0.0.1:9000")
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.CreateInvitation("127.0.0.1:9000")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.RedeemInvitation(first.Token); !errors.Is(err, ErrInvalidInvitation) {
		t.Fatal("replaced token accepted")
	}
	now = now.Add(InvitationTTL)
	if err = s.RedeemInvitation(second.Token); !errors.Is(err, ErrInvalidInvitation) {
		t.Fatal("expired token accepted")
	}
	third, err := s.CreateInvitation("127.0.0.1:9000")
	if err != nil {
		t.Fatal(err)
	}
	s.CancelInvitation()
	if err = s.RedeemInvitation(third.Token); !errors.Is(err, ErrInvalidInvitation) {
		t.Fatal("cancelled token accepted")
	}
}

func TestInvitationConcurrentExactlyOneRedeem(t *testing.T) {
	s, _ := openTest(t, "A")
	i, err := s.CreateInvitation("192.168.0.10:9000")
	if err != nil {
		t.Fatal(err)
	}
	var accepted atomic.Int32
	var wg sync.WaitGroup
	for range 64 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if s.RedeemInvitation(i.Token) == nil {
				accepted.Add(1)
			}
		}()
	}
	wg.Wait()
	if accepted.Load() != 1 {
		t.Fatal(accepted.Load())
	}
}

func handshake(t *testing.T, serverConfig, clientConfig *tls.Config) (tls.ConnectionState, tls.ConnectionState, error, error) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	type result struct {
		state tls.ConnectionState
		err   error
	}
	ch := make(chan result, 1)
	go func() {
		raw, e := ln.Accept()
		if e != nil {
			ch <- result{err: e}
			return
		}
		defer raw.Close()
		_ = raw.SetDeadline(time.Now().Add(3 * time.Second))
		server := tls.Server(raw, serverConfig)
		e = server.Handshake()
		ch <- result{server.ConnectionState(), e}
	}()
	raw, err := net.DialTimeout("tcp", ln.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	_ = raw.SetDeadline(time.Now().Add(3 * time.Second))
	client := tls.Client(raw, clientConfig)
	err = client.Handshake()
	if err == nil {
		_ = raw.Close()
	}
	s := <-ch
	return s.state, client.ConnectionState(), s.err, err
}

func TestPinnedTLSMutualProofAndWrongPin(t *testing.T) {
	server, _ := openTest(t, "Server")
	client, _ := openTest(t, "Client")
	other, _ := openTest(t, "Wrong")
	ss, cs, se, ce := handshake(t, server.ServerTLS(), client.ClientTLS(server.Local().ID))
	if se != nil || ce != nil {
		t.Fatal(se, ce)
	}
	if ss.Version != tls.VersionTLS13 || cs.Version != tls.VersionTLS13 {
		t.Fatal("TLS below 1.3")
	}
	if len(ss.PeerCertificates) != 1 || FingerprintDER(ss.PeerCertificates[0].Raw) != client.Local().ID {
		t.Fatal("client cert not proven")
	}
	if len(cs.PeerCertificates) != 1 || FingerprintDER(cs.PeerCertificates[0].Raw) != server.Local().ID {
		t.Fatal("server pin not matched")
	}
	if _, ok := server.Peer(client.Local().ID); ok {
		t.Fatal("handshake should not auto-trust")
	}
	for _, pin := range []string{other.Local().ID, "", "invalid"} {
		_, _, _, ce = handshake(t, server.ServerTLS(), client.ClientTLS(pin))
		if !errors.Is(ce, ErrUntrustedPeer) {
			t.Fatalf("invalid pin %q accepted: %v", pin, ce)
		}
	}
	cfg := client.ClientTLS(server.Local().ID)
	cfg.Certificates = nil
	_, _, se, _ = handshake(t, server.ServerTLS(), cfg)
	if se == nil {
		t.Fatal("server accepted missing client certificate")
	}
}

func TestInvitationRestartNotPersisted(t *testing.T) {
	s, dir := openTest(t, "A")
	i, err := s.CreateInvitation("localhost:10000")
	if err != nil {
		t.Fatal(err)
	}
	s, err = Open(dir, "A")
	if err != nil {
		t.Fatal(err)
	}
	if !errors.Is(s.RedeemInvitation(i.Token), ErrInvalidInvitation) {
		t.Fatal("restarted invitation accepted")
	}
}
