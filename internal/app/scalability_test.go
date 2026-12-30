package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http/httptest"
	"offlinebridge/internal/transfer"
	"strings"
	"testing"
	"time"
)

func TestCompactStateAndHiddenManifestSearch(t *testing.T) {
	a := startTestApp(t, "Compact-fixture", "", "")
	data := []byte("four")
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])
	files := make([]transfer.File, 512)
	for i := range files {
		files[i] = transfer.File{Path: fmt.Sprintf("synthetic/%s-%03d.txt", strings.Repeat("longname", 12), i), Size: int64(len(data)), SHA256: digest}
	}
	for i := 0; i < 8; i++ {
		o, e := a.rx.CreateOffer("synthetic-peer", files)
		if e != nil {
			t.Fatal(e)
		}
		if i < 7 {
			if e = a.rx.Reject(o.ID); e != nil {
				t.Fatal(e)
			}
		}
	}
	wanted := files[len(files)-1].Path
	a.mu.Lock()
	job := diskJob{SendJob: SendJob{ID: "synthetic-job", PeerID: "synthetic-peer", Status: "paused", Direction: "outgoing", Files: files, Progress: map[string]transfer.Progress{files[0].Path: {Offset: 2}}, CreatedAt: time.Now(), UpdatedAt: time.Now()}}
	a.disk.Jobs[job.ID] = job
	a.mu.Unlock()
	full, e := json.Marshal(a.stateView(false))
	if e != nil {
		t.Fatal(e)
	}
	compact, e := json.Marshal(a.stateView(true))
	if e != nil {
		t.Fatal(e)
	}
	if len(compact)*10 >= len(full) {
		t.Fatalf("compact state ineffective: %d vs %d", len(compact), len(full))
	}
	var state struct {
		Offers    []localOffer `json:"offers"`
		Transfers []localJob   `json:"transfers"`
		History   []localJob   `json:"history"`
	}
	if e = json.Unmarshal(compact, &state); e != nil {
		t.Fatal(e)
	}
	if len(state.Offers) != 8 || len(state.Transfers) != 1 || len(state.History) != 0 {
		t.Fatal("compact state missing history IDs")
	}
	o := state.Offers[0]
	if o.FileCount != 512 || o.TotalBytes != 512*4 || len(o.Files) != 2 || !o.ManifestTruncated {
		t.Fatalf("offer stats incorrect: %+v", o.manifestStats)
	}
	j := state.Transfers[0]
	if j.FileCount != 512 || j.DoneBytes != 2 || len(j.Files) != 2 || !j.ManifestTruncated {
		t.Fatal("job stats incorrect")
	}
	result, e := a.activitySearch(wanted)
	if e != nil {
		t.Fatal(e)
	}
	matches := result["matches"].([]string)
	if len(matches) != 9 {
		t.Fatalf("hidden manifest path search returned %d", len(matches))
	}
	detail, e := a.transferDetails(o.ID, "incoming")
	if e != nil {
		t.Fatal(e)
	}
	actual := detail.(localOffer)
	if actual.FileCount != 512 || len(actual.Files) != 512 || actual.ManifestTruncated || actual.Files[511].Path != wanted {
		t.Fatal("full approved-review manifest missing")
	}
	t.Logf("synthetic 9×512-file state: full=%d bytes compact=%d bytes (%.2f%%), complete detail/search", len(full), len(compact), 100*float64(len(compact))/float64(len(full)))
}
func TestScopedAutomaticCancellation(t *testing.T) {
	a := startTestApp(t, "Guard-fixture", "", "")
	r := httptest.NewRequest("POST", "https://127.0.0.1/x", nil)
	w := httptest.NewRecorder()
	manual, doneManual, ok := a.beginProfileRequest("grant", false, w, r)
	if !ok {
		t.Fatal("manual admission")
	}
	defer doneManual()
	auto, doneAuto, ok := a.beginProfileRequest("grant", true, w, r)
	if !ok {
		t.Fatal("auto admission")
	}
	defer doneAuto()
	release := a.beginProfileClose("grant", true)
	if auto.Err() == nil || manual.Err() != nil {
		t.Fatal("incorrect scoped cancellation")
	}
	if _, _, ok = a.beginProfileRequest("grant", true, w, r); ok {
		t.Fatal("new automatic work admitted during mode withdrawal")
	}
	release()
	releaseAll := a.beginProfileClose("grant", false)
	if manual.Err() == nil {
		t.Fatal("manual work not canceled on link removal")
	}
	if _, _, ok = a.beginProfileRequest("grant", false, w, r); ok {
		t.Fatal("manual work during grant removal")
	}
	releaseAll()
	if _, done, ok := a.beginProfileRequest("grant", false, w, r); !ok {
		t.Fatal("scope didn't reopen after completed change")
	} else {
		done()
	}
}
func TestLimitedListenerCloseUnblocks(t *testing.T) {
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	capped := limitListener(l, 1)
	defer capped.Close()
	client, e := net.Dial("tcp", capped.Addr().String())
	if e != nil {
		t.Fatal(e)
	}
	defer client.Close()
	accepted, e := capped.Accept()
	if e != nil {
		t.Fatal(e)
	}
	defer accepted.Close()
	done := make(chan error, 1)
	go func() { _, e := capped.Accept(); done <- e }()
	time.Sleep(20 * time.Millisecond)
	capped.Close()
	select {
	case e := <-done:
		if e == nil {
			t.Fatal("extra connection admitted")
		}
	case <-time.After(time.Second):
		t.Fatal("listener close deadlocked")
	}
}
