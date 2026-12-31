package syncplan

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"sort"
	"strings"
)

const MaxExclusions = 128
const MaxExclusionBytes = 32 << 10

var ErrExcluded = errors.New("path excluded by this folder link")
var ErrInvalidExclusions = errors.New("invalid folder exclusions")

type ExclusionSet struct {
	paths  []string
	folded map[string]struct{}
	digest string
}

func NormalizeExclusions(paths []string) ([]string, error) {
	set, e := CompileExclusions(paths)
	if e != nil {
		return nil, e
	}
	return append([]string(nil), set.paths...), nil
}
func CompileExclusions(paths []string) (ExclusionSet, error) {
	if len(paths) > MaxExclusions {
		return ExclusionSet{}, ErrInvalidExclusions
	}
	if len(paths) == 0 {
		return ExclusionSet{}, nil
	}
	byFold := make(map[string]string, len(paths))
	n := 0
	for _, p := range paths {
		n += len(p)
		if n > MaxExclusionBytes || ValidatePath(p) != nil {
			return ExclusionSet{}, ErrInvalidExclusions
		}
		k := simpleFold(p)
		if prev, ok := byFold[k]; !ok || p < prev {
			byFold[k] = p
		}
	}
	keys := make([]string, 0, len(byFold))
	for k := range byFold {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	// The canonical protocol-v1 list/digest must remain identical for every
	// pre-existing configuration. Maintain a separate, stricter comparison index
	// for local authorization across normalization-insensitive filesystems.
	wire := ExclusionSet{folded: make(map[string]struct{}, len(keys))}
	set := ExclusionSet{folded: make(map[string]struct{}, len(keys))}
	h := sha256.New()
	h.Write([]byte("OfflineBridge linked path exclusions v1\x00"))
	var size [4]byte
	for _, k := range keys {
		if wire.excludesFolded(k) {
			continue
		}
		wire.folded[k] = struct{}{}
		set.folded[fold(byFold[k])] = struct{}{}
		set.paths = append(set.paths, byFold[k])
		binary.BigEndian.PutUint32(size[:], uint32(len(k)))
		h.Write(size[:])
		h.Write([]byte(k))
	}
	set.digest = hex.EncodeToString(h.Sum(nil))
	return set, nil
}
func (s ExclusionSet) Digest() string { return s.digest }
func (s ExclusionSet) excludesFolded(p string) bool {
	for {
		if _, ok := s.folded[p]; ok {
			return true
		}
		i := strings.LastIndexByte(p, '/')
		if i < 0 {
			return false
		}
		p = p[:i]
	}
}
func (s ExclusionSet) Excludes(p string) bool { return len(s.folded) != 0 && s.excludesFolded(fold(p)) }
func (s ExclusionSet) CheckPaths(paths ...string) error {
	for _, p := range paths {
		if e := ValidatePath(p); e != nil {
			return e
		}
		if s.Excludes(p) {
			return ErrExcluded
		}
	}
	return nil
}
func (s ExclusionSet) ValidateSnapshot(files Snapshot) error {
	if e := Validate(files); e != nil {
		return e
	}
	for p := range files {
		if s.Excludes(p) {
			return ErrExcluded
		}
	}
	return nil
}
