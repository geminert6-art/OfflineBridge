package transfer

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Independent synthetic reference model: actual stage bytes are separate
// from acknowledged offsets, and every visible filename and digest is
// accounted for. Real receiver methods persist and publish actual files.
type modelFile struct {
	file       File
	want       []byte
	offset     int64
	done       bool
	published  string
	partExists bool
	part       []byte
}
type modelJob struct {
	id, peer, status string
	pinned           bool
	files            []modelFile
}
type transferModel struct {
	t           *testing.T
	r           *rig
	jobs        []modelJob
	live        map[string][]byte
	outsidePath string
	outside     []byte
}

func newTransferModel(t *testing.T, initialPin bool) *transferModel {
	t.Helper()
	r := newRig(t)
	m := &transferModel{t: t, r: r, live: map[string][]byte{}, outsidePath: filepath.Join(filepath.Dir(r.dst), "outside-sentinel"), outside: []byte("outside-must-not-change")}
	if err := os.WriteFile(m.outsidePath, m.outside, 0600); err != nil {
		t.Fatal(err)
	}
	for p, data := range map[string][]byte{"note.txt": []byte("original"), "docs/keep.bin": []byte("unrelated"), "NOTE (2).txt": []byte("case-related-local")} {
		target := filepath.Join(r.dst, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, data, 0600); err != nil {
			t.Fatal(err)
		}
		m.live[p] = data
	}
	paths := []string{"note.txt", "docs/data.bin", "empty"}
	for ji, peer := range []string{alice, bob} {
		j := modelJob{peer: peer, status: StatusPending, pinned: ji == 0 && initialPin}
		payloads := [][]byte{{byte('A' + ji), '1', '2', '3'}, {byte('a' + ji), 'x', 'y'}, nil}
		var files []File
		for i, p := range paths {
			f := mkfile(p, payloads[i])
			files = append(files, f)
			j.files = append(j.files, modelFile{file: f, want: payloads[i]})
		}
		var o Offer
		var e error
		if j.pinned {
			o, e = r.m.CreatePinnedOffer(peer, files)
		} else {
			o, e = r.m.CreateOffer(peer, files)
		}
		if e != nil {
			t.Fatal(e)
		}
		j.id = o.ID
		m.jobs = append(m.jobs, j)
	}
	m.check()
	return m
}
func wrongPeer(peer string) string {
	if peer == alice {
		return bob
	}
	return alice
}
func expectErr(t *testing.T, label string, got, want error) {
	t.Helper()
	if want == nil {
		if got != nil {
			t.Fatalf("%s unexpectedly failed: %v", label, got)
		}
	} else if !errors.Is(got, want) {
		t.Fatalf("%s: error %v, expected %v", label, got, want)
	}
}
func (m *transferModel) check() {
	t := m.t
	t.Helper()
	for ji := range m.jobs {
		j := &m.jobs[ji]
		o, ok := m.r.m.Get(j.id)
		if !ok || o.Status != j.status || o.PeerID != j.peer || len(o.Files) != len(j.files) || len(o.Progress) != len(j.files) {
			t.Fatalf("job %d mismatch: %+v want %s", ji, o, j.status)
		}
		if m.r.m.IsPinned(j.id) != j.pinned {
			t.Fatalf("job %d pin changed", ji)
		}
		if _, ok = m.r.m.GetForPeer(wrongPeer(j.peer), j.id); ok {
			t.Fatal("wrong peer can read status")
		}
		remote, ok := m.r.m.GetForPeer(j.peer, j.id)
		if !ok {
			t.Fatal("authorized status disappeared")
		}
		for fi := range j.files {
			f := &j.files[fi]
			p := o.Progress[f.file.Path]
			want := Progress{Offset: f.offset, Done: f.done, PublishedPath: f.published}
			if o.Files[fi] != f.file || p != want {
				t.Fatalf("job %d file %d progress mismatch: got %+v want %+v", ji, fi, p, want)
			}
			want.PublishedPath = ""
			if remote.Progress[f.file.Path] != want {
				t.Fatal("peer redaction/offset mismatch")
			}
			stagePath := filepath.Join(m.r.dst, stageName(j.id), partName(fi))
			part, err := os.ReadFile(stagePath)
			if f.partExists {
				if err != nil || !bytes.Equal(part, f.part) {
					t.Fatalf("job %d file %d stage: got %x err=%v want %x", ji, fi, part, err, f.part)
				}
			} else if !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("unexpected private part: %v", err)
			}
			if f.done {
				if f.published == "" {
					t.Fatal("completed path missing")
				}
				readEq(t, filepath.Join(m.r.dst, filepath.FromSlash(f.published)), f.want)
			}
		}
	}
	if all := m.r.m.List(); len(all) != len(m.jobs) {
		t.Fatalf("unexpected receipt count %d", len(all))
	}
	readEq(t, m.outsidePath, m.outside)
	seen := map[string]bool{}
	err := filepath.WalkDir(m.r.dst, func(p string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if p == m.r.dst {
			return nil
		}
		rel, e := filepath.Rel(m.r.dst, p)
		if e != nil {
			return e
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if strings.HasPrefix(rel, ".offlinebridge-partials-") {
				for _, j := range m.jobs {
					if rel == stageName(j.id) && j.status == StatusApproved {
						return filepath.SkipDir
					}
				}
				return fmt.Errorf("unapproved/terminal private stage: %s", rel)
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("unexpected symlink %q", rel)
		}
		want, ok := m.live[rel]
		if !ok {
			return fmt.Errorf("unapproved/untracked file %q", rel)
		}
		data, e := os.ReadFile(p)
		if e != nil {
			return e
		}
		if !bytes.Equal(data, want) {
			return fmt.Errorf("visible file %q changed unexpectedly", rel)
		}
		seen[rel] = true
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(seen) != len(m.live) {
		t.Fatalf("visible files lost: %d/%d", len(seen), len(m.live))
	}
}
func (m *transferModel) approve(j *modelJob) {
	want := error(ErrState)
	if j.status == StatusPending {
		want = nil
	}
	e := m.r.m.Approve(j.id, m.r.dst)
	expectErr(m.t, "approve", e, want)
	if e == nil {
		j.status = StatusApproved
	}
}
func (m *transferModel) stop(j *modelJob, status string) {
	var want error
	if j.status != status && (terminal(j.status) || status == StatusRejected && j.status != StatusPending) {
		want = ErrState
	}
	var got error
	if status == StatusRejected {
		got = m.r.m.Reject(j.id)
	} else {
		got = m.r.m.Cancel(j.id)
	}
	expectErr(m.t, status, got, want)
	if want == nil {
		j.status = status
		for i := range j.files {
			j.files[i].partExists = false
			j.files[i].part = nil
		}
	}
}
func (m *transferModel) setPin(j *modelJob, pin bool) {
	var e error
	if pin {
		e = m.r.m.PinReceipt(j.id)
	} else {
		e = m.r.m.UnpinReceipt(j.id)
	}
	expectErr(m.t, "pin transition", e, nil)
	j.pinned = pin
}
func (m *transferModel) write(j *modelJob, fi int, peer, file string, offset int64, body []byte, length int64) {
	f := &j.files[fi]
	var want error
	switch {
	case length <= 0 || length > MaxChunkSize || offset < 0:
		want = ErrInvalid
	case peer != j.peer:
		want = ErrUnauthorized
	case file != f.file.Path:
		want = ErrInvalid
	case j.status != StatusApproved:
		want = ErrState
	case f.done || offset > f.offset || offset > f.file.Size || length > f.file.Size-offset || offset < f.offset && length > f.offset-offset:
		want = ErrOffset
	case int64(len(body)) != length:
		want = ErrInvalid
	default:
		if f.offset > 0 && (!f.partExists || int64(len(f.part)) < f.offset) {
			if f.partExists {
				f.part = nil
			}
			f.offset = 0
			want = ErrIntegrity
			break
		}
		if !f.partExists {
			f.partExists = true
			f.part = nil
		}
		if int64(len(f.part)) > f.offset {
			f.part = f.part[:f.offset]
		}
		if offset < f.offset {
			if !bytes.Equal(f.part[offset:offset+length], body) {
				want = ErrOffset
			}
		} else {
			f.part = append(f.part, body...)
			f.offset += length
		}
	}
	got, e := m.r.m.WriteChunk(peer, j.id, file, offset, bytes.NewReader(body), length)
	expectErr(m.t, "write chunk", e, want)
	if want == nil && got != f.offset {
		m.t.Fatalf("write offset %d expected %d", got, f.offset)
	}
}
func (m *transferModel) finish(j *modelJob, fi int, peer, file string) {
	t := m.t
	f := &j.files[fi]
	var want error
	didPublish := false
	switch {
	case peer != j.peer:
		want = ErrUnauthorized
	case file != f.file.Path:
		want = ErrInvalid
	case f.done:
	case j.status != StatusApproved:
		want = ErrState
	case f.offset != f.file.Size:
		want = ErrOffset
	default:
		if !f.partExists && f.file.Size != 0 || !bytes.Equal(f.part, f.want) {
			f.offset = 0
			if f.partExists {
				f.part = nil
			}
			want = ErrIntegrity
		} else {
			didPublish = true
		}
	}
	e := m.r.m.Finish(peer, j.id, file)
	expectErr(t, "finish", e, want)
	if didPublish {
		o, ok := m.r.m.Get(j.id)
		if !ok {
			t.Fatal("publication lost receipt")
		}
		got := o.Progress[f.file.Path]
		if !got.Done || got.Offset != f.file.Size || got.PublishedPath == "" || ValidatePath(got.PublishedPath) != nil {
			t.Fatalf("bad receipt: %+v", got)
		}
		legal := false
		for i := 1; i <= 32; i++ {
			if got.PublishedPath == collisionName(f.file.Path, i) {
				legal = true
				break
			}
		}
		if !legal {
			t.Fatalf("unexpected published path %q", got.PublishedPath)
		}
		if _, exists := m.live[got.PublishedPath]; exists {
			t.Fatalf("overwrote %s", got.PublishedPath)
		}
		m.live[got.PublishedPath] = append([]byte(nil), f.want...)
		f.done = true
		f.published = got.PublishedPath
		f.partExists = false
		f.part = nil
		all := true
		for _, v := range j.files {
			if !v.done {
				all = false
			}
		}
		if all {
			j.status = StatusCompleted
		}
	}
}
func (m *transferModel) appendPart(j *modelJob, fi int, n byte, corrupt bool) {
	f := &j.files[fi]
	remaining := len(f.want) - int(f.offset)
	body := []byte{'!'}
	if remaining > 0 {
		l := 1 + int(n)%remaining
		body = append([]byte(nil), f.want[f.offset:f.offset+int64(l)]...)
		if corrupt {
			body[0] ^= 0xff
		}
	}
	m.write(j, fi, j.peer, f.file.Path, f.offset, body, int64(len(body)))
}
func (m *transferModel) retryPart(j *modelJob, fi int, a, b byte, wrong bool) {
	f := &j.files[fi]
	if f.offset == 0 {
		m.write(j, fi, j.peer, f.file.Path, 1, []byte{'x'}, 1)
		return
	}
	start := int64(a) % f.offset
	n := int64(1) + int64(b)%(f.offset-start)
	body := make([]byte, n)
	if start+n <= int64(len(f.part)) {
		copy(body, f.part[start:start+n])
	} else {
		for i := range body {
			body[i] = '?'
		}
	}
	if wrong {
		body[0] ^= 0xff
	}
	m.write(j, fi, j.peer, f.file.Path, start, body, n)
}
func (m *transferModel) tamperStage(j *modelJob, fi int, mode byte) {
	f := &j.files[fi]
	if j.status != StatusApproved || f.done || !f.partExists || f.offset == 0 {
		return
	}
	if err := m.r.m.Close(); err != nil {
		m.t.Fatal(err)
	}
	p := filepath.Join(m.r.dst, stageName(j.id), partName(fi))
	switch mode % 4 {
	case 0:
		if err := os.Remove(p); err != nil {
			m.t.Fatal(err)
		}
		f.partExists = false
		f.part = nil
	case 1:
		if len(f.part) > 0 {
			f.part = f.part[:len(f.part)/2]
		}
		if err := os.WriteFile(p, f.part, 0600); err != nil {
			m.t.Fatal(err)
		}
	case 2:
		f.part = append(f.part, 'U', 'N', 'A', 'C', 'K')
		if err := os.WriteFile(p, f.part, 0600); err != nil {
			m.t.Fatal(err)
		}
	case 3:
		if len(f.part) > 0 {
			f.part[0] ^= 0x80
		}
		if err := os.WriteFile(p, f.part, 0600); err != nil {
			m.t.Fatal(err)
		}
	}
	var e error
	m.r.m, e = Open(m.r.state)
	if e != nil {
		m.t.Fatal(e)
	}
}
func (m *transferModel) restart() {
	before := m.r.m.List()
	m.r.reopen()
	after := m.r.m.List()
	if !reflect.DeepEqual(before, after) {
		m.t.Fatal("acknowledged metadata changed across restart")
	}
}

const stateMachineOps = 25

func (m *transferModel) step(op, target, a, b byte) {
	j := &m.jobs[int(target)&1]
	fi := int(target>>1) % len(j.files)
	f := &j.files[fi]
	switch op % stateMachineOps {
	case 0:
		m.approve(j)
	case 1:
		m.stop(j, StatusRejected)
	case 2:
		m.stop(j, StatusCancelled)
	case 3:
		m.appendPart(j, fi, a, false)
	case 4:
		m.appendPart(j, fi, a, true)
	case 5:
		m.retryPart(j, fi, a, b, false)
	case 6:
		m.retryPart(j, fi, a, b, true)
	case 7:
		m.finish(j, fi, j.peer, f.file.Path)
	case 8:
		m.write(j, fi, wrongPeer(j.peer), f.file.Path, f.offset, []byte{'z'}, 1)
	case 9:
		m.finish(j, fi, wrongPeer(j.peer), f.file.Path)
	case 10:
		m.write(j, fi, j.peer, f.file.Path, -1, []byte{'x'}, 1)
	case 11:
		m.write(j, fi, j.peer, f.file.Path, f.offset+1, []byte{'x'}, 1)
	case 12:
		m.write(j, fi, j.peer, f.file.Path, f.offset, nil, MaxChunkSize+1)
	case 13:
		m.write(j, fi, j.peer, f.file.Path, f.offset, []byte{'a'}, 2)
	case 14:
		m.write(j, fi, j.peer, f.file.Path, f.offset, []byte{'a', 'b'}, 1)
	case 15:
		m.restart()
	case 16:
		m.setPin(j, a&1 == 1)
	case 17:
		path := []string{"../outside-sentinel", "docs/../note.txt", "C:/bad", "/absolute", "a\\b", ".offlinebridge-receiver.lock", "unoffered.txt"}[int(a)%7]
		m.write(j, fi, j.peer, path, f.offset, []byte{'x'}, 1)
	case 18:
		bad := []string{"../outside-sentinel", "a//b", "C:/bad", "/absolute", "a\\b", "NUL.txt", ".offlinebridge-cache", "a:stream"}[int(a)%8]
		_, e := m.r.m.CreateOffer(j.peer, []File{mkfile(bad, []byte("bad"))})
		if e == nil {
			m.t.Fatalf("unsafe manifest accepted %q", bad)
		}
	case 19:
		if j.status == StatusPending {
			e := m.r.m.Approve(j.id, m.r.state)
			expectErr(m.t, "overlap approval", e, ErrUnsafe)
		}
	case 20:
		m.tamperStage(j, fi, a)
	case 21:
		m.finish(j, fi, j.peer, f.file.Path)
		m.finish(j, fi, j.peer, f.file.Path)
	case 22:
		if j.status == StatusApproved && !f.done {
			m.appendPart(j, fi, a, b&1 != 0)
			m.finish(j, fi, j.peer, f.file.Path)
		}
	case 23:
		want := error(ErrState)
		if terminal(j.status) {
			want = nil
		}
		e := m.r.m.RetryCleanup(j.id)
		expectErr(m.t, "retry cleanup", e, want)
	case 24:
		if f.offset > 0 {
			m.write(j, fi, j.peer, f.file.Path, f.offset-1, []byte{'x', 'y'}, 2)
		} else {
			m.write(j, fi, j.peer, f.file.Path, 0, nil, 0)
		}
	}
	m.check()
}
func encodeSteps(initialPin bool, steps ...[4]byte) []byte {
	start := byte(0)
	if initialPin {
		start = 1
	}
	out := []byte{start}
	for _, step := range steps {
		out = append(out, step[:]...)
	}
	return out
}
func FuzzTransferStateMachine(f *testing.F) {
	f.Add(encodeSteps(true, [4]byte{0, 0, 0, 0}, [4]byte{3, 0, 1, 0}, [4]byte{5, 0, 0, 0}, [4]byte{6, 0, 0, 0}, [4]byte{15}, [4]byte{7, 0}, [4]byte{3, 0, 2}, [4]byte{7, 0}, [4]byte{3, 2, 2}, [4]byte{7, 2}, [4]byte{7, 4}, [4]byte{21, 4}, [4]byte{16, 0, 0}))
	f.Add(encodeSteps(false, [4]byte{0, 0}, [4]byte{4, 0, 3}, [4]byte{7, 0}, [4]byte{3, 0, 3}, [4]byte{7, 0}, [4]byte{0, 1}, [4]byte{3, 1, 3}, [4]byte{7, 1}, [4]byte{8, 3}, [4]byte{9, 3}, [4]byte{7, 5}, [4]byte{2, 0}, [4]byte{1, 1}, [4]byte{15}))
	f.Add(encodeSteps(true, [4]byte{0, 0}, [4]byte{3, 0, 2}, [4]byte{20, 0, 2}, [4]byte{5, 0, 0, 1}, [4]byte{20, 0, 1}, [4]byte{3, 0, 0}, [4]byte{3, 0, 3}, [4]byte{20, 0, 0}, [4]byte{7, 0}, [4]byte{3, 0, 3}, [4]byte{20, 0, 3}, [4]byte{7, 0}, [4]byte{3, 0, 3}, [4]byte{7, 0}, [4]byte{2, 0}, [4]byte{23, 0}))
	f.Add(encodeSteps(false, [4]byte{19, 0}, [4]byte{18, 0, 0}, [4]byte{17, 0, 0}, [4]byte{1, 0}, [4]byte{0, 0}, [4]byte{2, 1}, [4]byte{7, 5}, [4]byte{8, 1}, [4]byte{15}, [4]byte{16, 1, 1}, [4]byte{16, 1, 0}))
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) == 0 || len(data) > 1+64*4 {
			t.Skip()
		}
		m := newTransferModel(t, data[0]&1 == 1)
		for i := 1; i+3 < len(data); i += 4 {
			m.step(data[i], data[i+1], data[i+2], data[i+3])
		}
	})
}
