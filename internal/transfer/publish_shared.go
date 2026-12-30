package transfer

import (
	"fmt"
	"os"
	"strings"
)

// PublishNoReplace exposes the existing native no-clobber primitive to the
// local folder transaction engine. Callers must hold the verified source and
// approved directory handles. Source must be a known app-generated staging
// or recovery leaf; destination is a normal single portable user filename or
// the matching disposable capability probe. No receipt or peer-supplied path
// can make this function accept "..", a nested component or an arbitrary
// reserved destination. On a no-replace move the source name is consumed.
func PublishNoReplace(stage *os.Root, part string, verified *os.File, parent *os.Root, base string) error {
	if stage == nil || parent == nil || verified == nil {
		return ErrInvalid
	}
	var id, kind string
	for _, prefix := range []string{".offlinebridge-new-", ".offlinebridge-capture-", ".offlinebridge-probe-from-"} {
		if strings.HasPrefix(part, prefix) {
			kind = prefix
			id = strings.TrimPrefix(part, prefix)
			break
		}
	}
	if len(id) != 32 {
		return fmt.Errorf("%w: invalid owned publish source", ErrUnsafe)
	}
	for _, c := range id {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return ErrUnsafe
		}
	}
	if kind == ".offlinebridge-probe-from-" {
		if base != ".offlinebridge-probe-to-"+id {
			return ErrUnsafe
		}
	} else if strings.Contains(base, "/") || ValidatePath(base) != nil {
		return ErrUnsafe
	}
	named, e := stage.Lstat(part)
	if e != nil {
		return e
	}
	held, e := verified.Stat()
	if e != nil {
		return e
	}
	if linkLike(named) || linkLike(held) || !named.Mode().IsRegular() || !held.Mode().IsRegular() || !os.SameFile(named, held) {
		return fmt.Errorf("%w: staged identity changed", ErrUnsafe)
	}
	if e = publishNative(stage, part, verified, parent, base); e != nil {
		return e
	}
	final, e := parent.Lstat(base)
	if e != nil {
		return e
	}
	if linkLike(final) || !final.Mode().IsRegular() || !os.SameFile(held, final) {
		return fmt.Errorf("%w: published identity changed", ErrUnsafe)
	}
	return nil
}

// CaptureNoReplace moves the held live object into a new private capture
// leaf without ever replacing an occupied destination. Linux name-based
// native rename can race a local substitution; moved=true+error means retain
// the actual moved object and frozen prior bytes, never publish incoming data.
func CaptureNoReplace(root *os.Root, leaf string, held *os.File, raw string) (moved bool, err error) {
	if root == nil || held == nil || strings.Contains(leaf, "/") || ValidatePath(leaf) != nil || !strings.HasPrefix(raw, ".offlinebridge-capture-") {
		return false, ErrInvalid
	}
	id := strings.TrimPrefix(raw, ".offlinebridge-capture-")
	if len(id) != 32 {
		return false, ErrUnsafe
	}
	for _, c := range id {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false, ErrUnsafe
		}
	}
	named, e := root.Lstat(leaf)
	if e != nil {
		return false, e
	}
	actual, e := held.Stat()
	if e != nil {
		return false, e
	}
	if linkLike(named) || linkLike(actual) || !named.Mode().IsRegular() || !actual.Mode().IsRegular() || !os.SameFile(named, actual) {
		return false, ErrUnsafe
	}
	moved, e = captureMoveNative(root, leaf, held, raw)
	if e != nil {
		return moved, e
	}
	final, e := root.Lstat(raw)
	if e != nil {
		return moved, e
	}
	if !moved || linkLike(final) || !final.Mode().IsRegular() || !os.SameFile(final, actual) {
		return moved, ErrUnsafe
	}
	return true, nil
}
