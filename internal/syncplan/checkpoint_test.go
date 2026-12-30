package syncplan

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
)

func TestCheckpointRoundTripAndDeterministicBytes(t *testing.T) {
	p := filepath.Join(t.TempDir(), "private", "history", "s.json")
	got, e := LoadCheckpoint(p)
	if e != nil || len(got) != 0 {
		t.Fatal(got, e)
	}
	s := snap(file("b/other", "q"), file("a&b.md", "abc"), file("empty", ""))
	if e = SaveCheckpoint(p, s); e != nil {
		t.Fatal(e)
	}
	a, _ := os.ReadFile(p)
	got, e = LoadCheckpoint(p)
	if e != nil || !reflect.DeepEqual(s, got) {
		t.Fatal(got, e)
	}
	if e = SaveCheckpoint(p, got); e != nil {
		t.Fatal(e)
	}
	b, _ := os.ReadFile(p)
	if !bytes.Equal(a, b) {
		t.Fatalf("nondeterministic: %q %q", a, b)
	}
	x, _ := Fingerprint(s)
	y, _ := Fingerprint(got)
	if x != y || len(x) != 64 {
		t.Fatal(x, y)
	}
	if err := SaveCheckpoint(p, Snapshot{"x": {Path: "x", Size: 4, SHA256: "no"}}); err == nil {
		t.Fatal("saved invalid")
	}
	c, _ := os.ReadFile(p)
	if !bytes.Equal(c, b) {
		t.Fatal("invalid replacement mutated checkpoint")
	}
}
func TestCheckpointRejectsCorruptionAndSymlink(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "s.json")
	s := snap(file("a", "abc"))
	if e := SaveCheckpoint(p, s); e != nil {
		t.Fatal(e)
	}
	orig, _ := os.ReadFile(p)
	for _, data := range [][]byte{[]byte("{"), append(append([]byte{}, orig...), []byte(" true")...), bytes.Replace(orig, []byte(`"version":1`), []byte(`"version":200`), 1), bytes.Replace(orig, []byte(`"size":3`), []byte(`"size":2`), 1), bytes.Replace(orig, []byte(`"algorithm"`), []byte(`"rogue"`), 1)} {
		if e := os.WriteFile(p, data, 0600); e != nil {
			t.Fatal(e)
		}
		if s, e := LoadCheckpoint(p); !errors.Is(e, ErrCheckpoint) || s != nil {
			t.Fatalf("accepted corrupt checkpoint %q: %v %v", data, s, e)
		}
	}
	var c checkpoint
	_ = json.Unmarshal(orig, &c)
	c.Files = append(c.Files, c.Files[0])
	dup, _ := json.Marshal(c)
	_ = os.WriteFile(p, dup, 0600)
	if s, e := LoadCheckpoint(p); !errors.Is(e, ErrCheckpoint) || s != nil {
		t.Fatal("dup path", s, e)
	}
	link := filepath.Join(dir, "link.json")
	if e := os.Symlink(p, link); e != nil {
		t.Skip(e)
	}
	if s, e := LoadCheckpoint(link); !errors.Is(e, ErrCheckpoint) || s != nil {
		t.Fatal(s, e)
	}
	if e := SaveCheckpoint(link, Snapshot{}); !errors.Is(e, ErrCheckpoint) {
		t.Fatal(e)
	}
}
func TestConcurrentCheckpointsAreWhole(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sync.json")
	a, b := variant("a"), variant("b")
	if e := SaveCheckpoint(p, a); e != nil {
		t.Fatal(e)
	}
	var wg sync.WaitGroup
	errorsC := make(chan error, 3)
	for _, s := range []Snapshot{a, b} {
		wg.Add(1)
		go func(s Snapshot) {
			defer wg.Done()
			for i := 0; i < 12; i++ {
				if e := SaveCheckpoint(p, s); e != nil {
					errorsC <- e
					return
				}
			}
		}(s)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 40; i++ {
			s, e := LoadCheckpoint(p)
			if e != nil {
				// Reader can observe an identity change between Lstat and open.
				// It safely retries; a malformed/torn checkpoint isn't acceptable.
				if e.Error() == "invalid synchronization checkpoint: changed file" {
					continue
				}
				errorsC <- e
				return
			}
			if !reflect.DeepEqual(s, a) && !reflect.DeepEqual(s, b) {
				errorsC <- errors.New("torn checkpoint")
				return
			}
		}
	}()
	wg.Wait()
	close(errorsC)
	for e := range errorsC {
		t.Fatal(e)
	}
}
