package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"offlinebridge/internal/transfer"
)

func TestConditionalCompactStateExactAndAuthenticated(t *testing.T) {
	a := startTestApp(t, "Conditional fixture", "", "")
	boot := strings.TrimPrefix(a.URL(), a.localOrigin)
	bootstrap := localRequest(a, "GET", boot, "", "", nil)
	if bootstrap.Code != http.StatusSeeOther || len(bootstrap.Result().Cookies()) != 1 {
		t.Fatal("local bootstrap", bootstrap.Code)
	}
	cookie := bootstrap.Result().Cookies()[0]
	request := func(path, verb, host, check string, known []string, c *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(verb, a.localOrigin+path, nil)
		if host != "" {
			r.Host = host
		}
		if check != "" {
			r.Header.Set(stateCheckHeader, check)
		}
		for _, v := range known {
			r.Header.Add(stateKnownHeader, v)
		}
		if c != nil {
			r.AddCookie(c)
			r.Header.Set("Origin", a.localOrigin)
		}
		w := httptest.NewRecorder()
		a.handleLocal(w, r)
		return w
	}
	const compact = "/api/state?view=compact"
	snapshot := request(compact, "GET", "", "1", nil, cookie)
	tag := snapshot.Header().Get(stateTagHeader)
	sum := sha256.Sum256(snapshot.Body.Bytes())
	if snapshot.Code != http.StatusOK || tag != hex.EncodeToString(sum[:]) || !json.Valid(snapshot.Body.Bytes()) || snapshot.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("initial exact snapshot", snapshot.Code, snapshot.Header())
	}
	unchanged := request(compact, "GET", "", "1", []string{tag}, cookie)
	if unchanged.Code != http.StatusNoContent || unchanged.Body.Len() != 0 || unchanged.Header().Get(stateTagHeader) != tag || unchanged.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("unchanged should be empty 204", unchanged.Code, unchanged.Header(), unchanged.Body.Len())
	}
	legacy := request(compact, "GET", "", "", []string{tag}, cookie)
	if legacy.Code != http.StatusOK || legacy.Header().Get(stateTagHeader) != "" || !bytes.Equal(legacy.Body.Bytes(), snapshot.Body.Bytes()) {
		t.Fatal("legacy compact changed or unexpectedly conditional")
	}
	for _, known := range [][]string{{""}, {"*"}, {strings.ToUpper(tag)}, {tag + "," + tag}, {tag, tag}, {strings.Repeat("0", 64)}} {
		w := request(compact, "GET", "", "1", known, cookie)
		if w.Code != 200 || w.Header().Get(stateTagHeader) != tag || !bytes.Equal(w.Body.Bytes(), snapshot.Body.Bytes()) {
			t.Fatal("malformed/unknown tag did not return exact full current body", w.Code, known)
		}
	}
	for _, opts := range []struct{ path, check string }{{"/api/state", "1"}, {compact, "0"}, {compact, "yes"}} {
		w := request(opts.path, "GET", "", opts.check, []string{tag}, cookie)
		if w.Code != 200 || w.Header().Get(stateTagHeader) != "" || w.Body.Len() == 0 {
			t.Fatal("conditional response entered without precise compact opt-in", opts, w.Code)
		}
	}
	for _, opts := range []struct {
		host, verb string
		c          *http.Cookie
		want       int
	}{
		{"", "GET", nil, 401}, {"evil.example", "GET", cookie, 403}, {"", "POST", cookie, 405},
	} {
		w := request(compact, opts.verb, opts.host, "1", []string{tag}, opts.c)
		if w.Code != opts.want || w.Header().Get(stateTagHeader) != "" {
			t.Fatal("unauthorized/method response leaked a tag", opts.want, w.Code)
		}
	}
	// New pending offer must invalidate the exact tag and remain unpublished.
	sumFile := sha256.Sum256([]byte("data"))
	offer, err := a.rx.CreateOffer("synthetic-peer", []transfer.File{{Path: "never-auto-approve.txt", Size: 4, SHA256: hex.EncodeToString(sumFile[:])}})
	if err != nil {
		t.Fatal(err)
	}
	pending := request(compact, "GET", "", "1", []string{tag}, cookie)
	next := pending.Header().Get(stateTagHeader)
	sum = sha256.Sum256(pending.Body.Bytes())
	if pending.Code != 200 || next == tag || next != hex.EncodeToString(sum[:]) || !bytes.Contains(pending.Body.Bytes(), []byte(offer.ID)) || !bytes.Contains(pending.Body.Bytes(), []byte("pending")) {
		t.Fatal("new offer not visible", pending.Code)
	}
	if err := a.rx.Reject(offer.ID); err != nil {
		t.Fatal(err)
	}
	rejected := request(compact, "GET", "", "1", []string{next}, cookie)
	if rejected.Code != 200 || rejected.Header().Get(stateTagHeader) == next || !bytes.Contains(rejected.Body.Bytes(), []byte("rejected")) {
		t.Fatal("rejected receipt not visible", rejected.Code)
	}
	current := rejected.Header().Get(stateTagHeader)
	a.mu.Lock()
	a.disk.Settings.DeviceName = "Renamed in test"
	a.mu.Unlock()
	renamed := request(compact, "GET", "", "1", []string{current}, cookie)
	if renamed.Code != 200 || renamed.Header().Get(stateTagHeader) == current || !bytes.Contains(renamed.Body.Bytes(), []byte("Renamed in test")) {
		t.Fatal("setting mutation hidden", renamed.Code)
	}
	a.mu.Lock()
	a.sessions[cookie.Value] = time.Now().Add(-time.Minute)
	a.mu.Unlock()
	expired := request(compact, "GET", "", "1", []string{renamed.Header().Get(stateTagHeader)}, cookie)
	if expired.Code != 401 || expired.Header().Get(stateTagHeader) != "" {
		t.Fatal("expired auth bypassed on known tag", expired.Code)
	}
}

