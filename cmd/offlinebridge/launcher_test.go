package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func ownedDir(t *testing.T) string {
	t.Helper()
	base := t.TempDir()
	p := filepath.Join(base, "private")
	if e := preparePrivateDir(p); e != nil {
		t.Fatal(e)
	}
	return p
}
func exampleReady(t *testing.T) readyInfo {
	t.Helper()
	s, e := secret(24)
	if e != nil {
		t.Fatal(e)
	}
	return readyInfo{URL: "http://127.0.0.1:18123/?open=" + s, DeviceID: strings.Repeat("a", 64), Version: "test", PID: os.Getpid(), PeerAddress: "127.0.0.1:17432"}
}
func TestValidLaunchURL(t *testing.T) {
	good := exampleReady(t).URL
	if !validUIURL(good) {
		t.Fatal("valid URL rejected")
	}
	for _, s := range []string{strings.Replace(good, "127.0.0.1", "localhost", 1), strings.Replace(good, "127.0.0.1", "192.168.1.3", 1), good + "&open=x", good + "#x", strings.Replace(good, "http://", "https://", 1), strings.Replace(good, "127.0.0.1", "somebody@127.0.0.1", 1), strings.Replace(good, "/?", "/another?", 1), strings.Replace(good, "18123", "018123", 1), "file:///windows/system32", "http://127.0.0.1:9000/?open=x"} {
		if validUIURL(s) {
			t.Fatal("accepted invalid launch URL")
		}
	}
}
func TestSecureSingleInstanceControl(t *testing.T) {
	dir := ownedDir(t)
	cs, err := startControl(dir, func() readyInfo { return exampleReady(t) })
	if err != nil {
		t.Fatal(err)
	}
	defer cs.close()
	a, err := reopen(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	b, err := reopen(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if !a.Reopened || a.PID != os.Getpid() || !b.Reopened || a.URL == b.URL {
		t.Fatal("invalid reopen result or duplicate bootstrap")
	}
	cs.close()
	if _, err = readControl(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("session marker remained after close", err)
	}
}
func replaceTestRecord(t *testing.T, state string, rec controlRecord) {
	t.Helper()
	d, e := json.Marshal(rec)
	if e != nil {
		t.Fatal(e)
	}
	b, e := protectRecord(d)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(state, controlName), b, 0600); e != nil {
		t.Fatal(e)
	}
}
func TestStaleControlCannotTrustDifferentListener(t *testing.T) {
	a, b := ownedDir(t), ownedDir(t)
	one, e := startControl(a, func() readyInfo { return exampleReady(t) })
	if e != nil {
		t.Fatal(e)
	}
	defer one.close()
	two, e := startControl(b, func() readyInfo { return exampleReady(t) })
	if e != nil {
		t.Fatal(e)
	}
	defer two.close()
	r1, e := readControl(a)
	if e != nil {
		t.Fatal(e)
	}
	r2, e := readControl(b)
	if e != nil {
		t.Fatal(e)
	}
	original := r1
	r1.Address = r2.Address
	r1.Token = r2.Token
	replaceTestRecord(t, a, r1)
	if _, e = reopen(context.Background(), a); e == nil {
		t.Fatal("different ephemeral TLS identity accepted")
	}
	r1 = original
	r1.Token = r2.Token
	replaceTestRecord(t, a, r1)
	if _, e = reopen(context.Background(), a); e == nil {
		t.Fatal("wrong local authorization accepted")
	}
	replaceTestRecord(t, a, original)
	if _, e = reopen(context.Background(), a); e != nil {
		t.Fatal("valid receipt not recoverable", e)
	}
}
func TestRefuseUnrecognizedRecord(t *testing.T) {
	dir := ownedDir(t)
	marker := filepath.Join(dir, controlName)
	old := []byte("not an OfflineBridge record")
	if e := os.WriteFile(marker, old, 0600); e != nil {
		t.Fatal(e)
	}
	if s, e := startControl(dir, func() readyInfo { return exampleReady(t) }); e == nil {
		s.close()
		t.Fatal("overwrote unrecognized record")
	}
	contents, e := os.ReadFile(marker)
	if e != nil || !bytes.Equal(old, contents) {
		t.Fatal("existing contents changed")
	}
}
func TestReadyFileIsNoClobber(t *testing.T) {
	dir := ownedDir(t)
	p := filepath.Join(dir, "result.json")
	first := exampleReady(t)
	if e := writeReady(p, first); e != nil {
		t.Fatal(e)
	}
	if e := writeReady(p, exampleReady(t)); e == nil {
		t.Fatal("replaced preexisting file")
	}
	b, e := os.ReadFile(p)
	if e != nil {
		t.Fatal(e)
	}
	var got readyInfo
	if json.Unmarshal(b, &got) != nil || first.URL != got.URL {
		t.Fatal("original ready file changed")
	}
	if runtime.GOOS != "windows" {
		i, _ := os.Stat(p)
		if i.Mode().Perm()&0077 != 0 {
			t.Fatal("insecure file permissions")
		}
	}
}
func TestVersionAndHelpNoSideEffects(t *testing.T) {
	var out bytes.Buffer
	if err := run(context.Background(), options{version: true}, &out, func(string) error { return errors.New("should not launch") }); err != nil || !strings.Contains(out.String(), "OfflineBridge") {
		t.Fatal(err)
	}
	if _, err := parse([]string{"--unexpected"}, io.Discard); err == nil {
		t.Fatal("unexpected options accepted")
	}
}
func TestProductionEntrypointReopensAndQuits(t *testing.T) {
	dir := ownedDir(t)
	inbox := filepath.Join(t.TempDir(), "inbox")
	readyDir := ownedDir(t)
	o := options{stateDir: dir, inbox: inbox, name: "Entry smoke", listen: "127.0.0.1:0", noOpen: true, noDiscovery: true, readyFile: filepath.Join(readyDir, "first.json")}
	neverOpen := func(string) error { return errors.New("unexpected browser launch") }
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- run(ctx, o, io.Discard, neverOpen) }()
	waitReady := func(p string) readyInfo {
		t.Helper()
		for k := 0; k < 250; k++ {
			if b, e := os.ReadFile(p); e == nil {
				var r readyInfo
				if e = json.Unmarshal(b, &r); e != nil {
					t.Fatal(e)
				}
				return r
			}
			select {
			case e := <-done:
				t.Fatalf("owner exited early: %v", e)
			default:
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("ready file not created")
		return readyInfo{}
	}
	first := waitReady(o.readyFile)
	o.readyFile = filepath.Join(readyDir, "second.json")
	if err := run(ctx, o, io.Discard, neverOpen); err != nil {
		t.Fatal(err)
	}
	second := waitReady(o.readyFile)
	if first.Reopened || !second.Reopened || first.PID != second.PID || first.DeviceID != second.DeviceID || first.URL == second.URL {
		t.Fatal("duplicate process, identity or launch link")
	}
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 4 * time.Second}
	req, e := http.NewRequestWithContext(ctx, "GET", second.URL, nil)
	if e != nil {
		t.Fatal(e)
	}
	res, e := client.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	io.Copy(io.Discard, res.Body)
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("UI bootstrap returned %d", res.StatusCode)
	}
	parsed, e := url.Parse(second.URL)
	if e != nil {
		t.Fatal(e)
	}
	origin := parsed.Scheme + "://" + parsed.Host
	res, e = client.Get(origin + "/api/state")
	if e != nil {
		t.Fatal(e)
	}
	var snapshot map[string]any
	e = json.NewDecoder(res.Body).Decode(&snapshot)
	res.Body.Close()
	if e != nil || res.StatusCode != 200 || snapshot["self"] == nil {
		t.Fatal("could not load authenticated UI state")
	}
	req, e = http.NewRequestWithContext(ctx, "POST", origin+"/api/action", strings.NewReader(`{"action":"quit"}`))
	if e != nil {
		t.Fatal(e)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", origin)
	res, e = client.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatal("quit rejected", res.StatusCode)
	}
	select {
	case e = <-done:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(6 * time.Second):
		t.Fatal("quit did not stop owner")
	}
	client.CloseIdleConnections()
	if _, e = readControl(dir); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("stale metadata after quit")
	}
}
func TestExplicitBadReadyPathFailsBeforeStart(t *testing.T) {
	parent := ownedDir(t)
	p := filepath.Join(parent, "already-exists")
	if e := os.WriteFile(p, []byte("intact"), 0600); e != nil {
		t.Fatal(e)
	}
	err := run(context.Background(), options{stateDir: filepath.Join(parent, "state"), inbox: filepath.Join(parent, "inbox"), noOpen: true, readyFile: p}, io.Discard, func(string) error { return nil })
	if err == nil {
		t.Fatal("did not reject existing readiness file")
	}
	b, _ := os.ReadFile(p)
	if string(b) != "intact" {
		t.Fatal("modified existing data")
	}
	if _, e := os.Stat(filepath.Join(parent, "state", "identity")); !errors.Is(e, os.ErrNotExist) {
		t.Fatal(fmt.Sprintf("started service despite invalid test target: %v", e))
	}
}

