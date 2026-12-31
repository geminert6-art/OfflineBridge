package app

import (
	"bytes"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A host-side test of the iOS ENGINE contract, not a simulator, device or
// Apple local-network permission test. No broadcast, multicast or packet scan.
func TestIOSProfileManualPairAndPrivateTwoWayTransfer(t *testing.T) {
	dir := t.TempDir()
	phone, err := Start(Config{Platform: "ios", Name: "iPhone test", StateDir: dir, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { phone.Close() })
	if !phone.cfg.DisableDiscovery || phone.disk.Settings.Discovery || phone.discoveryWake != nil {
		t.Fatal("raw discovery started")
	}
	enables := true
	if e := phone.updateSettings(actionInput{Discovery: &enables}); e == nil {
		t.Fatal("raw discovery could be turned on")
	}
	caps := phone.state()["capabilities"].(map[string]any)
	for _, k := range []string{"iosBridge", "iosMirror", "discoveryModeManualOnly"} {
		if caps[k] != true {
			t.Fatalf("missing %s", k)
		}
	}
	for _, k := range []string{"androidBridge", "androidMirror", "canQuit", "nativeFolderPicker", "openInbox"} {
		if caps[k] != false {
			t.Fatalf("incorrect mobile capability %s", k)
		}
	}
	for _, action := range []string{"quit", "chooseFolder", "openInbox", "createInvite"} {
		req := httptest.NewRequest(http.MethodPost, "/api/action", strings.NewReader(fmt.Sprintf(`{"action":%q}`, action)))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		phone.handleAction(w, req)
		if w.Result().StatusCode != 400 {
			t.Fatalf("%s escaped mobile policy: %d", action, w.Result().StatusCode)
		}
	}
	pc := startTestApp(t, "Desktop test", "", "")
	pweb, desk := browser(t, phone), browser(t, pc)
	pairApps(t, pc, phone, desk, pweb)
	other := t.TempDir()
	if e := phone.updateSettings(actionInput{ReceiveRoot: &other}); e != nil || phone.disk.Settings.ReceiveRoot != filepath.Join(dir, "Inbox") {
		t.Fatal("mobile receive confinement", e)
	}
	prof, e := phone.addProfile(pc.id.Local().ID, "Apple projects", other)
	if e != nil || prof.Root != filepath.Join(dir, "AppleSync") {
		t.Fatal("mobile mirror confinement", prof.Root, e)
	}
	if e = phone.BeginNativeMirrorOperation(); e != nil {
		t.Fatal(e)
	}
	phone.EndNativeMirrorOperation()
	for _, tc := range []struct {
		from, to   *App
		fw, tw     *browserAPI
		name, body string
	}{
		{pc, phone, desk, pweb, "from desktop.txt", "confirmed into the private Inbox"},
		{phone, pc, pweb, desk, "from iPhone.txt", "opposite direction over the same approved pin"},
	} {
		stage := tc.fw.stage(tc.name, []byte(tc.body))
		var job SendJob
		tc.fw.action(map[string]any{"action": "send", "peerId": tc.to.id.Local().ID, "files": []string{stage.ID}}, &job)
		var incoming string
		waitFor(t, 5*time.Second, func() bool {
			for _, o := range tc.to.rx.List() {
				if o.PeerID == tc.from.id.Local().ID && o.Status == "pending" {
					incoming = o.ID
					return true
				}
			}
			return false
		}, "pending reviewed offer")
		path := filepath.Join(tc.to.cfg.ReceiveRoot, tc.name)
		if _, e := os.Stat(path); !os.IsNotExist(e) {
			t.Fatalf("pre-approval write: %v", e)
		}
		input := map[string]any{"action": "accept", "id": incoming}
		if tc.to == phone {
			input["destination"] = other
		}
		tc.tw.action(input, nil)
		waitFor(t, 12*time.Second, func() bool { j, _, _ := tc.from.getJob(job.ID); return j.Status == "completed" }, "approved transfer")
		got, e := os.ReadFile(path)
		if e != nil || !bytes.Equal(got, []byte(tc.body)) {
			t.Fatal("transfer mismatch", e)
		}
	}
	entries, e := os.ReadDir(other)
	if e != nil || len(entries) != 0 {
		t.Fatal("external tree accessed", e)
	}
}

func TestIOSNativeAddressHintsAndRootLimits(t *testing.T) {
	state := t.TempDir()
	unapproved := filepath.Join(t.TempDir(), "untouched")
	for _, c := range []Config{{StateDir: state, Platform: "ios", SyncRoot: unapproved}, {StateDir: state, Platform: "ios", ReceiveRoot: unapproved}} {
		if a, e := Start(c); e == nil {
			a.Close()
			t.Fatal("unexpected external grant")
		}
	}
	if _, e := os.Stat(unapproved); !os.IsNotExist(e) {
		t.Fatal("changed external root", e)
	}
	// No network listeners beyond an inert test double. This catches regressions
	// to generic host interface enumeration and stubs that accept public addresses.
	a := &App{cfg: Config{Platform: "ios"}, lanPort: 4567, lanListener: appleTestListener{}}
	if got := a.addresses(); len(got) != 1 || got[0] != "127.0.0.1:4567" {
		t.Fatal("unexpected interface hint", got)
	}
	a.SetNativeAddresses([]string{"8.8.8.8", "127.0.0.1", "192.168.2.77", "bad:port", "192.168.2.77"})
	if got := a.addresses(); len(got) != 2 || got[0] != "192.168.2.77:4567" {
		t.Fatal("wrong filtered invitation hints", got)
	}
}

type appleTestListener struct{ net.Listener }

func (appleTestListener) Addr() net.Addr { return &net.TCPAddr{IP: net.IPv4zero, Port: 4567} }

// Reproduce Apple TN2285's container move without depending on simulator APIs:
// move the complete private tree, or replace just its mirror. Same-role + same
// directory identity can continue. A clone, external path or disabled grant cannot.
func TestIOSContainerMoveRequiresSameApprovedMirror(t *testing.T) {
	for _, mode := range []string{"same-directory", "replaced-directory", "other-role", "revoked"} {
		t.Run(mode, func(t *testing.T) {
			base := t.TempDir()
			oldDir, newDir := filepath.Join(base, "old-container"), filepath.Join(base, "new-container")
			start := func(dir string) *App {
				t.Helper()
				a, e := Start(Config{Platform: "ios", Name: "iPhone test", StateDir: dir, ListenAddr: "127.0.0.1:0"})
				if e != nil {
					t.Fatal(e)
				}
				return a
			}
			first := start(oldDir)
			t.Cleanup(func() { first.Close() })
			peer := startTestApp(t, "Desktop", "", "")
			if e := first.id.Trust(peer.id.Local()); e != nil {
				t.Fatal(e)
			}
			p, e := first.addProfile(peer.id.Local().ID, "Projects", "")
			if e != nil {
				t.Fatal(e)
			}
			if mode == "other-role" || mode == "revoked" {
				first.mu.Lock()
				if mode == "other-role" {
					p.Root = filepath.Join(oldDir, "Elsewhere", "AppleSync")
				} else {
					p.Enabled = false
				}
				first.disk.Profiles[p.ID] = p
				e = first.saveLocked()
				first.mu.Unlock()
				if e != nil {
					t.Fatal(e)
				}
			}
			if e = first.Close(); e != nil {
				t.Fatal(e)
			}
			if e = os.Rename(oldDir, newDir); e != nil {
				t.Fatal(e)
			}
			if mode == "replaced-directory" {
				dir := filepath.Join(newDir, "AppleSync")
				if e = os.Rename(dir, filepath.Join(newDir, "retained-old-mirror")); e != nil {
					t.Fatal(e)
				}
				if e = os.Mkdir(dir, 0700); e != nil {
					t.Fatal(e)
				}
			}
			after := start(newDir)
			defer after.Close()
			got, ok := after.getProfile(p.ID)
			if !ok {
				t.Fatal("previous grant lost")
			}
			if mode == "same-directory" {
				if !got.Enabled || got.Root != filepath.Join(newDir, "AppleSync") || got.RootIdentity != p.RootIdentity {
					t.Fatal("stable private mirror required new consent", got)
				}
				if _, e = after.activeGrant(p.ID); e != nil {
					t.Fatal("relocated grant inactive", e)
				}
			} else if got.Enabled {
				t.Fatalf("%s received fresh access", mode)
			}
		})
	}
}
