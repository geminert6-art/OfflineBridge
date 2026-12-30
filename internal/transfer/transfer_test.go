package transfer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

const alice = "62bc37670d6044e4929e3802049878d5c597e81bd9e4e5ff7017c61564a18fd5"
const bob = "3bc2fd252e984a5495fd1e8a6bede153cd226ceb14ce4ecea5fc6b58710c265e"

func mkfile(name string, b []byte) File {
	h := sha256.Sum256(b)
	return File{Path: name, Size: int64(len(b)), SHA256: hex.EncodeToString(h[:])}
}

type rig struct {
	t          *testing.T
	state, dst string
	m          *Manager
}

func newRig(t *testing.T) *rig {
	t.Helper()
	base := t.TempDir()
	r := &rig{t: t, state: filepath.Join(base, "state"), dst: filepath.Join(base, "inbox")}
	if err := os.Mkdir(r.dst, 0700); err != nil {
		t.Fatal(err)
	}
	var err error
	r.m, err = Open(r.state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if r.m != nil {
			_ = r.m.Close()
		}
	})
	return r
}
func (r *rig) reopen() {
	r.t.Helper()
	if e := r.m.Close(); e != nil {
		r.t.Fatal(e)
	}
	var e error
	r.m, e = Open(r.state)
	if e != nil {
		r.t.Fatal(e)
	}
}
func (r *rig) offer(files ...File) Offer {
	r.t.Helper()
	o, e := r.m.CreateOffer(alice, files)
	if e != nil {
		r.t.Fatal(e)
	}
	return o
}
func (r *rig) approve(o Offer) {
	r.t.Helper()
	if e := r.m.Approve(o.ID, r.dst); e != nil {
		r.t.Fatal(e)
	}
}
func (r *rig) write(o Offer, f File, offset int64, b []byte) int64 {
	r.t.Helper()
	n, e := r.m.WriteChunk(alice, o.ID, f.Path, offset, bytes.NewReader(b), int64(len(b)))
	if e != nil {
		r.t.Fatal(e)
	}
	return n
}
func (r *rig) finish(o Offer, f File) {
	r.t.Helper()
	if e := r.m.Finish(alice, o.ID, f.Path); e != nil {
		r.t.Fatal(e)
	}
}
func readEq(t *testing.T, p string, want []byte) {
	t.Helper()
	got, e := os.ReadFile(p)
	if e != nil || !bytes.Equal(got, want) {
		t.Fatalf("content %q mismatch: %d bytes %v", p, len(got), e)
	}
}

func TestRoundTripTwoFilesAndEmpty(t *testing.T) {
	r := newRig(t)
	a := []byte("from a phone\n")
	b := bytes.Repeat([]byte{0, 5, 255, 62, 99}, 30000)
	f1, f2, f3 := mkfile("school/notes.txt", a), mkfile("images/海.png", b), mkfile("empty.bin", nil)
	o := r.offer(f1, f2, f3)
	if o.Status != StatusPending || o.ID == alice || len(o.ID) != 32 {
		t.Fatal(o)
	}
	r.approve(o)
	r.write(o, f1, 0, a)
	r.finish(o, f1)
	r.write(o, f2, 0, b[:60000])
	r.write(o, f2, 60000, b[60000:])
	r.finish(o, f2)
	r.finish(o, f3)
	got, _ := r.m.Get(o.ID)
	if got.Status != StatusCompleted || !got.Progress[f2.Path].Done {
		t.Fatalf("bad receipts: %+v", got)
	}
	for _, want := range []struct {
		f File
		b []byte
	}{{f1, a}, {f2, b}, {f3, nil}} {
		readEq(t, filepath.Join(r.dst, filepath.FromSlash(want.f.Path)), want.b)
	}
	if _, err := os.Stat(filepath.Join(r.dst, stageName(o.ID))); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("staging not cleaned: %v", err)
	}
	if err := r.m.Finish(alice, o.ID, f1.Path); err != nil {
		t.Fatalf("duplicate finish: %v", err)
	}
	r.reopen()
	after, _ := r.m.Get(o.ID)
	if after.Status != StatusCompleted || after.Progress[f1.Path].PublishedPath != f1.Path {
		t.Fatal(after)
	}
}

