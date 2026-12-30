package syncplan

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"testing"
)

func file(p, s string) File {
	d := sha256.Sum256([]byte(s))
	return File{p, int64(len(s)), hex.EncodeToString(d[:])}
}
func snap(fs ...File) Snapshot {
	s := Snapshot{}
	for _, f := range fs {
		s[f.Path] = f
	}
	return s
}
func variant(ver string) Snapshot {
	if ver == "-" {
		return Snapshot{}
	}
	return snap(file("journal.txt", ver))
}
func TestPlanTruthTable(t *testing.T) {
	for _, tt := range []struct{ label, b, l, r, w string }{
		{"all-empty", "-", "-", "-", ""}, {"unchanged", "a", "a", "a", ""}, {"new-here", "-", "a", "-", KindSend}, {"new-there", "-", "-", "a", KindReceive},
		{"first-identical", "-", "a", "a", ""}, {"first-divergent", "-", "a", "b", KindConflict}, {"only-local-edit", "a", "b", "a", KindSend},
		{"only-remote-edit", "a", "a", "b", KindReceive}, {"same-edit", "a", "b", "b", ""}, {"divergent-edits", "a", "b", "c", KindConflict},
		{"both-deleted", "a", "-", "-", ""}, {"deleted-here", "a", "-", "a", KindReviewDelete}, {"deleted-there", "a", "a", "-", KindReviewDelete},
		{"delete-local-edit-remote", "a", "-", "b", KindDeleteConflict}, {"edit-local-delete-remote", "a", "b", "-", KindDeleteConflict},
	} {
		t.Run(tt.label, func(t *testing.T) {
			base, l, r := variant(tt.b), variant(tt.l), variant(tt.r)
			as, e := Plan(base, l, r)
			if e != nil {
				t.Fatal(e)
			}
			if tt.w == "" {
				if len(as) != 0 {
					t.Fatalf("expected no operation, got %v", as)
				}
				return
			}
			if len(as) != 1 || as[0].Kind != tt.w {
				t.Fatalf("want %s got %+v", tt.w, as)
			}
			a := as[0]
			if a.Path != "journal.txt" || a.Reason == "" {
				t.Fatal(a)
			}
			sum := Summarize(as)
			switch a.Kind {
			case KindSend:
				if a.From != Local || a.To != Remote || a.TargetPath != a.Path || a.Bytes != l[a.Path].Size || sum.Sends != 1 || sum.SendBytes != a.Bytes {
					t.Fatal(a, sum)
				}
			case KindReceive:
				if a.From != Remote || a.To != Local || a.TargetPath != a.Path || a.Bytes != r[a.Path].Size || sum.Receives != 1 || sum.ReceiveBytes != a.Bytes {
					t.Fatal(a, sum)
				}
			default:
				if a.TargetPath != "" || a.Bytes != 0 {
					t.Fatalf("review-only action has destination or payload %+v", a)
				}
			}
		})
	}
}
func TestRenameIsCreateAndDeleteReview(t *testing.T) {
	a := file("old", "same")
	b := file("new", "same")
	as, e := Plan(snap(a), snap(b), snap(a))
	if e != nil {
		t.Fatal(e)
	}
	if len(as) != 2 || as[0].Path != "new" || as[0].Kind != KindSend || as[1].Path != "old" || as[1].Kind != KindReviewDelete {
		t.Fatal(as)
	}
}
func TestCommonDoesNotBlessUnresolvedData(t *testing.T) {
	b := snap(file("conflict", "a"), file("deleted-both", "a"), file("converged", "a"), file("only-one-deleted", "keep"))
	l := snap(file("conflict", "x"), file("converged", "y"), file("new-unequal", "t"), file("new-equal", "q"), file("only-one-deleted", "keep"))
	r := snap(file("conflict", "z"), file("converged", "y"), file("new-equal", "q"))
	g, e := Common(b, l, r)
	if e != nil {
		t.Fatal(e)
	}
	w := snap(file("conflict", "a"), file("converged", "y"), file("new-equal", "q"), file("only-one-deleted", "keep"))
	if !reflect.DeepEqual(g, w) {
		t.Fatalf("got %#v want %#v", g, w)
	}
}
func TestPlannerOrderImmutabilityAndReverseSymmetry(t *testing.T) {
	rnd := rand.New(rand.NewSource(21))
	for n := 0; n < 80; n++ {
		b, l, r := Snapshot{}, Snapshot{}, Snapshot{}
		for _, s := range []Snapshot{b, l, r} {
			for i := range rnd.Perm(32) {
				p := fmt.Sprintf("notes/%03d", i)
				v := rnd.Intn(4)
				if v != 0 {
					s[p] = file(p, fmt.Sprint(v))
				}
			}
		}
		before, _ := json.Marshal([]Snapshot{b, l, r})
		as, e := Plan(b, l, r)
		if e != nil {
			t.Fatal(e)
		}
		bs, e := Plan(b, r, l)
		if e != nil {
			t.Fatal(e)
		}
		if len(as) != len(bs) {
			t.Fatal("reverse count")
		}
		last := ""
		for i, a := range as {
			if a.Path <= last || a.Path != bs[i].Path {
				t.Fatal("not sorted", a.Path, last)
			}
			expect := a.Kind
			switch expect {
			case KindSend:
				expect = KindReceive
			case KindReceive:
				expect = KindSend
			}
			if bs[i].Kind != expect {
				t.Fatal("asymmetric", a, bs[i])
			}
			last = a.Path
		}
		if len(as) > 0 && as[0].Local != nil {
			as[0].Local.SHA256 = "mutated action copy"
		}
		after, _ := json.Marshal([]Snapshot{b, l, r})
		if string(before) != string(after) {
			t.Fatal("plan mutated caller's snapshot")
		}
	}
}
func TestValidatePortablePaths(t *testing.T) {
	valid := []string{"hello.txt", "a/b c.txt", "notes/.gitignore", "Résumé ☕.md", "look/price $3 + 7% (1).txt", "bridges/東京.png", "a...b", "bridge.tmp"}
	for _, p := range valid {
		if e := ValidatePath(p); e != nil {
			t.Errorf("valid %q: %v", p, e)
		}
	}
	invalid := []string{"", ".", "..", "../a", "a/..", "/abs", "C:/x", "a\\b", "a//b", "a/", " NUL.", "a/name ", "a/name.", "a\x00b", "ads:data", "a?b", "a<z", "com1.txt", "a/COn ", "COM¹.txt", "lpt³", "COM0.log", "aux", "conout$.log", "CLOCK$", ".OFFLINEBRIDGE/file", "foo/.OfflineBridge-tmp", "foo/.offlineBridge.baseline", "a/\u202eoverride", "a\u2028b", "a\ufffdb", "bad" + string([]byte{0xff}), strings.Repeat("a", MaxComponentBytes+1), strings.Repeat("d/", MaxDepth) + "f"}
	for _, p := range invalid {
		if e := ValidatePath(p); e == nil {
			t.Errorf("accepted unsafe %q", p)
		}
	}
}
func TestCollisionWithinAcrossAndPrefix(t *testing.T) {
	for _, p := range [][2]string{{"A/b", "a/c"}, {"A", "a"}, {"dir", "DIR/file"}, {"d/f", "d/f/x"}, {"greek/σ", "greek/ς"}, {"K/data", "K/more"}} {
		a, b := file(p[0], "a"), file(p[1], "b")
		if e := Validate(snap(a, b)); !errors.Is(e, ErrCollision) {
			t.Errorf("within %q: %v", p, e)
		}
		if _, e := Plan(nil, snap(a), snap(b)); !errors.Is(e, ErrCollision) {
			t.Errorf("cross %q: %v", p, e)
		}
	}
}
func TestValidationRejectsMalformedSnapshot(t *testing.T) {
	f := file("x", "ok")
	for _, s := range []Snapshot{{"x": {Path: "y", Size: f.Size, SHA256: f.SHA256}}, {"x": {Path: "x", Size: -1, SHA256: f.SHA256}}, {"x": {Path: "x", Size: 1, SHA256: "abcd"}}, {"x": {Path: "x", SHA256: strings.ToUpper(f.SHA256)}}, {"x": {Path: "x", Size: MaxFileSize + 1, SHA256: f.SHA256}}} {
		if e := Validate(s); e == nil {
			t.Fatal(s)
		}
		if a, e := Plan(nil, s, nil); e == nil || a != nil {
			t.Fatal("partial malformed plan")
		}
	}
	s := Snapshot{}
	for i := 0; i <= MaxFiles; i++ {
		p := fmt.Sprintf("q%05d", i)
		s[p] = file(p, "")
	}
	if !errors.Is(Validate(s), ErrLimit) {
		t.Fatal("file limit")
	}
}
func BenchmarkPlan10000(b *testing.B) {
	base := Snapshot{}
	loc := Snapshot{}
	rem := Snapshot{}
	for n := 0; n < 10000; n++ {
		p := fmt.Sprintf("work/%02d/doc-%05d.md", n%16, n)
		f := file(p, "old")
		base[p] = f
		loc[p] = f
		rem[p] = f
		if n%50 == 0 {
			loc[p] = file(p, "new version")
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		a, e := Plan(base, loc, rem)
		if e != nil || len(a) != 200 {
			b.Fatal(len(a), e)
		}
	}
}

func TestKnownEmptyDifferentFromMissingManifest(t *testing.T) {
	if as, e := Plan(nil, Snapshot{}, nil); !errors.Is(e, ErrInvalidManifest) || as != nil {
		t.Fatal(as, e)
	}
	if s, e := Common(nil, nil, Snapshot{}); !errors.Is(e, ErrInvalidManifest) || s != nil {
		t.Fatal(s, e)
	}
	if as, e := Plan(nil, Snapshot{}, Snapshot{}); e != nil || len(as) != 0 {
		t.Fatal(as, e)
	}
}
func TestSuggestConflictPathPortableAndUnused(t *testing.T) {
	f := file("writing/my idea.md", "their version")
	a, e := SuggestConflictPath(f.Path, f, Snapshot{})
	if e != nil || a == f.Path || !strings.HasSuffix(a, ".md") {
		t.Fatal(a, e)
	}
	b, e := SuggestConflictPath(f.Path, f, snap(file(a, "already here")))
	if e != nil || a == b {
		t.Fatal(a, b, e)
	}
	long := "notes/" + strings.Repeat("界", 77) + ".jpg"
	g := file(long, "photo")
	s, e := SuggestConflictPath(long, g, Snapshot{})
	if e != nil || ValidatePath(s) != nil || !strings.HasSuffix(s, ".jpg") {
		t.Fatal(s, e)
	}
}

func TestConflictIndexAvoidsPeersReservedPathsAndCanReuseLocal(t *testing.T) {
	a := file("nested/report.txt", "incoming")
	name, err := SuggestConflictPath(a.Path, a, Snapshot{})
	if err != nil {
		t.Fatal(err)
	}
	original := file(name, "occupied by peer")
	idx, err := NewConflictIndex(snap(original), Snapshot{})
	if err != nil {
		t.Fatal(err)
	}
	n, reuse, err := idx.Target(a.Path, a, true)
	if err != nil || reuse || n == name {
		t.Fatal(n, reuse, err)
	}
	saved := a
	saved.Path = n
	if err = idx.Reserve(saved); err != nil {
		t.Fatal(err)
	}
	n2, reuse, err := idx.Target(a.Path, a, true)
	if err != nil || !reuse || n2 != n {
		t.Fatal(n2, reuse, err)
	}
	n3, reuse, err := idx.Target(a.Path, a, false)
	if err != nil || reuse || n3 == n || n3 == name {
		t.Fatal(n3, reuse, err)
	}
	if _, e := NewConflictIndex(snap(file("a/x", "x")), snap(file("A/b", "y"))); !errors.Is(e, ErrCollision) {
		t.Fatal(e)
	}
	bad := file("invalid", "old")
	bad.Size = 0
	if e := Validate(snap(bad)); !errors.Is(e, ErrInvalidManifest) {
		t.Fatal(e)
	}
}
func BenchmarkConflictNamesBatch10000x512(b *testing.B) {
	local := Snapshot{}
	for j := 0; j < 10000; j++ {
		f := file(fmt.Sprintf("docs/item-%05d.txt", j), "local")
		local[f.Path] = f
	}
	files := make([]File, 512)
	for j := range files {
		files[j] = file(fmt.Sprintf("docs/item-%05d.txt", j), "incoming")
	}
	b.ReportAllocs()
	b.ResetTimer()
	for j := 0; j < b.N; j++ {
		idx, e := NewConflictIndex(local)
		if e != nil {
			b.Fatal(e)
		}
		for _, f := range files {
			n, _, e := idx.Target(f.Path, f, true)
			if e != nil {
				b.Fatal(e)
			}
			f.Path = n
			if e = idx.Reserve(f); e != nil {
				b.Fatal(e)
			}
		}
	}
}
