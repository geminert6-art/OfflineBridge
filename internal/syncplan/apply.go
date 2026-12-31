package syncplan

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"offlinebridge/internal/transfer"
)

var (
	ErrPrecondition = errors.New("sync destination changed since review; preview again")
	ErrIntegrity    = errors.New("staged content does not match approved size and SHA-256")
	ErrPublish      = errors.New("filesystem cannot safely publish without overwriting")
	ErrRecovery     = errors.New("previous version was retained; review recovery history")
)

// ApplyResult is local evidence of a reviewed copy. If an error occurs after
// capture, VersionID still identifies the retained file/journal.
type ApplyResult struct {
	Path      string `json:"path"`
	VersionID string `json:"versionId,omitempty"`
	Replaced  bool   `json:"replaced"`
}

type Version struct {
	ID        string    `json:"id"`
	Path      string    `json:"path"`
	CreatedAt time.Time `json:"createdAt"`
	Previous  File      `json:"previous"`
	Incoming  File      `json:"incoming,omitzero"`
	Operation string    `json:"operation,omitempty"`
	// Captured says there is a regular backed-up object of the expected
	// length. Its full hash is checked during restoration.
	Captured    bool  `json:"captured"`
	Committed   bool  `json:"committed"`
	Recovered   bool  `json:"recovered"`
	StoredBytes int64 `json:"storedBytes"`
}
type versionRecord struct {
	Format         int       `json:"format"`
	ID             string    `json:"id"`
	Path           string    `json:"path"`
	CreatedAt      time.Time `json:"createdAt"`
	Previous       File      `json:"previous"`
	Incoming       File      `json:"incoming,omitzero"`
	Operation      string    `json:"operation,omitempty"`
	SourceIdentity string    `json:"sourceIdentity,omitempty"`
	FrozenIdentity string    `json:"frozenIdentity,omitempty"`
}

var applyStripes [64]sync.Mutex

func targetLock(root, path string) *sync.Mutex {
	abs, _ := filepath.Abs(root)
	h := fnv.New32a()
	_, _ = io.WriteString(h, fold(abs+"\x00"+path))
	return &applyStripes[h.Sum32()%uint32(len(applyStripes))]
}
func newID() (string, error) {
	var b [16]byte
	if _, e := rand.Read(b[:]); e != nil {
		return "", e
	}
	return hex.EncodeToString(b[:]), nil
}
func validID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'f' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}
func stagedName(id string) string    { return ".offlinebridge-new-" + id }
func oldName(id string) string       { return ".offlinebridge-old-" + id }
func capturedName(id string) string  { return ".offlinebridge-capture-" + id }
func recoveredName(id string) string { return ".offlinebridge-recovered-" + id }
func committedName(id string) string { return ".offlinebridge-complete-" + id }
func journalName(id string) string   { return ".offlinebridge-receipt-" + id + ".json" }

func openParent(selected, rel string, create bool) (*os.Root, string, error) {
	return openParentBound(selected, rel, create, "")
}
func openParentBound(selected, rel string, create bool, rootID string) (*os.Root, string, error) {
	if e := ValidatePath(rel); e != nil {
		return nil, "", e
	}
	r, e := openSelectedBound(selected, rootID)
	if e != nil {
		return nil, "", e
	}
	parts := strings.Split(rel, "/")
	for _, name := range parts[:len(parts)-1] {
		if e = checkCase(r, name); e != nil {
			r.Close()
			return nil, "", e
		}
		st, e := r.Lstat(name)
		if create && errors.Is(e, fs.ErrNotExist) {
			if e = checkCase(r, name); e != nil {
				r.Close()
				return nil, "", e
			}
			if e = r.Mkdir(name, 0700); e != nil && !errors.Is(e, fs.ErrExist) {
				r.Close()
				return nil, "", e
			}
			st, e = r.Lstat(name)
		}
		if e != nil {
			r.Close()
			return nil, "", e
		}
		if e = checkCase(r, name); e != nil {
			r.Close()
			return nil, "", e
		}
		ch, e := openSub(r, name, st)
		r.Close()
		if e != nil {
			return nil, "", e
		}
		r = ch
	}
	return r, parts[len(parts)-1], nil
}

