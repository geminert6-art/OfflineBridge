package syncplan

import (
	"fmt"
	"sort"
)

func ptr(s Snapshot, p string) *File {
	if f, ok := s[p]; ok {
		return &f
	}
	return nil
}
func equal(a, b *File) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Size == b.Size && a.SHA256 == b.SHA256
}
func union(base, local, remote Snapshot) ([]string, error) {
	if local == nil || remote == nil {
		return nil, fmt.Errorf("%w: incomplete local or remote scan (use a non-nil empty snapshot for a known empty folder)", ErrInvalidManifest)
	}
	shape := &shapeNode{}
	seen := make(map[string]struct{})
	for _, s := range []Snapshot{base, local, remote} {
		if e := validate(s, shape); e != nil {
			return nil, e
		}
		for p := range s {
			seen[p] = struct{}{}
		}
	}
	paths := make([]string, 0, len(seen))
	for p := range seen {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	return paths, nil
}

// Plan performs a deterministic three-way comparison of full, independently
// scanned trees. Existing remote data is not implicitly replaced by an Action.
func Plan(base, local, remote Snapshot) ([]Action, error) {
	paths, e := union(base, local, remote)
	if e != nil {
		return nil, e
	}
	out := make([]Action, 0)
	for _, p := range paths {
		b, l, r := ptr(base, p), ptr(local, p), ptr(remote, p)
		if equal(l, r) {
			continue
		}
		a := Action{Path: p, Before: b, Local: l, Remote: r}
		switch {
		case b != nil && (l == nil || r == nil):
			// One side deleted this common path; distinguish unchanged survivor
			// from a concurrent edit. Both cases are non-destructive previews.
			if l == nil {
				a.From = Local
				a.To = Remote
			} else {
				a.From = Remote
				a.To = Local
			}
			if equal(b, l) || equal(b, r) {
				a.Kind = KindReviewDelete
				a.Reason = "Previously synchronized file is missing on one device. Keep the remaining copy unless removal is explicitly confirmed."
			} else {
				a.Kind = KindDeleteConflict
				a.Reason = "One device removed the file while the other edited it. Preserve the surviving edit for review."
			}
		case equal(b, r):
			a.Kind = KindSend
			a.From = Local
			a.To = Remote
			a.TargetPath = p
			a.Bytes = l.Size
			if r == nil {
				a.Reason = "New on this device."
			} else {
				a.Reason = "Changed only on this device."
			}
		case equal(b, l):
			a.Kind = KindReceive
			a.From = Remote
			a.To = Local
			a.TargetPath = p
			a.Bytes = r.Size
			if l == nil {
				a.Reason = "New on the other device."
			} else {
				a.Reason = "Changed only on the other device."
			}
		default:
			a.Kind = KindConflict
			a.Reason = "Both devices have different content. Keep both files; do not choose a newer timestamp."
		}
		out = append(out, a)
	}
	return out, nil
}

// Common advances only files whose two complete, post-apply scans agree.
// Unresolved entries keep the previous common ancestor. New unmatched entries
// have no ancestor; both absent drops the old one. Never call with partial
// listings, optimistic transport receipts or error-returned scans.
func Common(base, local, remote Snapshot) (Snapshot, error) {
	paths, e := union(base, local, remote)
	if e != nil {
		return nil, e
	}
	out := make(Snapshot)
	for _, p := range paths {
		b, l, r := ptr(base, p), ptr(local, p), ptr(remote, p)
		if equal(l, r) {
			if l != nil {
				out[p] = *l
			}
			continue
		}
		if b != nil {
			out[p] = *b
		}
	}
	if err := Validate(out); err != nil {
		return nil, err
	}
	return out, nil
}
