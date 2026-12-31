package syncplan

import (
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// ValidatePath applies the cross-platform path policy equally to remote and
// local manifests. It rejects, rather than silently cleans, ambiguous paths.
func ValidatePath(p string) error {
	if len(p) == 0 || len(p) > MaxPathBytes || !utf8.ValidString(p) {
		return fmt.Errorf("%w: invalid length or encoding", ErrUnsafePath)
	}
	parts := strings.Split(p, "/")
	if len(parts) > MaxDepth {
		return exceedsIndex(limitDepth)
	}
	for _, part := range parts {
		if len(part) == 0 || len(part) > MaxComponentBytes || part == "." || part == ".." || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
			return fmt.Errorf("%w: component of %q", ErrUnsafePath, p)
		}
		for _, c := range part {
			if unicode.IsControl(c) || unicode.Is(unicode.Cf, c) || c == '\u2028' || c == '\u2029' || c == utf8.RuneError || strings.ContainsRune(`\:*?"<>|`, c) {
				return fmt.Errorf("%w: character in %q", ErrUnsafePath, p)
			}
		}
		base, _, _ := strings.Cut(part, ".")
		base = strings.ToUpper(strings.TrimRight(base, " "))
		switch base {
		case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$", "CLOCK$":
			return fmt.Errorf("%w: reserved device in %q", ErrUnsafePath, p)
		}
		if (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && len([]rune(base)) == 4 {
			r := []rune(base)[3]
			if strings.ContainsRune("0123456789¹²³", r) {
				return fmt.Errorf("%w: reserved device in %q", ErrUnsafePath, p)
			}
		}
		if reservedInternal(part) {
			return fmt.Errorf("%w: internal storage name in %q", ErrUnsafePath, p)
		}
	}
	return nil
}

// OfflineBridge never includes its own staging, conflict metadata or history.
// User documents with these names are not copied; documented visible exclusion.
func reservedInternal(s string) bool {
	s = strings.ToLower(s)
	return s == ".offlinebridge" || strings.HasPrefix(s, ".offlinebridge-") || strings.HasPrefix(s, ".offlinebridge.")
}

func validHash(h string) bool {
	if len(h) != 64 {
		return false
	}
	for _, c := range h {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// fold uses the canonical member of the Unicode simple-fold orbit. Lowercase
// alone misses collisions (e.g. Greek final sigma and Kelvin sign).
func fold(s string) string {
	// Normalise before AND after folding (case mapping may change composition).
	return norm.NFC.String(simpleFold(norm.NFC.String(s)))
}

// PortableNameKey returns a case- and normalization-insensitive comparison
// key for directory entries. Never use it to rewrite a filename or as a path.
func PortableNameKey(name string) string { return fold(name) }

// Keep the v1 on-wire exclusion digest stable for older peers, including paths
// originally sent decomposed. This helper alone must not authorize access.
func simpleFold(s string) string {
	return strings.Map(func(c rune) rune {
		min := c
		for next := unicode.SimpleFold(c); next != c; next = unicode.SimpleFold(next) {
			if next < min {
				min = next
			}
		}
		return min
	}, s)
}

type shapeNode struct {
	name     string
	file     bool
	children map[string]*shapeNode
}

func (n *shapeNode) add(path string) error {
	parts := strings.Split(path, "/")
	for j, part := range parts {
		if n.children == nil {
			n.children = make(map[string]*shapeNode)
		}
		k := fold(part)
		v := n.children[k]
		if v == nil {
			v = &shapeNode{name: part}
			n.children[k] = v
		} else if v.name != part {
			return fmt.Errorf("%w: %q in %q also occurs as %q", ErrCollision, part, path, v.name)
		}
		final := j == len(parts)-1
		if final {
			if len(v.children) > 0 {
				return fmt.Errorf("%w: %q is both a folder and file", ErrCollision, path)
			}
			v.file = true
		} else if v.file {
			return fmt.Errorf("%w: file blocks %q", ErrCollision, path)
		}
		n = v
	}
	return nil
}

func sortedPaths(s Snapshot) []string {
	paths := make([]string, 0, len(s))
	for k := range s {
		paths = append(paths, k)
	}
	sort.Strings(paths)
	return paths
}

func validate(s Snapshot, shape *shapeNode) error {
	if len(s) > MaxFiles {
		return exceedsIndex(limitFiles)
	}
	totalPath := 0
	var size int64
	for _, p := range sortedPaths(s) {
		f := s[p]
		if e := ValidatePath(p); e != nil {
			return e
		}
		if p != f.Path || f.Size < 0 || !validHash(f.SHA256) || f.Size == 0 && f.SHA256 != "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" {
			return fmt.Errorf("%w: invalid metadata for %q", ErrInvalidManifest, p)
		}
		if f.Size > MaxFileSize {
			return exceedsIndex(limitSingleFile)
		}
		if size > MaxTreeSize-f.Size {
			return exceedsIndex(limitTreeBytes)
		}
		size += f.Size
		totalPath += len(p)
		if totalPath > MaxManifestPathBytes {
			return exceedsIndex(limitPathBytes)
		}
		if e := shape.add(p); e != nil {
			return e
		}
	}
	return nil
}

// Validate checks canonical names, hashes, count/size bounds, aliasing and
// file-vs-directory collisions. A nil/missing manifest is not a known empty scan.
func Validate(s Snapshot) error {
	if s == nil {
		return fmt.Errorf("%w: missing snapshot", ErrInvalidManifest)
	}
	return validate(s, &shapeNode{})
}