// Check single-component aliases before a write even on case-sensitive media.
// The final publication also uses an OS no-clobber operation: a colliding
// re-created exact name is never overwritten.
func checkCase(parent *os.Root, name string) error {
	return checkCaseContext(context.Background(), parent, name)
}
func checkCaseContext(ctx context.Context, parent *os.Root, name string) error {
	d, e := parent.Open(".")
	if e != nil {
		return e
	}
	defer d.Close()
	count := 0
	key := fold(name)
	exact := false
	for {
		if e = ctx.Err(); e != nil {
			return e
		}
		ent, er := d.ReadDir(128)
		for _, de := range ent {
			count++
			if count > MaxTreeEntries {
				return fmt.Errorf("%w: too many sibling entries", ErrLimit)
			}
			got := de.Name()
			if got == name {
				exact = true
			} else if fold(got) == key {
				return fmt.Errorf("%w: %q / %q", ErrCollision, name, got)
			}
		}
		if errors.Is(er, io.EOF) {
			if exact {
				return nil
			}
			if _, er := parent.Lstat(name); er == nil {
				return fmt.Errorf("%w: alternate spelling %q", ErrCollision, name)
			} else if !errors.Is(er, fs.ErrNotExist) {
				return er
			}
			return nil
		}
		if er != nil {
			return er
		}
	}
}

func copyContent(ctx context.Context, dst io.Writer, src io.Reader, want File) error {
	if src == nil {
		return fmt.Errorf("%w: no staged input", ErrIntegrity)
	}
	if e := ctx.Err(); e != nil {
		return e
	}
	h := sha256.New()
	w := io.MultiWriter(dst, h)
	buf := make([]byte, 128<<10)
	var n int64
	for {
		if e := ctx.Err(); e != nil {
			return e
		}
		max := int64(len(buf))
		if remain := want.Size - n + 1; remain < max {
			max = remain
		}
		got, er := src.Read(buf[:int(max)])
		if got < 0 || int64(got) > max {
			return fmt.Errorf("%w: invalid input reader", ErrIntegrity)
		}
		if got > 0 {
			n += int64(got)
			if n > want.Size {
				return fmt.Errorf("%w: input exceeds %d bytes", ErrIntegrity, want.Size)
			}
			if _, e := w.Write(buf[:got]); e != nil {
				return e
			}
		}
		if errors.Is(er, io.EOF) {
			break
		}
		if er != nil {
			return er
		}
		if got == 0 {
			return io.ErrNoProgress
		}
	}
	if n != want.Size || hex.EncodeToString(h.Sum(nil)) != want.SHA256 {
		return fmt.Errorf("%w: byte count or digest", ErrIntegrity)
	}
	return nil
}
func openSafeNamed(r *os.Root, name string) (*os.File, error) {
	st, e := r.Lstat(name)
	if e != nil {
		return nil, e
	}
	d, e := r.Open(".")
	if e != nil {
		return nil, e
	}
	defer d.Close()
	return openRegular(r, d, name, st)
}
func checkNamed(ctx context.Context, r *os.Root, name string, want File) error {
	f, e := openSafeNamed(r, name)
	if e != nil {
		return e
	}
	defer f.Close()
	pr, e := f.Stat()
	if e != nil {
		return e
	}
	if pr.Size() != want.Size {
		return ErrPrecondition
	}
	if e = copyContent(ctx, io.Discard, f, want); e != nil {
		if errors.Is(e, ErrIntegrity) {
			return ErrPrecondition
		}
		return e
	}
	post, e := f.Stat()
	if e != nil {
		return e
	}
	named, e := r.Lstat(name)
	if e != nil {
		return e
	}
	if !safeFileInfo(named) || !sameVersion(pr, post) || !sameVersion(post, named) {
		return ErrPrecondition
	}
	return nil
}

