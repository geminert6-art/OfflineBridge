//go:build darwin && !ios && cgo

package identity

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Run under an unlocked disposable default login Keychain (tools/apple-ci.sh).
// A legacy identity must keep its fingerprint (and all existing peer pins).
func TestMacKeychainIdentityMigrationAndLoss(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, identityFile)
	d, e := newIdentity(time.Now())
	if e != nil {
		t.Fatal(e)
	}
	cleartext, e := json.Marshal(d)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(path, cleartext, 0600); e != nil {
		t.Fatal(e)
	}
	migrated, e := Open(dir, "Mac")
	if e != nil {
		t.Fatal(e)
	}
	if migrated.Local().ID != FingerprintDER(d.Certificate) {
		t.Fatal("identity changed during migration")
	}
	pointer, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = keychainRef(pointer); e != nil || bytes.Contains(pointer, []byte("privateKey")) {
		t.Fatal("expected keychain reference only", e)
	}
	t.Cleanup(func() { discardNewSecret(pointer) })
	reopened, e := Open(dir, "Reopened")
	if e != nil || reopened.Local().ID != migrated.Local().ID {
		t.Fatal("failed to load keychain identity", e)
	}
	var nonexistent [16]byte
	if _, e = rand.Read(nonexistent[:]); e != nil {
		t.Fatal(e)
	}
	missing := []byte(keychainPrefix + hex.EncodeToString(nonexistent[:]))
	for _, bad := range [][]byte{missing, []byte(`{"version":1,"privateKey":"AA=="}`), []byte(keychainPrefix + "bad")} {
		if e = os.WriteFile(path, bad, 0600); e != nil {
			t.Fatal(e)
		}
		if _, e = Open(dir, "Mac"); e == nil {
			t.Fatal("accepted an invalid or missing keychain identity")
		}
		unchanged, e := os.ReadFile(path)
		if e != nil || !bytes.Equal(unchanged, bad) {
			t.Fatal("overwrote damaged identity", e)
		}
	}
}