func TestPermissionBoundaryAndOfferOwnership(t *testing.T) {
	r := newRig(t)
	b := []byte("consent")
	f := mkfile("example.txt", b)
	o := r.offer(f)
	if _, e := r.m.WriteChunk(alice, o.ID, f.Path, 0, bytes.NewReader(b), int64(len(b))); !errors.Is(e, ErrState) {
		t.Fatal(e)
	}
	if e := r.m.Finish(alice, o.ID, f.Path); !errors.Is(e, ErrState) {
		t.Fatal(e)
	}
	if _, ok := r.m.GetForPeer(bob, o.ID); ok {
		t.Fatal("wrong peer can inspect")
	}
	items, _ := os.ReadDir(r.dst)
	if len(items) != 0 {
		t.Fatal("pre-approval created destination bytes")
	}
	r.approve(o)
	if _, e := r.m.WriteChunk(bob, o.ID, f.Path, 0, bytes.NewReader(b), int64(len(b))); !errors.Is(e, ErrUnauthorized) {
		t.Fatal(e)
	}
	if e := r.m.Finish(bob, o.ID, f.Path); !errors.Is(e, ErrUnauthorized) {
		t.Fatal(e)
	}
	if _, e := r.m.WriteChunk(alice, o.ID, "other.txt", 0, bytes.NewReader(b), 1); !errors.Is(e, ErrInvalid) {
		t.Fatal(e)
	}
	if _, ok := r.m.GetForPeer(alice, "not-an-id"); ok {
		t.Fatal("malformed id matched")
	}
	if e := r.m.CancelPeer(alice); e != nil {
		t.Fatal(e)
	}
	if _, e := r.m.WriteChunk(alice, o.ID, f.Path, 0, bytes.NewReader(b), int64(len(b))); !errors.Is(e, ErrState) {
		t.Fatal(e)
	}
}

func TestDurableRestartAndByteIdenticalRetries(t *testing.T) {
	r := newRig(t)
	payload := []byte("abcdefgh1234567890")
	f := mkfile("resume.bin", payload)
	o := r.offer(f)
	r.approve(o)
	if n := r.write(o, f, 0, payload[:8]); n != 8 {
		t.Fatal(n)
	}
	r.reopen()
	got, _ := r.m.Get(o.ID)
	if got.Progress[f.Path].Offset != 8 {
		t.Fatal(got)
	}
	if n := r.write(o, f, 0, payload[:8]); n != 8 {
		t.Fatal(n)
	}
	if n, e := r.m.WriteChunk(alice, o.ID, f.Path, 0, strings.NewReader("changed!"), 8); !errors.Is(e, ErrOffset) || n != 8 {
		t.Fatal(n, e)
	}
	if _, e := r.m.WriteChunk(alice, o.ID, f.Path, 10, bytes.NewReader(payload[10:]), int64(len(payload)-10)); !errors.Is(e, ErrOffset) {
		t.Fatal(e)
	}
	if _, e := r.m.WriteChunk(alice, o.ID, f.Path, 6, bytes.NewReader(payload[6:10]), 4); !errors.Is(e, ErrOffset) {
		t.Fatal(e)
	}
	if e := r.m.Finish(alice, o.ID, f.Path); !errors.Is(e, ErrOffset) {
		t.Fatal(e)
	}
	r.write(o, f, 8, payload[8:])
	r.finish(o, f)
	readEq(t, filepath.Join(r.dst, f.Path), payload)
}

func TestUnjournaledSuffixAndIntegrityRecovery(t *testing.T) {
	r := newRig(t)
	payload := []byte("correct bytes")
	f := mkfile("resume.bin", payload)
	o := r.offer(f)
	r.approve(o)
	r.write(o, f, 0, payload[:3])
	r.m.Close()
	part := filepath.Join(r.dst, stageName(o.ID), partName(0))
	fp, e := os.OpenFile(part, os.O_WRONLY|os.O_APPEND, 0)
	if e != nil {
		t.Fatal(e)
	}
	_, _ = fp.WriteString("UNCOMMITTED")
	fp.Close()
	r.reopen()
	wrong := bytes.Repeat([]byte{'x'}, len(payload)-3)
	r.write(o, f, 3, wrong)
	if e := r.m.Finish(alice, o.ID, f.Path); !errors.Is(e, ErrIntegrity) {
		t.Fatal(e)
	}
	if _, e := os.Stat(filepath.Join(r.dst, f.Path)); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("bad content published", e)
	}
	got, _ := r.m.Get(o.ID)
	if got.Progress[f.Path].Offset != 0 {
		t.Fatal(got)
	}
	r.write(o, f, 0, payload)
	r.finish(o, f)
	readEq(t, filepath.Join(r.dst, f.Path), payload)
}