// createPinnedExclusive returns the exact open, synced object that received
// the verified incoming bytes; a later publication need not reopen an
// ambient path. The caller owns the handle and name on success.
func createPinnedExclusive(r *os.Root, name string, write func(*os.File) error) (*os.File, error) {
	f, e := r.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return nil, e
	}
	if e = write(f); e == nil {
		e = f.Sync()
	}
	if e == nil {
		e = sameNamedObject(r, name, f)
	}
	if e != nil {
		_ = removeNamedObject(r, name, f)
		_ = f.Close()
		return nil, e
	}
	return f, nil
}
func sameNamedObject(r *os.Root, name string, f *os.File) error {
	actual, e := f.Stat()
	if e != nil {
		return e
	}
	named, e := r.Lstat(name)
	if e != nil {
		return e
	}
	if !safeFileInfo(actual) || !safeFileInfo(named) || !os.SameFile(actual, named) {
		return ErrChanged
	}
	return nil
}
func removeNamedObject(r *os.Root, name string, f *os.File) error {
	if e := sameNamedObject(r, name, f); e != nil {
		if errors.Is(e, fs.ErrNotExist) {
			return nil
		}
		return e
	}
	return r.Remove(name)
}
func createExclusive(r *os.Root, name string, write func(*os.File) error) error {
	f, e := createPinnedExclusive(r, name, write)
	if e != nil {
		return e
	}
	return f.Close()
}
func flushParent(r *os.Root) error {
	f, e := r.Open(".")
	if e != nil {
		return e
	}
	defer f.Close()
	return syncDirHandle(f)
}

// publishObject is local-only. The test-only parameter in applyCopyWithPublisher
// exercises filesystems that consume the stage name, without exposing an
// environment variable or remote flag that can weaken production choices.
type publishObject func(stage *os.Root, part string, source *os.File, parent *os.Root, leaf string) error

// Use an owned disposable input for the startup probe: native no-replace
// rename may consume the staging name when the volume lacks hardlinks.
func preflightWith(r *os.Root, id string, fn publishObject) error {
	from := ".offlinebridge-probe-from-" + id
	to := ".offlinebridge-probe-to-" + id
	f, e := createPinnedExclusive(r, from, func(*os.File) error { return nil })
	if e != nil {
		return e
	}
	defer f.Close()
	defer removeNamedObject(r, from, f)
	if e = publishPinned(r, from, to, f, fn); e != nil {
		return e
	}
	return removeNamedObject(r, to, f)
}
func preflightPublish(r *os.Root, id string) error { return preflightWith(r, id, nativePublish) }
func publishPinned(r *os.Root, name, destination string, f *os.File, fn publishObject) error {
	if e := sameNamedObject(r, name, f); e != nil {
		return e
	}
	if e := fn(r, name, f, r, destination); e != nil {
		if errors.Is(e, fs.ErrExist) {
			return fmt.Errorf("%w: %q appeared", ErrPrecondition, destination)
		}
		return fmt.Errorf("%w: %w", ErrPublish, e)
	}
	// Never delete an unexpectedly substituted destination. Its ordinary
	// name belongs to whoever concurrently supplied it, not to this receipt.
	if e := sameNamedObject(r, destination, f); e != nil {
		return fmt.Errorf("%w: published identity could not be confirmed: %w", ErrPublish, e)
	}
	return nil
}
func publishNamed(r *os.Root, from, to string, fn publishObject) error {
	f, e := openSafeNamed(r, from)
	if e != nil {
		return e
	}
	defer f.Close()
	return publishPinned(r, from, to, f, fn)
}

// The same held-handle primitive as file transfers. Native no-replace moves
// are needed on Android/FAT-like volumes where making a hard link is denied.
func nativePublish(stage *os.Root, name string, f *os.File, parent *os.Root, leaf string) error {
	return transfer.PublishNoReplace(stage, name, f, parent, leaf)
}

// ApplyCopy installs one explicitly reviewed new or changed file. expected=nil
// means "absent", never "ignore current content". Incoming bytes are copied to
// same-directory exclusive staging and independently hash-verified before any
// previous content is moved. Existing content is captured as an actual object
// in a reserved private name; it is kept after success for local restoration.
// No remote API should invoke this without scoped, local approval.
func ApplyCopy(ctx context.Context, selectedRoot string, expected *File, incoming File, verifiedStaged io.Reader) (ApplyResult, error) {
	return applyCopy(ctx, selectedRoot, expected, incoming, verifiedStaged, nil)
}