func TestRefuseUnrelatedStateAndOverlappingInbox(t *testing.T) {
	dir := ownedDir(t)
	if e := os.WriteFile(filepath.Join(dir, "family-notes.txt"), []byte("keep exactly"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := dedicatedState(dir); e == nil {
		t.Fatal("repurposed unrelated existing directory")
	}
	if _, e := os.Stat(filepath.Join(dir, ownershipMarker)); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("created ownership marker in unrelated directory")
	}
	b, e := os.ReadFile(filepath.Join(dir, "family-notes.txt"))
	if e != nil || string(b) != "keep exactly" {
		t.Fatal("modified unrelated data")
	}
	for _, in := range []string{dir, filepath.Join(dir, "identity"), filepath.Dir(dir)} {
		if e = checkInbox(dir, in); e == nil {
			t.Fatal("allowed overlapping inbox", in)
		}
	}
	if e = checkInbox(dir, filepath.Join(t.TempDir(), "new", "inbox")); e != nil {
		t.Fatal(e)
	}
}
func TestNewStateMarkerIsConcurrentAndIdempotent(t *testing.T) {
	dir := ownedDir(t)
	result := make(chan error, 16)
	for i := 0; i < 16; i++ {
		go func() { result <- dedicatedState(dir) }()
	}
	for i := 0; i < 16; i++ {
		if e := <-result; e != nil {
			t.Fatal(e)
		}
	}
	if e := dedicatedState(dir); e != nil {
		t.Fatal(e)
	}
}
