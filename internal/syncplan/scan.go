package syncplan

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Progress is delivered locally, at file boundaries and during long hashes.
// Bytes are bytes hashed in this scan, not bytes transferred.
type Progress struct {
	Path  string
	Files int
	Bytes int64
}
type ScanOptions struct {
	Progress   func(Progress)
	Exclusions ExclusionSet
}

func Scan(root string) (Snapshot, error) { return ScanContext(context.Background(), root) }
func ScanContext(ctx context.Context, root string) (Snapshot, error) {
	return ScanWithOptions(ctx, root, ScanOptions{})
}

type scanner struct {
	ctx                       context.Context
	options                   ScanOptions
	out                       Snapshot
	shape                     shapeNode
	entries, pathBytes, files int
	observe                   func(parent *os.Root, dir *os.File, name, path string, st fs.FileInfo) error
	declared, read            int64
	buf                       []byte
}

func safeDirInfo(st fs.FileInfo) bool {
	return st != nil && st.IsDir() && st.Mode()&fs.ModeType == fs.ModeDir && !isReparse(st)
}
func safeFileInfo(st fs.FileInfo) bool { return st != nil && st.Mode().IsRegular() && !isReparse(st) }

// openSelected anchors once to the real selected directory, not a string
// concatenation later. An explicitly selected root may have OS-managed parents
// (Android /data/data can be an alias); the selected entry itself cannot be a
// link/reparse point. Compare identity before/after acquisition.
func openSelected(path string) (*os.Root, error) {
	if path == "" {
		return nil, fmt.Errorf("%w: no directory selected", ErrUnsafePath)
	}
	abs, e := filepath.Abs(path)
	if e != nil {
		return nil, e
	}
	before, e := os.Lstat(abs)
	if e != nil {
		return nil, e
	}
	if !safeDirInfo(before) {
		return nil, fmt.Errorf("%w: selected root is not a real directory", ErrSpecialFile)
	}
	r, e := os.OpenRoot(abs)
	if e != nil {
		return nil, e
	}
	actual, e := r.Stat(".")
	if e != nil {
		r.Close()
		return nil, e
	}
	after, e := os.Lstat(abs)
	if e != nil {
		r.Close()
		return nil, e
	}
	if !safeDirInfo(actual) || !safeDirInfo(after) || !os.SameFile(before, actual) || !os.SameFile(actual, after) {
		r.Close()
		return nil, fmt.Errorf("%w: selected root changed", ErrChanged)
	}
	return r, nil
}

// openSub pins each directory independently; only ever pass a single,
// validated component. No bytes are read through any changed entry. OpenRoot
// constrains traversal even if a malicious local process swaps a name mid-scan.
func openSub(parent *os.Root, name string, before fs.FileInfo) (*os.Root, error) {
	if !safeDirInfo(before) {
		return nil, fmt.Errorf("%w: %q", ErrSpecialFile, name)
	}
	child, e := parent.OpenRoot(name)
	if e != nil {
		return nil, e
	}
	actual, e := child.Stat(".")
	if e != nil {
		child.Close()
		return nil, e
	}
	after, e := parent.Lstat(name)
	if e != nil {
		child.Close()
		return nil, e
	}
	if !safeDirInfo(actual) || !safeDirInfo(after) || !os.SameFile(before, actual) || !os.SameFile(actual, after) {
		child.Close()
		return nil, fmt.Errorf("%w: directory %q", ErrChanged, name)
	}
	return child, nil
}

func openRegular(parent *os.Root, dirFile *os.File, name string, before fs.FileInfo) (*os.File, error) {
	if !safeFileInfo(before) {
		return nil, fmt.Errorf("%w: %q", ErrSpecialFile, name)
	}
	f, e := openLeaf(parent, dirFile, name)
	if e != nil {
		return nil, e
	}
	actual, e := f.Stat()
	if e != nil {
		f.Close()
		return nil, e
	}
	after, e := parent.Lstat(name)
	if e != nil {
		f.Close()
		return nil, e
	}
	if !safeFileInfo(actual) || !safeFileInfo(after) || !os.SameFile(before, actual) || !os.SameFile(actual, after) {
		f.Close()
		return nil, fmt.Errorf("%w: file %q", ErrChanged, name)
	}
	return f, nil
}

// OpenCurrent opens a path inside a selected directory without trusting a UI
// path or blindly following a symlink. It compares the current length, not the
// content digest: the receiver must always verify SHA-256 before publication.
// Returns an open descriptor (not a path), owned by the caller.
func OpenCurrent(selected string, want File) (*os.File, error) {
	return OpenCurrentBound(selected, "", want)
}