// phase is an in-package observer used for deterministic process-death and
// mutation tests; no remote/client input can select it.
func applyCopy(ctx context.Context, selected string, expected *File, incoming File, input io.Reader, phase func(string)) (res ApplyResult, err error) {
	return applyCopyBound(ctx, selected, "", expected, incoming, input, phase, nil)
}

// ApplyCopyBound enforces a persisted selected-directory identity on the exact handle used for mutation.
func ApplyCopyBound(ctx context.Context, selected, rootID string, expected *File, incoming File, input io.Reader) (ApplyResult, error) {
	return applyCopyBound(ctx, selected, rootID, expected, incoming, input, nil, nil)
}

// ApplyCopyGuarded is the permission-checked variant used for optional
// unattended sync. A bounded, purely local guard can reject an expired or
// invalidated session even when it expired during a long stage or old-version
// freeze. It runs before capture and again immediately before publication.
func ApplyCopyGuarded(ctx context.Context, selected, rootID string, expected *File, incoming File, input io.Reader, authorize func() error) (ApplyResult, error) {
	if authorize == nil {
		return ApplyResult{}, errors.New("missing local permission guard")
	}
	return applyCopyBound(ctx, selected, rootID, expected, incoming, input, nil, authorize)
}

// PublicationFence binds the actual native effect to the current local
// lineage/consent. The caller returns a release function holding only its
// short commit guard. It must not perform network I/O or retain the guard
// during the file copy, checksum, version freeze or post-publication hash.
type PublicationFence func() (release func(), err error)

func withFileEffect(ctx context.Context, check func() error, gate PublicationFence, phase func(string), name string, op func() error) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	if check != nil {
		if e := check(); e != nil {
			return e
		}
	}
	if gate != nil {
		release, e := gate()
		if e != nil {
			return e
		}
		if release == nil {
			return errors.New("invalid file permission fence")
		}
		defer release()
	}
	if e := ctx.Err(); e != nil {
		return e
	}
	if phase != nil {
		phase(name)
	}
	return op()
}

