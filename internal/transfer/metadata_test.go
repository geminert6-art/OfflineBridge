package transfer

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// 512 ordinary, unique names at the exact existing 256 KiB aggregate
// manifest-text boundary. Ampersands stress JSON's default HTML escaping:
// every path is 448 bytes; each digest adds 64.
func saturatedManifest() []File {
	prefix := strings.Repeat("&", 220) + "/" + strings.Repeat("b", 220) + "/"
	out := make([]File, MaxFiles)
	f := mkfile("placeholder", nil)
	for i := range out {
		f.Path = prefix + fmt.Sprintf("%06d", i)
		out[i] = f
	}
	return out
}
func TestMetadataBudgetCompactsLargeHistoryAndPreservesPinnedReceipt(t *testing.T) {
	r := newRig(t)
	payload := []byte("verified review")
	f := mkfile("notes.txt", payload)
	pin, err := r.m.CreatePinnedOffer(alice, []File{f})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.dst, f.Path), []byte("old user copy"), 0600); err != nil {
		t.Fatal(err)
	}
	r.approve(pin)
	r.write(pin, f, 0, payload)
	r.finish(pin, f)
	files := saturatedManifest()
	var first, last Offer
	for i := 0; i < MaxHistory/4; i++ {
		o, e := r.m.CreateOffer(alice, files)
		if e != nil {
			t.Fatal(e)
		}
		if i == 0 {
			first = o
		}
		last = o
		if e = r.m.Reject(o.ID); e != nil {
			t.Fatal(e)
		}
		u := r.m.MetadataUsage()
		if u.UnpinnedBytes > MaxUnpinnedMetadataBytes || u.TerminalUnpinnedBytes > MaxUnpinnedMetadataBytes || u.ReservedBytes > MaxTotalMetadataBytes || u.Records > MaxRecords {
			t.Fatalf("aggregate budget exceeded: %+v", u)
		}
	}
	if _, ok := r.m.Get(first.ID); ok {
		t.Fatal("old 512-file terminal receipt did not age by size")
	}
	if _, ok := r.m.Get(last.ID); !ok {
		t.Fatal("new terminal receipt missing")
	}
	u := r.m.MetadataUsage()
	if u.Records >= MaxHistory/4 || u.Records < 2 || u.Pinned != 1 {
		t.Fatalf("unexpected size retention: %+v", u)
	}
	r.reopen()
	if got := r.m.MetadataUsage(); got != u {
		t.Fatalf("restart changed reservation accounting: before %+v after %+v", u, got)
	}
	review, ok := r.m.Get(pin.ID)
	if !ok || !r.m.IsPinned(pin.ID) || review.Progress[f.Path].PublishedPath != "notes (2).txt" {
		t.Fatalf("pinned completed review was erased: %+v", review)
	}
	readEq(t, filepath.Join(r.dst, f.Path), []byte("old user copy"))
	readEq(t, filepath.Join(r.dst, "notes (2).txt"), payload)
	t.Logf("retained %d records after %d large terminal receipts, reserved=%d bytes, unpinned=%d", u.Records, MaxHistory/4, u.ReservedBytes, u.UnpinnedBytes)
}
func TestMetadataTotalBudgetProtectedFailureDoesNotPrune(t *testing.T) {
	r := newRig(t)
	files := saturatedManifest()
	pins := make([]string, 0, MaxPinnedReceipts)
	for i := 0; i < MaxPinnedReceipts; i++ {
		o, e := r.m.CreatePinnedOffer(alice, files)
		if e != nil {
			t.Fatal(e)
		}
		pins = append(pins, o.ID)
		if e = r.m.Reject(o.ID); e != nil {
			t.Fatal(e)
		}
	}
	ordinary := r.offer(mkfile("notes", nil))
	if e := r.m.Reject(ordinary.ID); e != nil {
		t.Fatal(e)
	}
	active, err := r.m.CreateOffer(bob, files)
	if err != nil {
		t.Fatal(err)
	}
	before := r.m.MetadataUsage()
	if _, e := r.m.CreateOffer(bob, files); !errors.Is(e, ErrCapacity) {
		t.Fatalf("protected hard cap did not reject offer: %v; usage %+v", e, before)
	}
	if after := r.m.MetadataUsage(); after != before {
		t.Fatalf("capacity failure partially compacted metadata: %+v -> %+v", before, after)
	}
	if _, ok := r.m.Get(ordinary.ID); !ok {
		t.Fatal("eligible history erased despite impossible admission")
	}
	if _, ok := r.m.Get(active.ID); !ok {
		t.Fatal("active offer erased")
	}
	for _, id := range pins {
		if !r.m.IsPinned(id) {
			t.Fatalf("pinned receipt %s erased", id)
		}
	}
	// Release a review explicitly. Subsequent admission may compact that
	// eligible metadata, but all remaining review pins survive.
	if err = r.m.UnpinReceipt(pins[0]); err != nil {
		t.Fatal(err)
	}
	next, err := r.m.CreateOffer(bob, files)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := r.m.Get(next.ID); !ok {
		t.Fatal("admission failed after explicit release")
	}
	for _, id := range pins[1:] {
		if !r.m.IsPinned(id) {
			t.Fatal("unrelated receipt evicted")
		}
	}
	if u := r.m.MetadataUsage(); u.ReservedBytes > MaxTotalMetadataBytes || u.UnpinnedBytes > MaxUnpinnedMetadataBytes {
		t.Fatal(u)
	}
}
func TestMetadataUnpinnedActiveReserveNeverEvictsActive(t *testing.T) {
	r := newRig(t)
	files := saturatedManifest()
	var active []Offer
	for i := 0; i < MaxActive; i++ {
		peer := alice
		if i >= MaxActivePerPeer {
			peer = bob
		}
		o, e := r.m.CreateOffer(peer, files)
		if errors.Is(e, ErrCapacity) {
			if len(active) < 2 || len(active) >= MaxActive {
				t.Fatalf("unexpected reserved capacity %d", len(active))
			}
			break
		}
		if e != nil {
			t.Fatal(e)
		}
		active = append(active, o)
	}
	u := r.m.MetadataUsage()
	if u.ReservedBytes > MaxUnpinnedMetadataBytes || u.Records != len(active) {
		t.Fatal(u)
	}
	for _, o := range active {
		if s, ok := r.m.Status(o.ID); !ok || s != StatusPending {
			t.Fatal("active reservation missing")
		}
	}
	r.reopen()
	for _, o := range active {
		if s, ok := r.m.Status(o.ID); !ok || s != StatusPending {
			t.Fatal("active reservation missing after restart")
		}
	}
	if err := r.m.Reject(active[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.m.CreateOffer(alice, files); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.m.Get(active[0].ID); ok {
		t.Fatal("eligible old receipt not compacted")
	}
}

// Forge previous-version journals only in a dedicated test state directory.
// Loading a reservation-corrupt or oversized aggregate fails before touching
// user data or deleting a journal. App can recover explicitly outside engine.
func writeLegacyReceipt(t *testing.T, r *rig, id string, files []File, rawTarget int) {
	t.Helper()
	now := time.Unix(1, 0).UTC()
	o := Offer{ID: id, PeerID: alice, Status: StatusRejected, Files: files, Progress: make(map[string]Progress, len(files)), CreatedAt: now, UpdatedAt: now}
	for _, f := range files {
		o.Progress[f.Path] = Progress{}
	}
	rec := record{Version: 1, Offer: o}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(rec); err != nil {
		t.Fatal(err)
	}
	content := bytes.TrimSpace(out.Bytes())
	if rawTarget > len(content) {
		// Unknown harmless padding models old/corrupt oversized metadata.
		// JSON still parses; file-level and aggregate budgets must act first.
		tail := []byte(",\"unused\":\"")
		n := rawTarget - (len(content) - 1 + len(tail) + 2)
		if n < 0 {
			t.Fatal("invalid padded record target")
		}
		buf := make([]byte, 0, rawTarget)
		buf = append(buf, content[:len(content)-1]...)
		buf = append(buf, tail...)
		buf = append(buf, bytes.Repeat([]byte{'p'}, n)...)
		buf = append(buf, '"', '}')
		content = buf
	}
	if err := os.WriteFile(filepath.Join(r.state, recordName(id)), content, 0600); err != nil {
		t.Fatal(err)
	}
}
func TestMetadataRestartRejectsLegacyOversizedReservations(t *testing.T) {
	r := newRig(t)
	files := saturatedManifest()
	weight := metadataWeight(files)
	if err := r.m.Close(); err != nil {
		t.Fatal(err)
	}
	n := int(MaxTotalMetadataBytes/weight) + 1
	for i := 0; i < n; i++ {
		writeLegacyReceipt(t, r, fmt.Sprintf("%032x", i+1), files, 0)
	}
	if err := os.WriteFile(filepath.Join(r.dst, "user"), []byte("untouched"), 0600); err != nil {
		t.Fatal(err)
	}
	alt, e := Open(r.state)
	if e == nil {
		alt.Close()
		t.Fatal("oversized legacy reservations loaded")
	}
	if !errors.Is(e, ErrCapacity) {
		t.Fatal(e)
	}
	readEq(t, filepath.Join(r.dst, "user"), []byte("untouched"))
	for i := 0; i < n; i++ {
		if _, e := os.Stat(filepath.Join(r.state, recordName(fmt.Sprintf("%032x", i+1)))); e != nil {
			t.Fatal("journal removed on failed load", e)
		}
	}
}
func TestMetadataRestartRejectsAggregateRawPadding(t *testing.T) {
	r := newRig(t)
	if err := r.m.Close(); err != nil {
		t.Fatal(err)
	}
	n := int(MaxTotalMetadataBytes/maxMetadataBytes) + 1
	for i := 0; i < n; i++ {
		writeLegacyReceipt(t, r, fmt.Sprintf("%032x", i+1), []File{mkfile("doc", nil)}, maxMetadataBytes)
	}
	alt, e := Open(r.state)
	if e == nil {
		alt.Close()
		t.Fatal("oversized raw journal aggregate loaded")
	}
	if !errors.Is(e, ErrCapacity) {
		t.Fatal(e)
	}
	if _, e = os.Stat(filepath.Join(r.state, recordName(fmt.Sprintf("%032x", n)))); e != nil {
		t.Fatal("journal removed on failed load", e)
	}
}
func TestOfferSummariesRepresentFullTotalsAndCopyOnlyLimit(t *testing.T) {
	r := newRig(t)
	one, two, three := mkfile("one", []byte("abc")), mkfile("two", []byte("de")), mkfile("three", []byte("fghi"))
	o := r.offer(one, two, three)
	r.approve(o)
	r.write(o, one, 0, []byte("abc"))
	r.finish(o, one)
	r.write(o, three, 0, []byte("fg"))
	s := r.m.ListSummaries(2)
	if len(s) != 1 {
		t.Fatal(s)
	}
	q := s[0]
	if q.ID != o.ID || q.FileCount != 3 || q.DoneBytes != 5 || q.TotalBytes != 9 || !q.ManifestTruncated || len(q.Files) != 2 || len(q.Progress) != 2 || q.Progress["one"].PublishedPath != "one" {
		t.Fatalf("bad summary %+v", q)
	}
	q.Files[0].Path = "mutated"
	q.Progress["one"] = Progress{}
	original, _ := r.m.Get(o.ID)
	if original.Files[0].Path != "one" || !original.Progress["one"].Done {
		t.Fatal("summary aliases journal")
	}
	if v := r.m.ListSummaries(999)[0]; v.ManifestTruncated || len(v.Files) != 3 {
		t.Fatal(v)
	}
	if v := r.m.ListSummaries(-1)[0]; !v.ManifestTruncated || len(v.Files) != 0 || v.DoneBytes != 5 {
		t.Fatal(v)
	}
	// JSON wire fields are explicit compact preview + complete aggregate stats.
	buf, e := json.Marshal(s)
	if e != nil {
		t.Fatal(e)
	}
	for _, key := range []string{`"fileCount":3`, `"totalBytes":9`, `"doneBytes":5`, `"manifestTruncated":true`} {
		if !bytes.Contains(buf, []byte(key)) {
			t.Fatal(string(buf))
		}
	}
}

func BenchmarkLargeReceiptStatusViews(b *testing.B) {
	state := filepath.Join(b.TempDir(), "state")
	m, e := Open(state)
	if e != nil {
		b.Fatal(e)
	}
	b.Cleanup(func() { _ = m.Close() })
	files := saturatedManifest()
	for i := 0; i < 24; i++ {
		o, e := m.CreateOffer(alice, files)
		if e != nil {
			b.Fatal(e)
		}
		if e = m.Reject(o.ID); e != nil {
			b.Fatal(e)
		}
	}
	b.Logf("usage=%+v", m.MetadataUsage())
	var stats runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&stats)
	b.Logf("heap_alloc_after_gc=%d (includes test process)", stats.HeapAlloc)
	b.Run("compact2", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_ = m.ListSummaries(2)
		}
	})
	b.Run("full", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_ = m.List()
		}
	})
}