func TestNoClobberKeepsBothAndRecordsName(t *testing.T) {
	r := newRig(t)
	prior := []byte("existing user file")
	payload := []byte("new send")
	for _, n := range []string{"notes.txt", "notes (2).txt"} {
		if e := os.WriteFile(filepath.Join(r.dst, n), prior, 0600); e != nil {
			t.Fatal(e)
		}
	}
	f := mkfile("notes.txt", payload)
	o := r.offer(f)
	r.approve(o)
	r.write(o, f, 0, payload)
	r.finish(o, f)
	got, _ := r.m.Get(o.ID)
	if name := got.Progress[f.Path].PublishedPath; name != "notes (3).txt" {
		t.Fatal(name)
	}
	readEq(t, filepath.Join(r.dst, "notes.txt"), prior)
	readEq(t, filepath.Join(r.dst, "notes (2).txt"), prior)
	readEq(t, filepath.Join(r.dst, "notes (3).txt"), payload)
}

func TestManifestAndPathPolicies(t *testing.T) {
	base := mkfile("valid", nil)
	bad := []string{"", "/abs", "//host/share", "a/../b", "../escape", "a/./b", "a//b", "a/", "C:/x", "c:x", "bad\\path", "a:name", "CON", "NUL.txt", "PRN.png", "COM¹.bin", "lpt3", "aux .thing", "name.", "dir/withspace ", "a?b", "a*b", "a\x00b", "a\n.txt", "normal\u202Ecod.exe", ".offlinebridge-data/x", "docs/.OfflineBridge.cache", "x/" + strings.Repeat("z", 241), strings.Repeat("a/", 33) + "a", string([]byte{0xff})}
	for _, s := range bad {
		t.Run(fmt.Sprintf("%q", s), func(t *testing.T) {
			f := base
			f.Path = s
			if _, e := ValidateManifest([]File{f}); e == nil {
				t.Fatalf("accepted %q", s)
			}
		})
	}
	for _, good := range []string{"notes.txt", "my files/hello-world (1).txt", "தமிழ்/வணக்கம்.txt", "照片/海.png", ".gitignore", "side ~ patch.md"} {
		t.Run(good, func(t *testing.T) {
			if e := ValidatePath(good); e != nil {
				t.Fatal(e)
			}
		})
	}
	for _, names := range [][]string{{"a", "a"}, {"a", "A"}, {"a", "a/b"}, {"folder/x", "folder"}, {"F/x", "f/y"}, {"ſ", "s"}} {
		var fs []File
		for _, n := range names {
			fs = append(fs, mkfile(n, nil))
		}
		if _, e := ValidateManifest(fs); e == nil {
			t.Fatalf("accepted colliding %v", names)
		}
	}
	f := base
	f.Size = -1
	if _, e := ValidateManifest([]File{f}); e == nil {
		t.Fatal("negative size")
	}
	f = base
	f.SHA256 = "x"
	if _, e := ValidateManifest([]File{f}); e == nil {
		t.Fatal("bad hash")
	}
	f = base
	f.Size = MaxFileSize + 1
	if _, e := ValidateManifest([]File{f}); e == nil {
		t.Fatal("large file")
	}
	fs := make([]File, MaxFiles+1)
	if _, e := ValidateManifest(fs); e == nil {
		t.Fatal("too many")
	}
}

func TestChunkLimitsAndSnapshotIsolation(t *testing.T) {
	r := newRig(t)
	b := []byte("12345")
	f := mkfile("f", b)
	o := r.offer(f)
	o.Files[0].Path = "hijacked"
	o.Progress[f.Path] = Progress{Done: true}
	r.approve(o)
	for _, tc := range []struct {
		off, decl int64
		b         string
	}{{0, 3, "12"}, {0, 2, "123"}, {0, 0, ""}, {0, MaxChunkSize + 1, ""}, {-1, 1, "1"}, {0, 6, "123456"}} {
		if _, e := r.m.WriteChunk(alice, o.ID, f.Path, tc.off, strings.NewReader(tc.b), tc.decl); e == nil {
			t.Fatal(tc)
		}
	}
	got, _ := r.m.Get(o.ID)
	if got.Progress[f.Path].Offset != 0 || got.Progress[f.Path].Done || got.Files[0].Path != f.Path {
		t.Fatal(got)
	}
	r.write(o, f, 0, b)
	r.finish(o, f)
}

