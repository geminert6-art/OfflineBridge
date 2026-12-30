package syncplan

import (
	"fmt"
	"path"
	"strings"
	"unicode/utf8"
)

// ConflictIndex computes conflict destinations against complete, validated
// snapshots. Construct once for a batch; Reserve calls can add the decisions
// made so far without revalidating a 16,384-file tree for every incoming file.
type ConflictIndex struct {
	shape    *shapeNode
	occupied map[string]struct{}
	identity map[string]File
}

// NewConflictIndex reserves every original path (including implicit folders).
// If the same exact path is represented by multiple snapshots, the last
// snapshot provides the comparison identity. Incoming original names should
// precede the verified local snapshot when building a reviewed batch.
func NewConflictIndex(snapshots ...Snapshot) (*ConflictIndex, error) {
	i := &ConflictIndex{shape: &shapeNode{}, occupied: map[string]struct{}{}, identity: map[string]File{}}
	for _, s := range snapshots {
		if s == nil {
			return nil, ErrInvalidManifest
		}
		if e := validate(s, i.shape); e != nil {
			return nil, e
		}
		for _, f := range s {
			i.record(f)
		}
	}
	return i, nil
}
func (i *ConflictIndex) record(f File) {
	i.identity[fold(f.Path)] = f
	for cur := f.Path; cur != "."; cur = path.Dir(cur) {
		i.occupied[fold(cur)] = struct{}{}
	}
}

// Reserve records one previously derived new target. This is only in-memory
// planning; ApplyCopy still enforces OS-level no-replace when publishing it.
func (i *ConflictIndex) Reserve(f File) error {
	if i == nil || i.shape == nil {
		return ErrInvalidManifest
	}
	if e := Validate(snapOne(f)); e != nil {
		return e
	}
	if e := i.shape.add(f.Path); e != nil {
		return e
	}
	i.record(f)
	return nil
}

// SuggestConflictPath proposes an unused portable sibling for an explicit
// keep-both action. No untrusted device name becomes part of a path.
func SuggestConflictPath(original string, alternate File, occupied ...Snapshot) (string, error) {
	i, e := NewConflictIndex(occupied...)
	if e != nil {
		return "", e
	}
	p, _, e := i.Target(original, alternate, false)
	return p, e
}

// KeepBothTarget returns a previously preserved equal-content conflict copy
// when possible, or a currently unused path. Neither file is changed.
func KeepBothTarget(original string, alternate File, occupied ...Snapshot) (string, bool, error) {
	i, e := NewConflictIndex(occupied...)
	if e != nil {
		return "", false, e
	}
	return i.Target(original, alternate, true)
}

// Target suggests a no-clobber name without reserving it. If reuse is true,
// the bool is true only when the known identity matches the alternate bytes.
func (i *ConflictIndex) Target(original string, alternate File, reuse bool) (string, bool, error) {
	return i.TargetFiltered(original, alternate, reuse, ExclusionSet{})
}
func (i *ConflictIndex) TargetFiltered(original string, alternate File, reuse bool, filter ExclusionSet) (string, bool, error) {
	if i == nil || i.shape == nil || alternate.Path != original {
		return "", false, ErrInvalidManifest
	}
	if e := Validate(snapOne(alternate)); e != nil {
		return "", false, e
	}
	prefix, leaf := path.Split(original)
	ext := path.Ext(leaf)
	if ext == leaf || len(ext) > 24 {
		ext = ""
	}
	stem := strings.TrimSuffix(leaf, ext)
	for n := 1; n <= 999; n++ {
		suffix := fmt.Sprintf(" (other %s)", alternate.SHA256[:8])
		if n > 1 {
			suffix = fmt.Sprintf(" (other %s-%d)", alternate.SHA256[:8], n)
		}
		room := min(MaxComponentBytes, MaxPathBytes-len(prefix)) - len(ext) - len(suffix)
		if room < 1 {
			return "", false, fmt.Errorf("%w: cannot fit safe conflict name", ErrLimit)
		}
		part := stem
		if len(part) > room {
			part = part[:room]
			for !utf8.ValidString(part) {
				part = part[:len(part)-1]
			}
		}
		part = strings.TrimRight(part, " .")
		if part == "" {
			part = "v"
		}
		candidate := prefix + part + suffix + ext
		if e := ValidatePath(candidate); e != nil {
			return "", false, e
		}
		if filter.Excludes(candidate) {
			continue
		}
		key := fold(candidate)
		if prior, ok := i.identity[key]; ok && reuse && prior.SHA256 == alternate.SHA256 && prior.Size == alternate.Size {
			return prior.Path, true, nil
		}
		if _, exists := i.occupied[key]; !exists {
			return candidate, false, nil
		}
	}
	return "", false, fmt.Errorf("%w: too many existing conflict copies", ErrLimit)
}