func TestConditionalCompactReceiptsPreserveFreshMetadata(t *testing.T) {
	a := startTestApp(t, "Receipt conditional fixture", "", "")
	bootstrap := localRequest(a, "GET", strings.TrimPrefix(a.URL(), a.localOrigin), "", "", nil)
	cookie := bootstrap.Result().Cookies()[0]
	get := func(stateKnown, receiptKnown string, opt bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", a.localOrigin+"/api/state?view=compact", nil)
		r.AddCookie(cookie)
		if opt {
			r.Header.Set(stateCheckHeader, "1")
		}
		if stateKnown != "" {
			r.Header.Set(stateKnownHeader, stateKnown)
		}
		if receiptKnown != "" {
			r.Header.Set(receiptKnownHeader, receiptKnown)
		}
		w := httptest.NewRecorder()
		a.handleLocal(w, r)
		return w
	}
	sumFile := sha256.Sum256([]byte("data"))
	offer, err := a.rx.CreateOffer("synthetic-peer", []transfer.File{{Path: "held.txt", Size: 4, SHA256: hex.EncodeToString(sumFile[:])}})
	if err != nil {
		t.Fatal(err)
	}
	initial := get("", "", true)
	if initial.Code != 200 || initial.Header().Get(receiptUnchangedHeader) != "" {
		t.Fatal("first response must be complete")
	}
	var before map[string]json.RawMessage
	if err := json.Unmarshal(initial.Body.Bytes(), &before); err != nil {
		t.Fatal(err)
	}
	tuple, err := json.Marshal([]json.RawMessage{before["offers"], before["transfers"], before["history"]})
	if err != nil {
		t.Fatal(err)
	}
	rtag := initial.Header().Get(receiptTagHeader)
	if rtag != exactStateTag(tuple) {
		t.Fatal("receipt digest not exact tuple")
	}
	// Contact metadata can change while receipts stay identical. Partial
	// response must carry current metadata, never a stale cache.
	a.mu.Lock()
	a.disk.Settings.DeviceName = "Fresh metadata"
	a.mu.Unlock()
	partial := get(initial.Header().Get(stateTagHeader), rtag, true)
	if partial.Code != 200 || partial.Header().Get(receiptUnchangedHeader) != "1" || partial.Header().Get(receiptTagHeader) != rtag || !bytes.Contains(partial.Body.Bytes(), []byte("Fresh metadata")) {
		t.Fatal("expected fresh partial", partial.Code, partial.Header())
	}
	var after map[string]json.RawMessage
	if err := json.Unmarshal(partial.Body.Bytes(), &after); err != nil {
		t.Fatal(err)
	}
	for _, k := range compactReceiptKeys {
		if _, ok := after[k]; ok {
			t.Fatal("partial contained receipt array", k)
		}
		after[k] = before[k]
	}
	reconstructed, err := json.Marshal(after)
	if err != nil {
		t.Fatal(err)
	}
	reconstructed = append(reconstructed, '\n')
	if exactStateTag(reconstructed) != partial.Header().Get(stateTagHeader) {
		t.Fatal("reconstructed full tag mismatch")
	}
	full := get("", "", true)
	if !bytes.Equal(reconstructed, full.Body.Bytes()) {
		t.Fatal("reconstructed snapshot differs")
	}
	for _, bad := range []string{"*", strings.ToUpper(rtag), rtag + "," + rtag, strings.Repeat("0", 64)} {
		w := get("", bad, true)
		if w.Code != 200 || w.Header().Get(receiptUnchangedHeader) != "" || !bytes.Equal(w.Body.Bytes(), full.Body.Bytes()) {
			t.Fatal("malformed receipt validator suppressed body", bad, w.Code)
		}
	}
	duplicate := httptest.NewRequest("GET", a.localOrigin+"/api/state?view=compact", nil)
	duplicate.AddCookie(cookie)
	duplicate.Header.Set(stateCheckHeader, "1")
	duplicate.Header.Add(receiptKnownHeader, rtag)
	duplicate.Header.Add(receiptKnownHeader, rtag)
	duplicateAnswer := httptest.NewRecorder()
	a.handleLocal(duplicateAnswer, duplicate)
	if duplicateAnswer.Code != 200 || duplicateAnswer.Header().Get(receiptUnchangedHeader) != "" || !bytes.Equal(duplicateAnswer.Body.Bytes(), full.Body.Bytes()) {
		t.Fatal("duplicate receipt validator suppressed body")
	}
	unauthorized := httptest.NewRequest("GET", a.localOrigin+"/api/state?view=compact", nil)
	unauthorized.Header.Set(stateCheckHeader, "1")
	unauthorized.Header.Set(receiptKnownHeader, rtag)
	denied := httptest.NewRecorder()
	a.handleLocal(denied, unauthorized)
	if denied.Code != 401 || denied.Header().Get(receiptTagHeader) != "" || denied.Header().Get(stateTagHeader) != "" {
		t.Fatal("conditional receipt validator bypassed local auth")
	}
	legacy := get("", rtag, false)
	if legacy.Code != 200 || legacy.Header().Get(receiptTagHeader) != "" || legacy.Header().Get(receiptUnchangedHeader) != "" || !bytes.Equal(full.Body.Bytes(), legacy.Body.Bytes()) {
		t.Fatal("legacy conditional leak")
	}
	// Consent state is part of the receipt tuple. No old tag suppresses
	// a real rejection, new receipt, progress or change in flags.
	if err := a.rx.Reject(offer.ID); err != nil {
		t.Fatal(err)
	}
	changed := get(full.Header().Get(stateTagHeader), rtag, true)
	if changed.Code != 200 || changed.Header().Get(receiptUnchangedHeader) != "" || changed.Header().Get(receiptTagHeader) == rtag || !bytes.Contains(changed.Body.Bytes(), []byte("rejected")) {
		t.Fatal("changed receipt was omitted", changed.Code, changed.Header())
	}
}