func TestCancelLeavesCompletedFilesAndDiscardsOnlyPartials(t *testing.T) {
	r := newRig(t)
	f, g := mkfile("done", []byte("A")), mkfile("partial", []byte("12345"))
	o := r.offer(f, g)
	r.approve(o)
	r.write(o, f, 0, []byte("A"))
	r.finish(o, f)
	r.write(o, g, 0, []byte("12"))
	if e := r.m.Cancel(o.ID); e != nil {
		t.Fatal(e)
	}
	if e := r.m.Cancel(o.ID); e != nil {
		t.Fatal(e)
	}
	readEq(t, filepath.Join(r.dst, f.Path), []byte("A"))
	if _, e := os.Stat(filepath.Join(r.dst, g.Path)); !errors.Is(e, os.ErrNotExist) {
		t.Fatal(e)
	}
	if _, e := os.Stat(filepath.Join(r.dst, stageName(o.ID))); !errors.Is(e, os.ErrNotExist) {
		t.Fatal(e)
	}
	got, _ := r.m.Get(o.ID)
	if got.Status != StatusCancelled || !got.Progress[f.Path].Done {
		t.Fatal(got)
	}
	o2 := r.offer(f)
	if e := r.m.Reject(o2.ID); e != nil {
		t.Fatal(e)
	}
	if e := r.m.Approve(o2.ID, r.dst); !errors.Is(e, ErrState) {
		t.Fatal(e)
	}
}

func TestSymlinkAndHardlinkSafety(t *testing.T) {
	r := newRig(t)
	outside := t.TempDir()
	orig := []byte("must remain untouched")
	if err := os.WriteFile(filepath.Join(outside, "sentinel"), orig, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(r.dst, "nested")); err != nil {
		t.Skipf("local symlink unavailable: %v", err)
	}
	f := mkfile("nested/sentinel", []byte("replacement"))
	o := r.offer(f)
	r.approve(o)
	r.write(o, f, 0, []byte("replacement"))
	if e := r.m.Finish(alice, o.ID, f.Path); !errors.Is(e, ErrUnsafe) {
		t.Fatalf("linked directory: %v", e)
	}
	readEq(t, filepath.Join(outside, "sentinel"), orig)
	f2 := mkfile("leaf", []byte("other"))
	o2 := r.offer(f2)
	r.approve(o2)
	if e := os.Symlink(filepath.Join(outside, "sentinel"), filepath.Join(r.dst, "leaf")); e != nil {
		t.Fatal(e)
	}
	r.write(o2, f2, 0, []byte("other"))
	if e := r.m.Finish(alice, o2.ID, f2.Path); !errors.Is(e, ErrUnsafe) {
		t.Fatal(e)
	}
	readEq(t, filepath.Join(outside, "sentinel"), orig)
	f3 := mkfile("file", []byte("h"))
	o3 := r.offer(f3)
	r.approve(o3)
	if e := os.Link(filepath.Join(outside, "sentinel"), filepath.Join(r.dst, stageName(o3.ID), partName(0))); e != nil {
		t.Skipf("hardlinks unavailable %v", e)
	}
	if _, e := r.m.WriteChunk(alice, o3.ID, f3.Path, 0, strings.NewReader("h"), 1); !errors.Is(e, ErrUnsafe) {
		t.Fatal(e)
	}
	readEq(t, filepath.Join(outside, "sentinel"), orig)
}

func TestInterruptedPublicationReceiptRecovery(t *testing.T) {
	r := newRig(t)
	b := []byte("same verified file")
	f := mkfile("folder/name.bin", b)
	o := r.offer(f)
	r.approve(o)
	r.write(o, f, 0, b)
	// Reconstruct the state of a legitimate process interruption immediately
	// after the no-replace publication but before the durable receipt.
	e, _ := r.m.lookup(o.ID)
	e.mu.Lock()
	rec := copyRecord(e.r)
	rec.Intents[f.Path] = f.Path
	if err := r.m.commit(e, rec); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(r.dst, "folder"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := e.root.Link(stageName(o.ID)+"/"+partName(0), f.Path); err != nil {
		t.Fatal(err)
	}
	e.mu.Unlock()
	r.reopen()
	r.finish(o, f)
	d, e2 := os.ReadDir(filepath.Join(r.dst, "folder"))
	if e2 != nil || len(d) != 1 {
		t.Fatal(d, e2)
	}
	readEq(t, filepath.Join(r.dst, "folder/name.bin"), b)
}

func TestConcurrentPeersSameNameNoLoss(t *testing.T) {
	r := newRig(t)
	a := []byte("first")
	b := []byte("second")
	f := mkfile("entry.txt", a)
	g := mkfile("entry.txt", b)
	o := r.offer(f)
	q, e := r.m.CreateOffer(bob, []File{g})
	if e != nil {
		t.Fatal(e)
	}
	r.approve(o)
	r.approve(q)
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, x := range []struct {
		peer string
		o    Offer
		f    File
		b    []byte
	}{{alice, o, f, a}, {bob, q, g, b}} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, e := r.m.WriteChunk(x.peer, x.o.ID, x.f.Path, 0, bytes.NewReader(x.b), int64(len(x.b)))
			if e == nil {
				e = r.m.Finish(x.peer, x.o.ID, x.f.Path)
			}
			errs <- e
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		if e != nil {
			t.Fatal(e)
		}
	}
	x, _ := r.m.Get(o.ID)
	y, _ := r.m.Get(q.ID)
	if x.Progress[f.Path].PublishedPath == y.Progress[g.Path].PublishedPath {
		t.Fatal("same destination")
	}
	readEq(t, filepath.Join(r.dst, x.Progress[f.Path].PublishedPath), a)
	readEq(t, filepath.Join(r.dst, y.Progress[g.Path].PublishedPath), b)
}