// Explicit integration benchmark, not a synthetic metadata mutation: commit
// every member of a maximal 512-file ampersand-containing manifest, then
// reopen and verify every actual published empty file and receipt.
func BenchmarkCompleteSaturatedManifest(b *testing.B) {
	files := saturatedManifest()
	b.ReportAllocs()
	b.ResetTimer()
	for it := 0; it < b.N; it++ {
		root := b.TempDir()
		dst := filepath.Join(root, "inbox")
		if e := os.Mkdir(dst, 0700); e != nil {
			b.Fatal(e)
		}
		state := filepath.Join(root, "state")
		m, e := Open(state)
		if e != nil {
			b.Fatal(e)
		}
		o, e := m.CreatePinnedOffer(alice, files)
		if e != nil {
			b.Fatal(e)
		}
		if e = m.Approve(o.ID, dst); e != nil {
			b.Fatal(e)
		}
		for _, f := range files {
			if e = m.Finish(alice, o.ID, f.Path); e != nil {
				b.Fatal(f.Path, e)
			}
		}
		if e = m.Close(); e != nil {
			b.Fatal(e)
		}
		m, e = Open(state)
		if e != nil {
			b.Fatal(e)
		}
		q, ok := m.Get(o.ID)
		if !ok || q.Status != StatusCompleted || !m.IsPinned(o.ID) || len(q.Progress) != MaxFiles {
			b.Fatal("missing completed maximal receipt")
		}
		for _, f := range files {
			p := q.Progress[f.Path]
			if !p.Done || p.PublishedPath != f.Path {
				b.Fatal("receipt missing", p)
			}
			info, err := os.Stat(filepath.Join(dst, filepath.FromSlash(p.PublishedPath)))
			if err != nil || info.Size() != 0 {
				b.Fatal("published empty file missing", err)
			}
		}
		if e = m.Close(); e != nil {
			b.Fatal(e)
		}
	}
}