func ApplyCopyFenced(ctx context.Context, selected, rootID string, expected *File, incoming File, input io.Reader, authorize func() error, gate PublicationFence) (ApplyResult, error) {
	if authorize == nil || gate == nil {
		return ApplyResult{}, errors.New("missing local publication fence")
	}
	return applyCopyWithPublisher(ctx, selected, rootID, expected, incoming, input, nil, authorize, nativePublish, gate)
}
func applyCopyBound(ctx context.Context, selected, rootID string, expected *File, incoming File, input io.Reader, phase func(string), authorize func() error) (res ApplyResult, err error) {
	return applyCopyWithPublisher(ctx, selected, rootID, expected, incoming, input, phase, authorize, nativePublish)
}
func applyCopyWithPublisher(ctx context.Context, selected, rootID string, expected *File, incoming File, input io.Reader, phase func(string), authorize func() error, pub publishObject, gates ...PublicationFence) (res ApplyResult, err error) {
	var gate PublicationFence
	if len(gates) > 1 {
		return res, errors.New("unexpected transaction fence")
	}
	if len(gates) == 1 {
		gate = gates[0]
	}
	res.Path = incoming.Path
	if ctx == nil {
		return res, errors.New("syncplan: nil apply context")
	}
	allow := func() error {
		if e := ctx.Err(); e != nil {
			return e
		}
		if authorize != nil {
			return authorize()
		}
		return nil
	}
	if e := allow(); e != nil {
		return res, e
	}
	if e := Validate(snapOne(incoming)); e != nil {
		return res, e
	}
	var previous File
	if expected != nil {
		previous = *expected
		if previous.Path != incoming.Path {
			return res, ErrPrecondition
		}
		if e := Validate(snapOne(previous)); e != nil {
			return res, e
		}
	}
	if e := ctx.Err(); e != nil {
		return res, e
	}
	r, leaf, e := openParentBound(selected, incoming.Path, expected == nil, rootID)
	if e != nil {
		return res, e
	}
	defer r.Close()
	required := incoming.Size
	if expected != nil {
		required += previous.Size
	}
	if e = checkSpace(r, required); e != nil {
		return res, e
	}
	// Stage before taking the per-target commit lock; independent chunks and
	// path previews need not block while large unrelated inputs are streamed.
	id, e := newID()
	if e != nil {
		return res, e
	}
	stage := stagedName(id)
	old := oldName(id)
	jname := journalName(id)
	staged, e := createPinnedExclusive(r, stage, func(f *os.File) error { return copyContent(ctx, f, input, incoming) })
	if e != nil {
		return res, e
	}
	defer staged.Close()
	defer removeNamedObject(r, stage, staged)
	lock := targetLock(selected, incoming.Path)
	lock.Lock()
	defer lock.Unlock()
	if e = ctx.Err(); e != nil {
		return res, e
	}
	if e = checkCase(r, leaf); e != nil {
		return res, e
	}
	// Directory handles prevent escape. Check the current mapping, too, so we
	// don't silently publish to a directory moved during the staging read.
	if e = confirmParentBound(selected, rootID, incoming.Path, r); e != nil {
		return res, e
	}
	if expected == nil {
		e = withFileEffect(ctx, allow, gate, phase, "fenced-publish", func() error {
			if er := confirmParentBound(selected, rootID, incoming.Path, r); er != nil {
				return er
			}
			return publishPinned(r, stage, leaf, staged, pub)
		})
		if e != nil {
			return res, e
		}
		if e = checkNamed(ctx, r, leaf, incoming); e != nil {
			return res, fmt.Errorf("published file changed before receipt: %w", e)
		}
		return res, flushParent(r)
	}
	// Preflight no-clobber support before touching the live name.
	if e = preflightWith(r, id, pub); e != nil {
		return res, e
	}
	// Freeze a verified, separate-inode copy first. A program might still hold
	// the old writable inode, or a user might have made another hard link:
	// neither may mutate retained version history after a successful update.
	src, e := openSafeNamed(r, leaf)
	if e != nil {
		if errors.Is(e, fs.ErrNotExist) {
			e = ErrPrecondition
		}
		return res, e
	}
	defer src.Close()
	frozen, e := createPinnedExclusive(r, old, func(f *os.File) error { return copyContent(ctx, f, src, previous) })
	if e != nil {
		if errors.Is(e, ErrIntegrity) {
			e = ErrPrecondition
		}
		return res, e
	}
	defer frozen.Close()
	raw := capturedName(id)
	captured := false
	var doc *os.File
	defer func() {
		if !captured {
			_ = removeNamedObject(r, old, frozen)
			if doc != nil {
				_ = removeNamedObject(r, jname, doc)
			}
		}
		if doc != nil {
			_ = doc.Close()
		}
	}()
	sid, e := directoryID(src)
	if e != nil {
		return res, e
	}
	fid, e := directoryID(frozen)
	if e != nil {
		return res, e
	}
	rec := versionRecord{Format: 2, ID: id, Path: incoming.Path, CreatedAt: time.Now().UTC(), Previous: previous, Incoming: incoming, SourceIdentity: sid, FrozenIdentity: fid}
	doc, e = createPinnedExclusive(r, jname, func(f *os.File) error { return json.NewEncoder(f).Encode(rec) })
	if e != nil {
		return res, e
	}
	if e = flushParent(r); e != nil {
		return res, e
	}
	if e = ctx.Err(); e != nil {
		return res, e
	}
	if phase != nil {
		phase("before-capture")
	}
	e = withFileEffect(ctx, allow, gate, phase, "fenced-capture", func() error {
		if er := confirmParentBound(selected, rootID, incoming.Path, r); er != nil {
			return er
		}
		var er error
		captured, er = captureNoReplace(r, leaf, src, raw)
		return er
	})
	if e != nil {
		if !captured {
			return res, e
		}
		res.VersionID = id
		re := restoreCapturedWith(r, raw, leaf, pub)
		return res, withRecovery(errors.Join(e, re), id)
	}
	res.VersionID = id
	if e = flushParent(r); e != nil {
		return res, withRecovery(e, id)
	}
	if phase != nil {
		phase("after-capture")
	}
	// Verify the *captured object*, not just the stale preview/open handle.
	// A racing writer's replacement is retained, never unlinked or overwritten.
	if e = sameNamedObject(r, raw, src); e == nil {
		e = checkNamed(ctx, r, raw, previous)
	}
	if e == nil {
		e = sameNamedObject(r, raw, src)
	}
	if e != nil {
		restoreErr := restoreCapturedWith(r, raw, leaf, pub)
		return res, withRecovery(errors.Join(ErrPrecondition, e, restoreErr), id)
	}
	if e = ctx.Err(); e != nil {
		re := restoreCapturedWith(r, raw, leaf, pub)
		return res, withRecovery(errors.Join(e, re), id)
	}
	if e = confirmParentBound(selected, rootID, incoming.Path, r); e != nil {
		re := restoreCapturedWith(r, raw, leaf, pub)
		return res, withRecovery(errors.Join(e, re), id)
	}
	e = withFileEffect(ctx, allow, gate, phase, "fenced-publish", func() error {
		if er := confirmParentBound(selected, rootID, incoming.Path, r); er != nil {
			return er
		}
		return publishPinned(r, stage, leaf, staged, pub)
	})
	if e != nil {
		// If another writer recreated leaf during the gap, leave it alone.
		re := restoreCapturedWith(r, raw, leaf, pub)
		return res, withRecovery(errors.Join(e, re), id)
	}
	res.Replaced = true
	if phase != nil {
		phase("after-publish")
	}
	if e = flushParent(r); e != nil {
		return res, withRecovery(e, id)
	}
	// The file may have been edited by another program immediately after the
	// native operation. Mark complete only for the intended verified bytes.
	// Never roll back over a path an independent writer just changed.
	if e = checkNamed(ctx, r, leaf, incoming); e != nil {
		return res, withRecovery(e, id)
	}
	if e = markComplete(r, id); e != nil {
		return res, withRecovery(e, id)
	}
	// The intrinsically recoverable version is the independently frozen copy.
	// Retain the captured object for any writer with a still-open descriptor;
	// such writes cannot corrupt the version offered by RestoreVersion.
	return res, nil
}
func captureNoReplace(r *os.Root, leaf string, src *os.File, raw string) (bool, error) {
	moved, e := transfer.CaptureNoReplace(r, leaf, src, raw)
	if e == nil {
		return moved, nil
	}
	if errors.Is(e, transfer.ErrUnsafe) || errors.Is(e, fs.ErrNotExist) || errors.Is(e, fs.ErrExist) {
		return moved, fmt.Errorf("%w: source changed or capture slot occupied: %w", ErrPrecondition, e)
	}
	return moved, fmt.Errorf("%w: atomic no-replace capture unavailable: %w", ErrPublish, e)
}
func snapOne(f File) Snapshot               { return Snapshot{f.Path: f} }
func withRecovery(e error, id string) error { return fmt.Errorf("%w (%s): %w", ErrRecovery, id, e) }
func confirmParentBound(selected, rootID, path string, r *os.Root) error {
	rr, _, e := openParentBound(selected, path, false, rootID)
	if e != nil {
		return e
	}
	defer rr.Close()
	a, e := r.Stat(".")
	if e != nil {
		return e
	}
	b, e := rr.Stat(".")
	if e != nil {
		return e
	}
	if !os.SameFile(a, b) {
		return ErrPrecondition
	}
	return nil
}
func restoreCapturedIfEmpty(r *os.Root, old, leaf string) error {
	return restoreCapturedWith(r, old, leaf, nativePublish)
}
func restoreCapturedWith(r *os.Root, old, leaf string, pub publishObject) error {
	st, e := r.Lstat(old)
	if e != nil {
		return e
	}
	if !safeFileInfo(st) {
		return ErrSpecialFile
	}
	if e = publishNamed(r, old, leaf, pub); e != nil {
		return e
	}
	return flushParent(r)
}

func markComplete(r *os.Root, id string) error {
	name := committedName(id)
	if e := createExclusive(r, name, func(*os.File) error { return nil }); e != nil && !errors.Is(e, fs.ErrExist) {
		return e
	}
	return flushParent(r)
}