func TestStateLockCapacityAndUntrustedJournal(t *testing.T) {
	r := newRig(t)
	if alt, e := Open(r.state); e == nil {
		alt.Close()
		t.Fatal("concurrent receiver state open")
	}
	f := mkfile("x", nil)
	var os1 []Offer
	for i := 0; i < MaxActivePerPeer; i++ {
		os1 = append(os1, r.offer(f))
	}
	if _, e := r.m.CreateOffer(alice, []File{f}); !errors.Is(e, ErrCapacity) {
		t.Fatal(e)
	}
	if e := r.m.Approve(os1[0].ID, r.state); !errors.Is(e, ErrUnsafe) {
		t.Fatal(e)
	}
	if e := r.m.Reject(os1[0].ID); e != nil {
		t.Fatal(e)
	}
	if _, e := r.m.CreateOffer(alice, []File{f}); e != nil {
		t.Fatal(e)
	}
	r.m.Close()
	if err := os.WriteFile(filepath.Join(r.state, recordName(os1[1].ID)), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if alt, e := Open(r.state); e == nil {
		alt.Close()
		t.Fatal("corrupted state silently accepted")
	}
}

func TestReadCancellationAndEmptyTouchedOnlyOnFinish(t *testing.T) {
	r := newRig(t)
	b := []byte("data")
	f := mkfile("data", b)
	o := r.offer(f)
	r.approve(o)
	r.write(o, f, 0, b)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if e := r.m.FinishContext(ctx, alice, o.ID, f.Path); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	if _, e := os.Stat(filepath.Join(r.dst, f.Path)); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("cancelled transfer published", e)
	}
	r.finish(o, f)
}

func TestSelectedRootReplacedWhileOffline(t *testing.T) {
	r := newRig(t)
	b := []byte("data")
	f := mkfile("x", b)
	o := r.offer(f)
	r.approve(o)
	r.write(o, f, 0, b[:1])
	r.m.Close()
	if runtime.GOOS == "windows" {
		t.Skip("directory renaming via emulator differs from Windows hardware; tested on Linux")
	}
	backup := r.dst + "-moved"
	if e := os.Rename(r.dst, backup); e != nil {
		t.Fatal(e)
	}
	if e := os.Mkdir(r.dst, 0700); e != nil {
		t.Fatal(e)
	}
	r.reopen()
	if _, e := r.m.WriteChunk(alice, o.ID, f.Path, 1, bytes.NewReader(b[1:]), 3); e == nil {
		t.Fatal("replacement root accepted")
	}
	if d, _ := os.ReadDir(r.dst); len(d) != 0 {
		t.Fatal("replacement touched", d)
	}
}

func TestInterruptedReaderDoesNotPinOfferLock(t *testing.T) {
	r := newRig(t)
	f := mkfile("one", []byte("x"))
	o := r.offer(f)
	r.approve(o)
	pr, pw := io.Pipe()
	done := make(chan error, 1)
	go func() { _, e := r.m.WriteChunk(alice, o.ID, f.Path, 0, pr, 1); done <- e }()
	if e := r.m.Cancel(o.ID); e != nil {
		t.Fatal(e)
	}
	_ = pw.Close()
	_ = pr.Close()
	if e := <-done; e == nil {
		t.Fatal("cancelled read accepted")
	}
}

