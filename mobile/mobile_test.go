package mobile

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// Inspect pure config on every OS rather than claiming a simulated platform
// has exercised the native Keychain or networking permission prompt.
func TestMobileConfigKeepsDistinctPlatformContracts(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "OfflineBridge")
	for _, tc := range []struct {
		os, mirror, label string
		disable           bool
	}{{"ios", "AppleSync", "iPhone or iPad", true}, {"android", "AndroidSync", "Android", false}} {
		cfg, err := mobileConfig(tc.os, dir, "", true)
		if err != nil || cfg.StateDir != dir || cfg.Platform != tc.os || cfg.ReceiveRoot != filepath.Join(dir, "Inbox") || cfg.SyncRoot != filepath.Join(dir, tc.mirror) || cfg.Name != tc.label || cfg.DisableDiscovery != tc.disable {
			t.Fatalf("wrong %s config: %#v, %v", tc.os, cfg, err)
		}
		if _, err := mobileConfig(tc.os, dir, "device", false); err == nil {
			t.Fatal("identity accepted before native key protection")
		}
		for _, bad := range []string{"", "relative", string(filepath.Separator), dir + string(filepath.Separator) + "."} {
			if _, err := mobileConfig(tc.os, bad, "test", true); err == nil {
				t.Errorf("accepted %q", bad)
			}
		}
	}
	if _, err := mobileConfig("linux", dir, "test", true); err == nil {
		t.Fatal("desktop silently accepted as mobile")
	}
}

func TestPreparePrivateDirsRejectsLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("mobile sandbox uses POSIX directory permissions")
	}
	dir := filepath.Join(t.TempDir(), "state")
	cfg, err := mobileConfig("ios", dir, "test", true)
	if err != nil {
		t.Fatal(err)
	}
	if err = preparePrivateDirs(cfg); err != nil {
		t.Fatal(err)
	}
	if err = preparePrivateDirs(cfg); err != nil {
		t.Fatal("non-idempotent dirs", err)
	}
	for _, child := range []string{"Inbox", "AppleSync", "AppleExports", "AppleStaging"} {
		info, e := os.Lstat(filepath.Join(dir, child))
		if e != nil || !info.IsDir() {
			t.Fatal(child, e)
		}
	}
	outside := t.TempDir()
	if err = os.Chmod(outside, 0755); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(cfg.SyncRoot); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(outside, cfg.SyncRoot); err != nil {
		t.Skip("symlink unavailable", err)
	}
	before, err := os.Stat(outside)
	if err != nil {
		t.Fatal(err)
	}
	if err = preparePrivateDirs(cfg); err == nil {
		t.Fatal("linked mirror was accepted")
	}
	after, err := os.Stat(outside)
	if err != nil {
		t.Fatal(err)
	}
	if before.Mode() != after.Mode() {
		t.Fatal("permissions of external path changed")
	}
}
