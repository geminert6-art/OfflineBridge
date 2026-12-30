package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"
)

// An explicitly discarded staged draft can coexist with other still-valid
// selections in an open browser. Fail BEFORE admitting any job and return
// only missing handles, so the browser can retry after explicit user action.
func TestSendMissingPreparedCopyFailsBeforeAdmission(t *testing.T) {
	a := startTestApp(t, "Desk", "", "")
	b := startTestApp(t, "Portable", "", "")
	left, right := browser(t, a), browser(t, b)
	pairApps(t, a, b, left, right)
	missing := left.stage("first.txt", []byte("first"))
	keep := left.stage("second.txt", []byte("second"))
	left.action(map[string]any{"action": "discardStage", "id": missing.ID}, nil)
	payload, _ := json.Marshal(map[string]any{
		"action": "send",
		"peerId": b.id.Local().ID,
		"files":  []string{missing.ID, keep.ID},
	})
	// A local browser without the session credential must not receive the
	// private draft receipt; an authenticated session still needs a paired
	// target before a missing-stage response can be produced.
	unauthed, e := http.NewRequest("POST", a.localOrigin+"/api/action", bytes.NewReader(payload))
	if e != nil {
		t.Fatal(e)
	}
	unauthed.Header.Set("Origin", a.localOrigin)
	unauthed.Header.Set("Content-Type", "application/json")
	noSession := &http.Client{Transport: left.client.Transport}
	blocked, e := noSession.Do(unauthed)
	if e != nil {
		t.Fatal(e)
	}
	var blockedBody map[string]any
	_ = json.NewDecoder(blocked.Body).Decode(&blockedBody)
	blocked.Body.Close()
	if blocked.StatusCode != 401 && blocked.StatusCode != 403 || blockedBody["missingStageIds"] != nil {
		t.Fatal("unauthenticated session received staged-copy information")
	}
	wrong, _ := json.Marshal(map[string]any{
		"action": "send", "peerId": "not-a-paired-device", "files": []string{missing.ID},
	})
	wrongPeer, e := http.NewRequest("POST", a.localOrigin+"/api/action", bytes.NewReader(wrong))
	if e != nil {
		t.Fatal(e)
	}
	wrongPeer.Header.Set("Origin", a.localOrigin)
	wrongPeer.Header.Set("Content-Type", "application/json")
	blocked, e = left.client.Do(wrongPeer)
	if e != nil {
		t.Fatal(e)
	}
	blockedBody = nil
	_ = json.NewDecoder(blocked.Body).Decode(&blockedBody)
	blocked.Body.Close()
	if blocked.StatusCode != 400 || blockedBody["missingStageIds"] != nil {
		t.Fatal("unpaired target received missing-stage receipt")
	}
	req, e := http.NewRequest("POST", a.localOrigin+"/api/action", bytes.NewReader(payload))
	if e != nil {
		t.Fatal(e)
	}
	req.Header.Set("Origin", a.localOrigin)
	req.Header.Set("Content-Type", "application/json")
	resp, e := left.client.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	var denied struct {
		Error           string   `json:"error"`
		MissingStageIDs []string `json:"missingStageIds"`
	}
	e = json.NewDecoder(resp.Body).Decode(&denied)
	resp.Body.Close()
	if e != nil || resp.StatusCode != http.StatusGone || denied.Error == "" ||
		len(denied.MissingStageIDs) != 1 || denied.MissingStageIDs[0] != missing.ID {
		t.Fatalf("expected precise pre-admission 410, got status %d, result %+v, error %v", resp.StatusCode, denied, e)
	}
	a.mu.Lock()
	_, stillPresent := a.disk.Stages[keep.ID]
	jobs := len(a.disk.Jobs)
	a.mu.Unlock()
	if !stillPresent || jobs != 0 {
		t.Fatal("refused request modified other prepared snapshot or admitted a job")
	}
	restaged := left.stage("first.txt", []byte("first"))
	var accepted SendJob
	left.action(map[string]any{
		"action": "send",
		"peerId": b.id.Local().ID,
		"files":  []string{restaged.ID, keep.ID},
	}, &accepted)
	a.mu.Lock()
	job := a.disk.Jobs[accepted.ID]
	count := len(a.disk.Jobs)
	a.mu.Unlock()
	if count != 1 || len(job.StageIDs) != 2 || job.StageIDs[0] != restaged.ID || job.StageIDs[1] != keep.ID {
		t.Fatal("explicit retry did not retain valid snapshot / admit exactly one job")
	}
}