func TestPendingApprovalCrashIsNeverConsent(t *testing.T) {
	r := newRig(t)
	b := []byte("protected")
	f := mkfile("doc", b)
	o := r.offer(f)
	r.approve(o)
	e, _ := r.m.lookup(o.ID)
	e.mu.Lock()
	rec := copyRecord(e.r)
	rec.Offer.Status = StatusPending
	if er := r.m.commit(e, rec); er != nil {
		t.Fatal(er)
	}
	e.mu.Unlock()
	r.reopen()
	if _, er := r.m.WriteChunk(alice, o.ID, f.Path, 0, bytes.NewReader(b), int64(len(b))); !errors.Is(er, ErrState) {
		t.Fatal(er)
	}
	r.approve(o)
	r.write(o, f, 0, b)
	r.finish(o, f)
	readEq(t, filepath.Join(r.dst, "doc"), b)
}
func TestMovedPublicationRecoveryChecksSourceIdentity(t *testing.T) {
	for _, replace := range []bool{false, true} {
		t.Run(fmt.Sprintf("replaced-%t", replace), func(t *testing.T) {
			r := newRig(t)
			b := []byte("recoverable move")
			f := mkfile("note", b)
			o := r.offer(f)
			r.approve(o)
			r.write(o, f, 0, b)
			e, _ := r.m.lookup(o.ID)
			e.mu.Lock()
			fp, er := regular(e.stage, partName(0), os.O_RDONLY, true)
			if er != nil {
				t.Fatal(er)
			}
			_, key, er := objectKey(fp)
			fp.Close()
			if er != nil {
				t.Fatal(er)
			}
			if key == "" {
				e.mu.Unlock()
				t.Skip("filesystem has no stable file ID")
			}
			rec := copyRecord(e.r)
			rec.Intents[f.Path] = f.Path
			rec.SourceKeys[f.Path] = key
			if er = r.m.commit(e, rec); er != nil {
				t.Fatal(er)
			}
			if er = e.root.Rename(stageName(o.ID)+"/"+partName(0), f.Path); er != nil {
				t.Fatal(er)
			}
			if replace {
				if er = os.Rename(filepath.Join(r.dst, f.Path), filepath.Join(r.dst, "preserved")); er != nil {
					t.Fatal(er)
				}
				if er = os.WriteFile(filepath.Join(r.dst, f.Path), b, 0600); er != nil {
					t.Fatal(er)
				}
			}
			e.mu.Unlock()
			r.reopen()
			er = r.m.Finish(alice, o.ID, f.Path)
			if replace {
				if !errors.Is(er, ErrUnsafe) {
					t.Fatal(er)
				}
				readEq(t, filepath.Join(r.dst, "preserved"), b)
			} else if er != nil {
				t.Fatal(er)
			}
			readEq(t, filepath.Join(r.dst, f.Path), b)
		})
	}
}
func TestPeerReceiptDoesNotRevealLocalName(t *testing.T) {
	r := newRig(t)
	b := []byte("send")
	f := mkfile("a", b)
	o := r.offer(f)
	r.approve(o)
	if e := os.WriteFile(filepath.Join(r.dst, "a"), []byte("old"), 0600); e != nil {
		t.Fatal(e)
	}
	r.write(o, f, 0, b)
	r.finish(o, f)
	local, _ := r.m.Get(o.ID)
	peer, _ := r.m.GetForPeer(alice, o.ID)
	if local.Progress["a"].PublishedPath != "a (2)" || peer.Progress["a"].PublishedPath != "" || !peer.Progress["a"].Done {
		t.Fatalf("local or peer receipt incorrect")
	}
}
func TestDiskReservationsWithoutAllocatingPayload(t *testing.T) {
	r := newRig(t)
	avail, err := spaceAt(r.dst)
	if err != nil {
		t.Fatal(err)
	}
	n := int64(avail/2 + 1)
	if n > MaxFileSize {
		t.Skip("volume too large for two bounded offers to promise collectively")
	}
	f := mkfile("large", nil)
	f.Size = n
	first := r.offer(f)
	second := r.offer(f)
	r.approve(first)
	if e := r.m.Approve(second.ID, r.dst); !errors.Is(e, ErrCapacity) {
		t.Fatalf("over-committed free space: %v", e)
	}
	if e := r.m.Cancel(first.ID); e != nil {
		t.Fatal(e)
	}
	r.approve(second)
}
func TestMissingPartialRequestsSafeSingleFileRestart(t *testing.T) {
	r := newRig(t)
	b := []byte("new payload")
	f := mkfile("note", b)
	o := r.offer(f)
	r.approve(o)
	r.write(o, f, 0, b[:2])
	r.m.Close()
	if e := os.Remove(filepath.Join(r.dst, stageName(o.ID), partName(0))); e != nil {
		t.Fatal(e)
	}
	r.reopen()
	n, e := r.m.WriteChunk(alice, o.ID, f.Path, 2, bytes.NewReader(b[2:]), int64(len(b)-2))
	if n != 0 || !errors.Is(e, ErrIntegrity) {
		t.Fatal(n, e)
	}
	r.write(o, f, 0, b)
	r.finish(o, f)
	readEq(t, filepath.Join(r.dst, f.Path), b)
}
func TestCancelWithUnknownStagingEntriesNeverRecurses(t *testing.T) {
	r := newRig(t)
	b := []byte("x")
	f := mkfile("doc", b)
	o := r.offer(f)
	r.approve(o)
	unknown := filepath.Join(r.dst, stageName(o.ID), "unrecognized")
	if e := os.WriteFile(unknown, []byte("do not delete"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := r.m.Cancel(o.ID); !errors.Is(e, ErrUnsafe) {
		t.Fatal(e)
	}
	readEq(t, unknown, []byte("do not delete"))
	got, _ := r.m.Get(o.ID)
	if got.Status != StatusCancelled {
		t.Fatal(got.Status)
	}
	if e := os.Remove(unknown); e != nil {
		t.Fatal(e)
	}
	if e := r.m.RetryCleanup(o.ID); e != nil {
		t.Fatal(e)
	}
}
func TestSnapshotReadsWhileOfferLocked(t *testing.T) {
	r := newRig(t)
	o := r.offer(mkfile("z", nil))
	e, _ := r.m.lookup(o.ID)
	e.mu.Lock()
	done := make(chan bool)
	go func() {
		_, ok := r.m.Get(o.ID)
		p, _ := r.m.GetForPeer(alice, o.ID)
		l := r.m.List()
		done <- ok && p.ID == o.ID && len(l) == 1
	}()
	select {
	case ok := <-done:
		e.mu.Unlock()
		if !ok {
			t.Fatal("bad snapshot")
		}
	case <-time.After(time.Second):
		e.mu.Unlock()
		<-done
		t.Fatal("UI snapshot waited on disk lock")
	}
}

func BenchmarkReceive32MiB(b *testing.B) {
	part := bytes.Repeat([]byte("OfflineBridge.42!"), (1<<20)/16)[:1<<20]
	h := sha256.New()
	for i := 0; i < 32; i++ {
		_, _ = h.Write(part)
	}
	f := File{Path: "payload.bin", Size: int64(len(part)) * 32, SHA256: hex.EncodeToString(h.Sum(nil))}
	b.ReportAllocs()
	b.SetBytes(f.Size)
	b.ResetTimer()
	for it := 0; it < b.N; it++ {
		base := b.TempDir()
		dst := filepath.Join(base, "inbox")
		if e := os.Mkdir(dst, 0700); e != nil {
			b.Fatal(e)
		}
		m, e := Open(filepath.Join(base, "state"))
		if e != nil {
			b.Fatal(e)
		}
		o, e := m.CreateOffer(alice, []File{f})
		if e != nil {
			b.Fatal(e)
		}
		if e = m.Approve(o.ID, dst); e != nil {
			b.Fatal(e)
		}
		var off int64
		for i := 0; i < 32; i++ {
			off, e = m.WriteChunk(alice, o.ID, f.Path, off, bytes.NewReader(part), int64(len(part)))
			if e != nil {
				b.Fatal(e)
			}
		}
		if e = m.Finish(alice, o.ID, f.Path); e != nil {
			b.Fatal(e)
		}
		if e = m.Close(); e != nil {
			b.Fatal(e)
		}
	}
}

func TestCancelAfterPublicationKeepsVerifiedReceipt(t *testing.T) {
	r := newRig(t)
	b := []byte("already visible")
	f := mkfile("final", b)
	o := r.offer(f)
	r.approve(o)
	r.write(o, f, 0, b)
	e, _ := r.m.lookup(o.ID)
	e.mu.Lock()
	rec := copyRecord(e.r)
	rec.Intents[f.Path] = f.Path
	if err := r.m.commit(e, rec); err != nil {
		t.Fatal(err)
	}
	if err := e.root.Link(stageName(o.ID)+"/"+partName(0), f.Path); err != nil {
		t.Fatal(err)
	}
	e.mu.Unlock()
	r.reopen()
	if er := r.m.Cancel(o.ID); er != nil {
		t.Fatal(er)
	}
	got, _ := r.m.Get(o.ID)
	if got.Status != StatusCancelled || !got.Progress[f.Path].Done {
		t.Fatal(got)
	}
	readEq(t, filepath.Join(r.dst, f.Path), b)
}

func TestPinnedReceiptSurvivesRestartAndHistoryChurn(t *testing.T) {
	r := newRig(t)
	b := []byte("do not lose reviewed bytes")
	f := mkfile("review.txt", b)
	if err := os.WriteFile(filepath.Join(r.dst, "review.txt"), []byte("local original"), 0600); err != nil {
		t.Fatal(err)
	}
	pinned, err := r.m.CreatePinnedOffer(alice, []File{f})
	if err != nil {
		t.Fatal(err)
	}
	r.approve(pinned)
	r.write(pinned, f, 0, b)
	r.finish(pinned, f)
	r.reopen()
	if !r.m.IsPinned(pinned.ID) {
		t.Fatal("lost persisted pin")
	}
	old := r.offer(mkfile("history", nil))
	if err := r.m.Reject(old.ID); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < MaxHistory+20; i++ {
		o := r.offer(mkfile("history", nil))
		if err := r.m.Reject(o.ID); err != nil {
			t.Fatal(err)
		}
	}
	readEq(t, filepath.Join(r.dst, "review.txt"), []byte("local original"))
	readEq(t, filepath.Join(r.dst, "review (2).txt"), b)
	p, ok := r.m.Get(pinned.ID)
	if !ok || p.Status != StatusCompleted || p.Progress[f.Path].PublishedPath != "review (2).txt" {
		t.Fatalf("missing protected receipt %+v", p)
	}
	if _, ok = r.m.Get(old.ID); ok {
		t.Fatal("old unpinned metadata not compacted")
	}
	r.reopen()
	if !r.m.IsPinned(pinned.ID) {
		t.Fatal("lost pin after churn")
	}
	q, ok := r.m.GetForPeer(alice, pinned.ID)
	if !ok || q.Progress[f.Path].PublishedPath != "" {
		t.Fatal("private receipt leaked")
	}
	if err = r.m.UnpinReceipt(pinned.ID); err != nil {
		t.Fatal(err)
	}
	r.reopen()
	if r.m.IsPinned(pinned.ID) {
		t.Fatal("unpin did not persist")
	}
	for i := 0; i < MaxHistory+4; i++ {
		o := r.offer(mkfile("history", nil))
		if err = r.m.Reject(o.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok = r.m.Get(pinned.ID); ok {
		t.Fatal("released receipt not compacted")
	}
	readEq(t, filepath.Join(r.dst, "review.txt"), []byte("local original"))
	readEq(t, filepath.Join(r.dst, "review (2).txt"), b)
}
func TestPinCapacityAndExplicitRelease(t *testing.T) {
	r := newRig(t)
	f := mkfile("pending.bin", nil)
	ids := make([]string, 0, MaxPinnedReceipts)
	for i := 0; i < MaxPinnedReceipts; i++ {
		o, err := r.m.CreatePinnedOffer(alice, []File{f})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, o.ID)
		if err = r.m.Reject(o.ID); err != nil {
			t.Fatal(err)
		}
	}
	r.reopen()
	if _, err := r.m.CreatePinnedOffer(alice, []File{f}); !errors.Is(err, ErrCapacity) {
		t.Fatalf("pin cap: %v", err)
	}
	other := r.offer(f)
	if err := r.m.PinReceipt(other.ID); !errors.Is(err, ErrCapacity) {
		t.Fatal(err)
	}
	if r.m.IsPinned(other.ID) {
		t.Fatal("failed pin changed record")
	}
	for _, id := range ids {
		if !r.m.IsPinned(id) {
			t.Fatal("pin silently evicted")
		}
	}
	if err := r.m.UnpinReceipt(ids[0]); err != nil {
		t.Fatal(err)
	}
	if err := r.m.PinReceipt(other.ID); err != nil {
		t.Fatal(err)
	}
	if err := r.m.PinReceipt(other.ID); err != nil {
		t.Fatal("idempotent pin failed", err)
	}
	if err := r.m.UnpinReceipt(strings.Repeat("f", 32)); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}
func TestPinPersistenceFailureLeavesOriginalState(t *testing.T) {
	r := newRig(t)
	o := r.offer(mkfile("doc", nil))
	recordPath := filepath.Join(r.state, recordName(o.ID))
	data, err := os.ReadFile(recordPath)
	if err != nil {
		t.Fatal(err)
	}
	original := recordPath + ".saved"
	if err = os.Rename(recordPath, original); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(recordPath, 0700); err != nil {
		t.Fatal(err)
	}
	if err = r.m.PinReceipt(o.ID); err == nil || r.m.IsPinned(o.ID) {
		t.Fatal("unpersisted pin reported", err)
	}
	if err = os.Remove(recordPath); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(original, recordPath); err != nil {
		t.Fatal(err)
	}
	readEq(t, recordPath, data)
	if err = r.m.PinReceipt(o.ID); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(recordPath)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(recordPath, original); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(recordPath, 0700); err != nil {
		t.Fatal(err)
	}
	if err = r.m.UnpinReceipt(o.ID); err == nil || !r.m.IsPinned(o.ID) {
		t.Fatal("failed unpin failed open", err)
	}
	if err = os.Remove(recordPath); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(original, recordPath); err != nil {
		t.Fatal(err)
	}
	readEq(t, recordPath, data)
	r.reopen()
	if !r.m.IsPinned(o.ID) {
		t.Fatal("failed unpin pruned pin")
	}
}
