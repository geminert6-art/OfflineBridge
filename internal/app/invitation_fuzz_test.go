package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"offlinebridge/internal/identity"
	"strings"
	"testing"
)

func FuzzInvitationStrictSchema(f *testing.F) {
	for _, value := range []string{
		`{"version":1,"device":{"id":"id","name":"Lab"},"address":"127.0.0.1:1234","token":"test","expiresAt":"2026-01-01T00:00:00Z"}`,
		`{"version":1,"Version":1}`, `{"device":{"id":"a","ID":"b"}}`, `null`, `{}`, `{"device":null}`, `"{}"`, `{}{}`, `{"version":1,"DEVICE":{}}`,
	} {
		f.Add([]byte(value))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		if len(raw) > 16<<10 {
			return
		}
		inv, e := decodeInvitationStrict(raw)
		if e != nil {
			return
		}
		canonical, err := json.Marshal(inv)
		if err != nil {
			t.Fatal(err)
		}
		round, e := decodeInvitationStrict(canonical)
		if e != nil || round != inv {
			t.Fatal("canonical round trip")
		}
		var fields map[string]json.RawMessage
		if e := json.Unmarshal(canonical, &fields); e != nil || len(fields) != 5 {
			t.Fatal("invalid canonical fields")
		}
		alias := bytes.Replace(canonical, []byte(`"version"`), []byte(`"Version"`), 1)
		if _, e := decodeInvitationStrict(alias); e == nil {
			t.Fatal("case alias accepted")
		}
		tail := append(append([]byte(nil), canonical...), []byte(" {}")...)
		if _, e := decodeInvitationStrict(tail); e == nil {
			t.Fatal("trailing JSON accepted")
		}
	})
}

func TestLocalSecurityInvitationStringCannotSubstituteReviewedFingerprint(t *testing.T) {
	a := startTestApp(t, "Sender", "", "")
	b := startTestApp(t, "Receiver", "", "")
	ra, rb := browser(t, a), browser(t, b)
	var response struct {
		Invitation identity.Invitation `json:"invitation"`
	}
	ra.action(map[string]any{"action": "createInvite"}, &response)
	raw, _ := json.Marshal(response.Invitation)
	var inspected struct {
		Invitation identity.Invitation `json:"invitation"`
	}
	rb.action(map[string]any{"action": "inspectInvitation", "invitation": string(raw)}, &inspected)
	if inspected.Invitation != response.Invitation {
		t.Fatal("review differs from canonical invitation")
	}
	b.mu.Lock()
	n := len(b.pairing)
	b.mu.Unlock()
	if n != 0 {
		t.Fatal("inspection dispatched")
	}
	bad := strings.Replace(string(raw), `"id":`, `"ID":`, 1)
	if _, e := decodeInvitationStrict(json.RawMessage(mustJSONStringForFixture(bad))); e == nil {
		t.Fatal("ambiguous casing accepted")
	}
	// Exact duplicate and trailing values are rejected even inside raw text.
	for _, text := range []string{bad, strings.Replace(string(raw), `"id":`, `"id":"other","id":`, 1), string(raw) + " {}"} {
		d, _ := json.Marshal(map[string]any{"action": "pair", "invitation": text})
		req, _ := http.NewRequest("POST", b.localOrigin+"/api/action", bytes.NewReader(d))
		req.Header.Set("Origin", b.localOrigin)
		req.Header.Set("Content-Type", "application/json")
		res, e := rb.client.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		res.Body.Close()
		if res.StatusCode != 400 {
			t.Fatalf("malformed invitation returned %d", res.StatusCode)
		}
	}
	b.mu.Lock()
	n = len(b.pairing)
	b.mu.Unlock()
	if n != 0 {
		t.Fatal("invalid review changed pairing state")
	}
}

func mustJSONStringForFixture(text string) []byte { b, _ := json.Marshal(text); return b }
