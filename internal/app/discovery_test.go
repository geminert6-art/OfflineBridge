package app

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"offlinebridge/internal/identity"
)

func TestDiscoveryUntrustedDatagrams(t *testing.T) {
	a := startTestApp(t, "Discoverer", "", "")
	a.mu.Lock()
	a.disk.Settings.Discovery = true
	a.mu.Unlock()
	stranger, err := identity.Open(filepath.Join(t.TempDir(), "id"), "Other Device")
	if err != nil {
		t.Fatal(err)
	}
	packet, _ := json.Marshal(announce{Protocol: "offlinebridge/v1", ID: stranger.Local().ID, Name: "Other Device", Port: 42111})
	a.onAnnouncement(packet, &net.UDPAddr{IP: net.ParseIP("192.168.12.17"), Port: 46573})
	a.mu.Lock()
	found, ok := a.nearby[stranger.Local().ID]
	a.mu.Unlock()
	if !ok || found.Address != "192.168.12.17:42111" || found.Trusted {
		t.Fatalf("discovery hint not correct: %+v", found)
	}
	if _, ok = a.id.Peer(stranger.Local().ID); ok {
		t.Fatal("discovery created trust")
	}
	// A datagram never chooses its own source address.
	a.onAnnouncement(packet, &net.UDPAddr{IP: net.ParseIP("8.8.8.8"), Port: 46573})
	a.mu.Lock()
	if a.nearby[stranger.Local().ID].Address != found.Address {
		t.Fatal("non-local source changed discovery")
	}
	a.disk.Settings.Discovery = false
	a.mu.Unlock()
	a.onAnnouncement(packet, &net.UDPAddr{IP: net.ParseIP("192.168.12.18"), Port: 46573})
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.nearby[stranger.Local().ID].Address != found.Address {
		t.Fatal("disabled discovery accepted packet")
	}
}
func TestDiscoveryLiveMulticast(t *testing.T) {
	if os.Getenv("OB_TEST_MULTICAST") != "1" {
		t.Skip("optional live multicast diagnostic; network environment dependent")
	}
	mk := func(name string) *App {
		root := t.TempDir()
		a, err := Start(Config{StateDir: root, ReceiveRoot: filepath.Join(root, "Inbox"), Name: name, ListenAddr: "0.0.0.0:0", Platform: "linux"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { a.Close() })
		return a
	}
	a, b := mk("Multicast A"), mk("Multicast B")
	waitFor(t, 15*time.Second, func() bool {
		a.mu.Lock()
		_, ax := a.nearby[b.id.Local().ID]
		a.mu.Unlock()
		b.mu.Lock()
		_, bx := b.nearby[a.id.Local().ID]
		b.mu.Unlock()
		return ax && bx
	}, "both peers discover actual multicast datagrams")
	if len(a.id.Peers()) != 0 || len(b.id.Peers()) != 0 {
		t.Fatal("multicast granted trust")
	}
	t.Log("Both real Go processes/interfaces discovered untrusted peer announcements; cloud virtual LAN, not physical Wi-Fi.")
}
