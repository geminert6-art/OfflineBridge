package app

import (
	"errors"
	"fmt"
	"net/url"
	"offlinebridge/internal/syncplan"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func actionableCountLimit(message string) bool {
	return strings.Contains(message, "16,384 included files") && strings.Contains(message, "matching exclusions on both devices") && !strings.Contains(message, "private-name-")
}
func TestSyncOverIncludedFileLimitExplainsLocalAndRemoteWithoutPath(t *testing.T) {
	a, b, _, _ := syncPair(t)
	left, right := t.TempDir(), t.TempDir()
	p, e := a.addProfile(b.id.Local().ID, "Count limit test", left)
	if e != nil {
		t.Fatal(e)
	}
	q, e := b.addProfile(a.id.Local().ID, "Count limit test", right)
	if e != nil {
		t.Fatal(e)
	}
	v, e := a.previewSync(p.ID)
	if e != nil || len(v.Actions) != 0 {
		t.Fatal(e, v.Actions)
	}
	p, _ = a.getProfile(p.ID)
	q, _ = b.getProfile(q.ID)
	for i := 0; i <= syncplan.MaxFiles; i++ {
		if e = os.WriteFile(filepath.Join(left, fmt.Sprintf("private-name-%05d.txt", i)), nil, 0600); e != nil {
			t.Fatal(e)
		}
	}
	local, e := a.previewSync(p.ID)
	if !errors.Is(e, syncplan.ErrLimit) || local.ID != "" || !actionableCountLimit(e.Error()) {
		t.Fatal(local.ID, e)
	}
	remote, e := b.previewSync(q.ID)
	var pe *peerHTTPError
	if !errors.As(e, &pe) || pe.Code != 409 || remote.ID != "" || !actionableCountLimit(pe.Message) {
		t.Fatal(remote.ID, e)
	}
	c := b.peerClient(a.id.Local().ID)
	defer c.CloseIdleConnections()
	path := "/v1/sync/manifest?name=" + url.QueryEscape(p.Name) + "&grantId=" + p.ID + "&sourceGrantId=" + q.ID
	var body map[string]string
	if code := peerTestRequest(t, c, "https://"+a.PeerAddress(), "GET", path, nil, &body, ""); code != 409 || !actionableCountLimit(body["error"]) {
		t.Fatal(code, body)
	}
	for _, x := range []struct {
		a *App
		p Profile
	}{{a, p}, {b, q}} {
		base, er := x.a.readBaseline(x.p)
		if er != nil || len(base) != 0 || len(x.a.rx.List()) != 0 {
			t.Fatal(len(base), er)
		}
		x.a.mu.Lock()
		n := len(x.a.disk.Jobs)
		x.a.mu.Unlock()
		if n != 0 {
			t.Fatal(n)
		}
	}
}
