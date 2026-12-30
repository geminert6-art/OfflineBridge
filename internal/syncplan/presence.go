package syncplan

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"strings"
)

// ExistsBound answers only whether an ordinary file with this exact portable
// spelling is present. No user bytes are opened. Case aliases, links, replaced
// grants and unreadable directories are not interpreted as absence. The
// paired archive separately requires a fresh, complete three-way comparison.
func ExistsBound(ctx context.Context, selected, rootID, rel string) (bool, error) {
	if ctx == nil {
		return false, errors.New("syncplan: nil presence context")
	}
	if e := ctx.Err(); e != nil {
		return false, e
	}
	if e := ValidatePath(rel); e != nil {
		return false, e
	}
	root, e := openSelectedBound(selected, rootID)
	if e != nil {
		return false, e
	}
	handles := []*os.Root{root}
	defer func() {
		for _, h := range handles {
			_ = h.Close()
		}
	}()
	parts := strings.Split(rel, "/")
	verify := func() error {
		again, e := openSelectedBound(selected, rootID)
		if e != nil {
			return e
		}
		defer again.Close()
		before, e := root.Stat(".")
		if e != nil {
			return e
		}
		after, e := again.Stat(".")
		if e != nil {
			return e
		}
		if !os.SameFile(before, after) {
			return ErrGrantReplaced
		}
		for i := 1; i < len(handles); i++ {
			named, e := handles[i-1].Lstat(parts[i-1])
			if e != nil {
				return e
			}
			actual, e := handles[i].Stat(".")
			if e != nil {
				return e
			}
			if !safeDirInfo(named) || !os.SameFile(named, actual) {
				return ErrChanged
			}
		}
		return ctx.Err()
	}
	for i, part := range parts {
		if e = ctx.Err(); e != nil {
			return false, e
		}
		current := handles[len(handles)-1]
		if e = checkCaseContext(ctx, current, part); e != nil {
			return false, e
		}
		st, e := current.Lstat(part)
		if errors.Is(e, fs.ErrNotExist) {
			if e = verify(); e != nil {
				return false, e
			}
			// A vanished or re-created ancestor is never assumed missing.
			if _, e = current.Lstat(part); !errors.Is(e, fs.ErrNotExist) {
				if e == nil {
					e = ErrChanged
				}
				return false, e
			}
			return false, nil
		}
		if e != nil {
			return false, e
		}
		if i == len(parts)-1 {
			if !safeFileInfo(st) {
				return false, ErrSpecialFile
			}
			if e = verify(); e != nil {
				return false, e
			}
			final, e := current.Lstat(part)
			if e != nil {
				return false, e
			}
			if !safeFileInfo(final) || !os.SameFile(st, final) {
				return false, ErrChanged
			}
			return true, nil
		}
		next, e := openSub(current, part, st)
		if e != nil {
			return false, e
		}
		handles = append(handles, next)
	}
	return false, ErrUnsafePath
}
