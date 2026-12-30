package syncplan

import (
	"errors"
	"fmt"
	"strconv"
)

type indexLimitKind uint8

const (
	limitFiles indexLimitKind = iota + 1
	limitEntries
	limitSingleFile
	limitTreeBytes
	limitPathBytes
	limitDepth
)

type indexLimitError struct{ kind indexLimitKind }

func (e *indexLimitError) Unwrap() error { return ErrLimit }
func grouped(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
func (e *indexLimitError) Error() string {
	var what string
	switch e.kind {
	case limitFiles:
		what = grouped(MaxFiles) + " included files per linked folder"
	case limitEntries:
		what = grouped(MaxTreeEntries) + " enumerated directory entries per linked folder"
	case limitSingleFile:
		what = fmt.Sprintf("%d GiB per included file", MaxFileSize>>30)
	case limitTreeBytes:
		what = fmt.Sprintf("%d TiB of included file content per linked folder", MaxTreeSize>>40)
	case limitPathBytes:
		what = fmt.Sprintf("%d MiB total UTF-8 relative path metadata", MaxManifestPathBytes>>20)
	case limitDepth:
		what = fmt.Sprintf("%d relative path components", MaxDepth)
	default:
		return genericIndexLimitMessage()
	}
	return "Synchronization limit exceeded: " + what + ". Choose a smaller linked folder or use matching exclusions on both devices."
}
func exceedsIndex(kind indexLimitKind) error { return &indexLimitError{kind: kind} }
func genericIndexLimitMessage() string {
	return fmt.Sprintf("Synchronization limit exceeded: up to %s included files, %s directory entries, %d GiB per file, %d TiB total, %d MiB of relative paths and %d path components. Choose a smaller linked folder or use matching exclusions on both devices.", grouped(MaxFiles), grouped(MaxTreeEntries), MaxFileSize>>30, MaxTreeSize>>40, MaxManifestPathBytes>>20, MaxDepth)
}
func IndexLimitMessage(err error) (string, bool) {
	var typed *indexLimitError
	if errors.As(err, &typed) {
		return typed.Error(), true
	}
	if errors.Is(err, ErrLimit) {
		return genericIndexLimitMessage(), true
	}
	return "", false
}