// OpenCurrentBound checks a stored directory grant against the exact pinned root used for traversal.
func OpenCurrentBound(selected, rootID string, want File) (*os.File, error) {
	if e := Validate(Snapshot{want.Path: want}); e != nil {
		return nil, e
	}
	root, e := openSelectedBound(selected, rootID)
	if e != nil {
		return nil, e
	}
	defer func() { _ = root.Close() }()
	parts := strings.Split(want.Path, "/")
	for _, name := range parts[:len(parts)-1] {
		st, e := root.Lstat(name)
		if e != nil {
			return nil, e
		}
		if e = checkCase(root, name); e != nil {
			return nil, e
		}
		child, e := openSub(root, name, st)
		if e != nil {
			return nil, e
		}
		_ = root.Close()
		root = child
	}
	name := parts[len(parts)-1]
	st, e := root.Lstat(name)
	if e != nil {
		return nil, e
	}
	if e = checkCase(root, name); e != nil {
		return nil, e
	}
	if st.Size() != want.Size {
		return nil, fmt.Errorf("%w: size of %q", ErrChanged, want.Path)
	}
	df, e := root.Open(".")
	if e != nil {
		return nil, e
	}
	defer df.Close()
	f, e := openRegular(root, df, name, st)
	if e != nil {
		return nil, e
	}
	ac, e := f.Stat()
	if e != nil {
		f.Close()
		return nil, e
	}
	if ac.Size() != want.Size {
		f.Close()
		return nil, fmt.Errorf("%w: size of %q", ErrChanged, want.Path)
	}
	if e = checkCase(root, name); e != nil {
		f.Close()
		return nil, e
	}
	return f, nil
}

// ConfirmCurrentBound verifies that privately staged source bytes still
// refer to the originally named ordinary file under the selected grant.
func ConfirmCurrentBound(selected, rootID string, want File, opened *os.File) error {
	if opened == nil {
		return ErrPrecondition
	}
	actual, e := opened.Stat()
	if e != nil {
		return e
	}
	current, e := OpenCurrentBound(selected, rootID, want)
	if e != nil {
		return e
	}
	defer current.Close()
	named, e := current.Stat()
	if e != nil {
		return e
	}
	if !sameVersion(actual, named) || !safeFileInfo(named) {
		return ErrChanged
	}
	return nil
}

// ScanWithOptions hashes one complete, selected tree. On cancellation,
// unreadable entry, mutation, ambiguous path, link or any limit it returns nil
// plus an error: partial results must never produce delete actions.
// Empty directories aren't data in this file-granular protocol.
func ScanWithOptions(ctx context.Context, path string, opts ScanOptions) (Snapshot, error) {
	return ScanBound(ctx, path, "", opts)
}

// ScanBound anchors the scanned handle to the expected persisted directory grant.
func ScanBound(ctx context.Context, path, rootID string, opts ScanOptions) (Snapshot, error) {
	if ctx == nil {
		return nil, errors.New("syncplan: nil scan context")
	}
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	root, e := openSelectedBound(path, rootID)
	if e != nil {
		return nil, e
	}
	defer root.Close()
	s := scanner{ctx: ctx, options: opts, out: make(Snapshot), buf: make([]byte, 128<<10)}
	if e = s.dir(root, ""); e != nil {
		return nil, e
	}
	if e = ctx.Err(); e != nil {
		return nil, e
	}
	if e = confirmSelected(path, rootID, root); e != nil {
		return nil, e
	}
	return s.out, nil
}

