package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"offlinebridge/internal/identity"
)

const discoveryGroup = "239.255.77.77:46573"

type announce struct {
	Protocol string `json:"protocol"`
	ID       string `json:"id"`
	Name     string `json:"name"`
	Port     int    `json:"port"`
}
type lanInterface struct {
	iface *net.Interface
	ips   []net.IP
}

func discoveryInterfaces() []lanInterface {
	rows, _ := net.Interfaces()
	out := []lanInterface{}
	for _, ifc := range rows {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 || ifc.Flags&net.FlagMulticast == 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		ips := []net.IP{}
		for _, addr := range addrs {
			ip, _, err := net.ParseCIDR(addr.String())
			if err != nil || ip.To4() == nil {
				continue
			}
			if validAddress(net.JoinHostPort(ip.String(), "1")) && !ip.IsLoopback() {
				ips = append(ips, ip.To4())
			}
		}
		if len(ips) > 0 {
			c := ifc
			out = append(out, lanInterface{iface: &c, ips: ips})
		}
		if len(out) >= 8 {
			break
		}
	}
	return out
}
func (a *App) startDiscovery() {
	if a.cfg.DisableDiscovery {
		a.discoveryState = "off"
		return
	}
	a.discoveryWake = make(chan struct{}, 1)
	a.wg.Add(2)
	// Listener renewal avoids stale multicast memberships after Wi-Fi/hotspot
	// changes. No network scanning: we listen/send only to the documented group.
	go func() {
		defer a.wg.Done()
		group := &net.UDPAddr{IP: net.IPv4(239, 255, 77, 77), Port: 46573}
		sockets := []*net.UDPConn{}
		var readers sync.WaitGroup
		closeSockets := func() {
			for _, s := range sockets {
				_ = s.Close()
			}
			readers.Wait()
			sockets = nil
		}
		defer closeSockets()
		tick := time.NewTicker(4 * time.Second)
		defer tick.Stop()
		lastRebind := time.Time{}
		lastSignature := ""
		refresh := func(force bool) {
			a.mu.Lock()
			enabled := a.disk.Settings.Discovery
			name := a.disk.Settings.DeviceName
			a.mu.Unlock()
			if !enabled {
				if len(sockets) > 0 {
					closeSockets()
				}
				a.mu.Lock()
				a.nearby = map[string]PeerView{}
				a.discoveryState = "off"
				a.mu.Unlock()
				lastSignature = ""
				return
			}
			var ifs []lanInterface
			if a.cfg.Platform == "android" {
				a.nativeAddrMu.RLock()
				ips := []net.IP{}
				for _, ip := range a.nativeAddresses {
					if parsed := net.ParseIP(ip); parsed != nil && parsed.To4() != nil {
						ips = append(ips, parsed.To4())
					}
				}
				a.nativeAddrMu.RUnlock()
				ifs = []lanInterface{{iface: nil, ips: ips}}
			} else {
				ifs = discoveryInterfaces()
			}
			var signature strings.Builder
			for _, r := range ifs {
				if r.iface != nil {
					signature.WriteString(r.iface.Name)
				} else {
					signature.WriteString("native-default")
				}
				for _, ip := range r.ips {
					signature.WriteString(ip.String())
				}
			}
			a.nativeAddrMu.RLock()
			for _, ip := range a.nativeAddresses {
				signature.WriteString(ip)
			}
			a.nativeAddrMu.RUnlock()
			key := signature.String()
			if force || key != lastSignature || time.Since(lastRebind) > 45*time.Second || len(sockets) == 0 && time.Since(lastRebind) > 12*time.Second {
				closeSockets()
				lastSignature = key
				lastRebind = time.Now()
				if len(ifs) == 0 {
					ifs = []lanInterface{{iface: nil}}
				}
				for _, row := range ifs {
					s, err := net.ListenMulticastUDP("udp4", row.iface, group)
					if err != nil {
						continue
					}
					_ = s.SetReadBuffer(64 << 10)
					sockets = append(sockets, s)
					readers.Add(1)
					go func(c *net.UDPConn) {
						defer readers.Done()
						buf := make([]byte, 1000)
						for {
							n, src, e := c.ReadFromUDP(buf)
							if e != nil {
								return
							}
							if n == len(buf) {
								continue
							}
							a.onAnnouncement(buf[:n], src)
						}
					}(s)
				}
				a.mu.Lock()
				if len(sockets) > 0 {
					a.discoveryState = "listening"
				} else {
					a.discoveryState = "manual"
				}
				a.mu.Unlock()
			}
			payload, _ := json.Marshal(announce{Protocol: "offlinebridge/v1", ID: a.id.Local().ID, Name: name, Port: a.lanPort})
			// Send one packet per available LAN IPv4 source. When the OS hides
			// interface enumeration (Android), use the default multicast route.
			sent := false
			for _, row := range ifs {
				for _, ip := range row.ips {
					c, err := net.DialUDP("udp4", &net.UDPAddr{IP: ip}, group)
					if err != nil {
						continue
					}
					_ = c.SetWriteDeadline(time.Now().Add(500 * time.Millisecond))
					_, err = c.Write(payload)
					c.Close()
					sent = sent || err == nil
				}
			}
			if !sent {
				c, err := net.DialUDP("udp4", nil, group)
				if err == nil {
					_ = c.SetWriteDeadline(time.Now().Add(500 * time.Millisecond))
					_, _ = c.Write(payload)
					c.Close()
				}
			}
		}
		refresh(true)
		for {
			select {
			case <-a.ctx.Done():
				return
			case <-tick.C:
				refresh(false)
			case <-a.discoveryWake:
				refresh(true)
			}
		}
	}()
	go func() {
		defer a.wg.Done()
		tick := time.NewTicker(5 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-a.ctx.Done():
				return
			case <-tick.C:
				a.pingKnown()
			}
		}
	}()
}
func (a *App) notifyDiscoveryChange() {
	if a.discoveryWake != nil {
		select {
		case a.discoveryWake <- struct{}{}:
		default:
		}
	}
}
func (a *App) onAnnouncement(data []byte, src *net.UDPAddr) {
	if src == nil || len(data) > 1000 {
		return
	}
	// Ignore malformed, non-local and self datagrams. The network never grants
	// trust; names are display hints only and escaped by the UI.
	var p announce
	if json.Unmarshal(data, &p) != nil || p.Protocol != "offlinebridge/v1" || p.ID == a.id.Local().ID || !identity.ValidID(p.ID) || !safeName(p.Name) || p.Port < 1 || p.Port > 65535 {
		return
	}
	address := net.JoinHostPort(src.IP.String(), strconv.Itoa(p.Port))
	if !validAddress(address) {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.disk.Settings.Discovery {
		return
	}
	if len(a.nearby) > 256 {
		for k, v := range a.nearby {
			if time.Since(v.LastSeen) > 30*time.Second {
				delete(a.nearby, k)
			}
		}
	}
	if len(a.nearby) < 256 || a.nearby[p.ID].ID != "" {
		a.nearby[p.ID] = PeerView{ID: p.ID, Name: p.Name, Address: address, LastSeen: time.Now(), Online: true}
	}
}

// Discovery addresses are authenticated with an actual pinned TLS challenge
// before any trusted endpoint is changed. No requests to unknown devices.
func (a *App) pingKnown() {
	type candidate struct{ id, addr string }
	peers := a.id.Peers()
	if len(peers) == 0 {
		return
	}
	candidates := []candidate{}
	a.mu.Lock()
	start := a.pingCursor % len(peers)
	limit := len(peers)
	if limit > 12 {
		limit = 12
	}
	for i := 0; i < limit; i++ {
		p := peers[(start+i)%len(peers)]
		addr := a.disk.Addresses[p.ID]
		if near, ok := a.nearby[p.ID]; ok && time.Since(near.LastSeen) < 20*time.Second {
			addr = near.Address
		}
		if validAddress(addr) {
			candidates = append(candidates, candidate{p.ID, addr})
		}
	}
	a.pingCursor = (start + limit) % len(peers)
	a.mu.Unlock()
	var wg sync.WaitGroup
	throttle := make(chan struct{}, 4)
loop:
	for _, item := range candidates {
		if a.ctx.Err() != nil {
			break
		}
		c := item
		select {
		case throttle <- struct{}{}:
		case <-a.ctx.Done():
			break loop
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-throttle }()
			client := a.peerClient(c.id)
			defer client.CloseIdleConnections()
			ctx, cancel := context.WithTimeout(a.ctx, 1200*time.Millisecond)
			defer cancel()
			var reply struct {
				ID      string `json:"id"`
				Version string `json:"version"`
			}
			err := peerJSON(ctx, client, c.addr, "GET", "/v1/ping", nil, &reply)
			if err != nil || reply.ID != c.id {
				return
			}
			a.mu.Lock()
			defer a.mu.Unlock()
			if _, ok := a.id.Peer(c.id); !ok {
				return
			}
			a.seen[c.id] = time.Now()
			if a.disk.Addresses[c.id] != c.addr {
				old := a.disk.Addresses[c.id]
				a.disk.Addresses[c.id] = c.addr
				if a.saveLocked() != nil {
					a.disk.Addresses[c.id] = old
				}
			}
		}()
	}
	wg.Wait()
}
func (a *App) setAddress(peerID, address string) error {
	if _, ok := a.id.Peer(peerID); !ok {
		return fmt.Errorf("device is not paired")
	}
	if !validAddress(address) {
		return fmt.Errorf("enter a local IP address and port")
	}
	client := a.peerClient(peerID)
	defer client.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(a.ctx, 10*time.Second)
	defer cancel()
	var reply struct {
		ID      string `json:"id"`
		Version string `json:"version"`
	}
	if err := peerJSON(ctx, client, address, "GET", "/v1/ping", nil, &reply); err != nil || reply.ID != peerID {
		return fmt.Errorf("could not verify the paired device at that address")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.id.Peer(peerID); !ok {
		return fmt.Errorf("device is no longer paired")
	}
	old := a.disk.Addresses[peerID]
	a.disk.Addresses[peerID] = address
	a.seen[peerID] = time.Now()
	if err := a.saveLocked(); err != nil {
		a.disk.Addresses[peerID] = old
		return err
	}
	return nil
}
