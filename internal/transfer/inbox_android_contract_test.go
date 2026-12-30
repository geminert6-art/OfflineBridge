package transfer

import (
	"os"
	"path/filepath"
	"testing"
)

// Independent approved offers may publish case-distinct names on a
// case-sensitive Android/Linux private Inbox. Export must preserve both.
func TestCaseDistinctIndependentReceiptNames(t *testing.T) {
	r := newRig(t)
	a, b := []byte("case A"), []byte("case B")
	f, g := mkfile("Notes.txt", a), mkfile("notes.txt", b)
	o := r.offer(f)
	r.approve(o)
	r.write(o, f, 0, a)
	r.finish(o, f)
	if _, err := os.Stat(filepath.Join(r.dst, g.Path)); err == nil {
		t.Skip("case-insensitive filesystem")
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}
	p := r.offer(g)
	r.approve(p)
	r.write(p, g, 0, b)
	r.finish(p, g)
	one, _ := r.m.Get(o.ID)
	two, _ := r.m.Get(p.ID)
	if one.Progress[f.Path].PublishedPath != f.Path || two.Progress[g.Path].PublishedPath != g.Path {
		t.Fatal("unexpected publication")
	}
	readEq(t, filepath.Join(r.dst, f.Path), a)
	readEq(t, filepath.Join(r.dst, g.Path), b)
}
