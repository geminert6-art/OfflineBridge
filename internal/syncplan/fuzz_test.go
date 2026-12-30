package syncplan

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"reflect"
	"testing"
)

func makeFuzzSnapshot(data []byte, off int) Snapshot {
	s := Snapshot{}
	for i := 0; i < 12; i++ {
		k := off*12 + i
		if k >= len(data) {
			continue
		}
		b := data[k]
		if b%4 == 0 {
			continue
		}
		name := fmt.Sprintf("folder/p%02d.dat", i)
		payload := []byte{b % 13, byte(i)}
		h := sha256.Sum256(payload)
		s[name] = File{Path: name, Size: int64(len(payload)), SHA256: hex.EncodeToString(h[:])}
	}
	return s
}
func FuzzReconciliationSafety(f *testing.F) {
	f.Add([]byte{1, 2, 3, 4, 5, 6, 7, 8, 9})
	f.Add([]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 1, 1, 2, 4, 5, 6, 0, 8, 9, 10, 0, 12, 2, 3, 3, 4, 5, 6, 7, 8, 8, 10, 4, 12})
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 256 {
			t.Skip()
		}
		b, l, r := makeFuzzSnapshot(data, 0), makeFuzzSnapshot(data, 1), makeFuzzSnapshot(data, 2)
		actions, e := Plan(b, l, r)
		if e != nil {
			t.Fatal(e)
		}
		again, e := Plan(b, l, r)
		if e != nil || !reflect.DeepEqual(actions, again) {
			t.Fatal("nondeterministic planner")
		}
		seen := map[string]bool{}
		for _, a := range actions {
			if seen[a.Path] {
				t.Fatal("duplicate action")
			}
			seen[a.Path] = true
			base, left, right := ptr(b, a.Path), ptr(l, a.Path), ptr(r, a.Path)
			if equal(left, right) {
				t.Fatal("planned equal content")
			}
			switch a.Kind {
			case KindSend:
				if left == nil || !equal(base, right) || a.TargetPath != a.Path || a.Bytes != left.Size {
					t.Fatal("send not one-sided")
				}
			case KindReceive:
				if right == nil || !equal(base, left) || a.TargetPath != a.Path || a.Bytes != right.Size {
					t.Fatal("receive not one-sided")
				}
			case KindReviewDelete, KindDeleteConflict:
				if base == nil || ((left == nil) == (right == nil)) || a.TargetPath != "" {
					t.Fatal("destructive delete classification")
				}
			case KindConflict:
				if left == nil || right == nil || equal(base, left) || equal(base, right) || a.TargetPath != "" {
					t.Fatal("unsafe conflict classification")
				}
			default:
				t.Fatal("unknown action")
			}
		}
		common, e := Common(b, l, r)
		if e != nil {
			t.Fatal(e)
		}
		for i := 0; i < 12; i++ {
			p := fmt.Sprintf("folder/p%02d.dat", i)
			base, left, right := ptr(b, p), ptr(l, p), ptr(r, p)
			got := ptr(common, p)
			if equal(left, right) {
				if !equal(got, left) {
					t.Fatal("checkpoint did not reflect mutual equal state")
				}
			} else if !equal(got, base) {
				t.Fatal("checkpoint advanced unresolved difference")
			}
		}
	})
}