func (s *scanner) dir(r *os.Root, prefix string) error {
	if e := s.ctx.Err(); e != nil {
		return e
	}
	f, e := r.Open(".")
	if e != nil {
		return e
	}
	defer f.Close()
	before, e := f.Stat()
	if e != nil {
		return e
	}
	for {
		if e = s.ctx.Err(); e != nil {
			return e
		}
		entries, readErr := f.ReadDir(128)
		for _, de := range entries {
			s.entries++
			if s.entries > MaxTreeEntries {
				return exceedsIndex(limitEntries)
			}
			name := de.Name()
			// Internal state/temporary files are neither sent nor interpreted
			// as user data, on either device.
			if reservedInternal(name) {
				continue
			}
			p := name
			if prefix != "" {
				p = prefix + "/" + name
			}
			// Excluded actual names are pruned before Lstat or body reads.
			if s.options.Exclusions.Excludes(p) {
				continue
			}
			if e = ValidatePath(p); e != nil {
				return e
			}
			st, e := r.Lstat(name)
			if e != nil {
				return e
			}
			switch {
			case safeDirInfo(st):
				child, e := openSub(r, name, st)
				if e != nil {
					return e
				}
				e = s.dir(child, p)
				ce := child.Close()
				if e != nil {
					return e
				}
				if ce != nil {
					return ce
				}
				after, e := r.Lstat(name)
				if e != nil {
					return e
				}
				if !safeDirInfo(after) || !os.SameFile(st, after) || !st.ModTime().Equal(after.ModTime()) {
					return fmt.Errorf("%w: %q", ErrChanged, p)
				}
				if s.observe != nil {
					if e = s.observe(r, f, name, p, after); e != nil {
						return e
					}
				}
			case safeFileInfo(st):
				if s.files >= MaxFiles {
					return exceedsIndex(limitFiles)
				}
				if st.Size() < 0 {
					return ErrChanged
				}
				if st.Size() > MaxFileSize {
					return exceedsIndex(limitSingleFile)
				}
				if s.declared > MaxTreeSize-st.Size() {
					return exceedsIndex(limitTreeBytes)
				}
				s.pathBytes += len(p)
				if s.pathBytes > MaxManifestPathBytes {
					return exceedsIndex(limitPathBytes)
				}
				if e = s.shape.add(p); e != nil {
					return e
				}
				s.declared += st.Size()
				s.files++
				if s.observe != nil {
					if e = s.observe(r, f, name, p, st); e != nil {
						return e
					}
				} else if e = s.hashFile(r, f, name, p, st); e != nil {
					return e
				}
			default:
				return fmt.Errorf("%w: %q; move this entry out of the selected tree and preview again", ErrSpecialFile, p)
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return readErr
		}
	}
	after, e := f.Stat()
	if e != nil {
		return e
	}
	if !sameVersion(before, after) {
		return fmt.Errorf("%w: directory %q", ErrChanged, prefix)
	}
	return nil
}

func confirmSelected(path, rootID string, root *os.Root) error {
	again, e := openSelectedBound(path, rootID)
	if e != nil {
		return e
	}
	defer again.Close()
	a, e := root.Stat(".")
	if e != nil {
		return e
	}
	b, e := again.Stat(".")
	if e != nil {
		return e
	}
	if !os.SameFile(a, b) {
		return ErrGrantReplaced
	}
	return nil
}

func sameVersion(a, b fs.FileInfo) bool {
	return os.SameFile(a, b) && a.Size() == b.Size() && a.Mode() == b.Mode() && a.ModTime().Equal(b.ModTime())
}

func (s *scanner) hashFile(parent *os.Root, dirFile *os.File, name, path string, before fs.FileInfo) error {
	f, e := openRegular(parent, dirFile, name, before)
	if e != nil {
		return e
	}
	defer f.Close()
	h := sha256.New()
	var read int64
	lastNotify := int64(-1)
	for {
		if e = s.ctx.Err(); e != nil {
			return e
		}
		if cb := s.options.Progress; cb != nil && (lastNotify < 0 || read-lastNotify >= 4<<20) {
			cb(Progress{path, len(s.out), s.read})
			lastNotify = read
		}
		if e = s.ctx.Err(); e != nil {
			return e
		}
		// Bound a growing source: at most the declared size plus one byte
		// can be read before the scan fails.
		nWant := int64(len(s.buf))
		if remain := before.Size() - read + 1; remain < nWant {
			nWant = remain
		}
		n, er := f.Read(s.buf[:int(nWant)])
		if n > 0 {
			read += int64(n)
			s.read += int64(n)
			if read > before.Size() {
				return fmt.Errorf("%w: %q grew", ErrChanged, path)
			}
			_, _ = h.Write(s.buf[:n])
		}
		if errors.Is(er, io.EOF) {
			break
		}
		if er != nil {
			return er
		}
		if n == 0 {
			return io.ErrNoProgress
		}
	}
	after, e := f.Stat()
	if e != nil {
		return e
	}
	named, e := parent.Lstat(name)
	if e != nil {
		return e
	}
	if read != before.Size() || !sameVersion(before, after) || !sameVersion(after, named) || !safeFileInfo(named) {
		return fmt.Errorf("%w: %q", ErrChanged, path)
	}
	s.out[path] = File{Path: path, Size: read, SHA256: hex.EncodeToString(h.Sum(nil))}
	if cb := s.options.Progress; cb != nil {
		cb(Progress{path, len(s.out), s.read})
	}
	return nil
}

// CurrentBound hashes one authorized file and returns nil for a genuinely
// absent path. A link, unreadable parent or changed file is an error, never
// interpreted as deletion. Used to verify per-file application receipts.
func CurrentBound(ctx context.Context, selected, rootID, relative string) (*File, error) {
	if ctx == nil {
		return nil, errors.New("syncplan: nil inspection context")
	}
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	r, leaf, e := openParentBound(selected, relative, false, rootID)
	if errors.Is(e, ErrGrantReplaced) {
		return nil, e
	}
	if errors.Is(e, fs.ErrNotExist) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	defer r.Close()
	if e = checkCaseContext(ctx, r, leaf); e != nil {
		return nil, e
	}
	st, e := r.Lstat(leaf)
	if errors.Is(e, fs.ErrNotExist) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	if !safeFileInfo(st) {
		return nil, ErrSpecialFile
	}
	if st.Size() < 0 {
		return nil, ErrChanged
	}
	if st.Size() > MaxFileSize {
		return nil, exceedsIndex(limitSingleFile)
	}
	d, e := r.Open(".")
	if e != nil {
		return nil, e
	}
	defer d.Close()
	s := scanner{ctx: ctx, out: Snapshot{}, buf: make([]byte, 128<<10)}
	if e = s.hashFile(r, d, leaf, relative, st); e != nil {
		return nil, e
	}
	if e = confirmParentBound(selected, rootID, relative, r); e != nil {
		return nil, e
	}
	if e = checkCaseContext(ctx, r, leaf); e != nil {
		return nil, e
	}
	named, e := r.Lstat(leaf)
	if e != nil || !sameVersion(st, named) {
		return nil, ErrChanged
	}
	f := s.out[relative]
	return &f, nil
}
