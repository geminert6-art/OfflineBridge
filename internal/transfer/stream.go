package transfer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"unicode/utf8"
)

func (e *entry) find(peer, file string) (int, File, Progress, error) {
	if peer != e.peer {
		return 0, File{}, Progress{}, ErrUnauthorized
	}
	for i, f := range e.r.Offer.Files {
		if f.Path == file {
			return i, f, e.r.Offer.Progress[file], nil
		}
	}
	return 0, File{}, Progress{}, fmt.Errorf("%w: file not offered", ErrInvalid)
}
func (e *entry) writable() error {
	if e.r.Offer.Status != StatusApproved || e.stop.Load() {
		return ErrState
	}
	return nil
}
func openPart(stage *os.Root, index int, create bool, singleLink bool) (*os.File, error) {
	name := partName(index)
	f, err := regular(stage, name, os.O_RDWR, singleLink)
	if !create || !errors.Is(err, fs.ErrNotExist) {
		return f, err
	}
	f, err = stage.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syncDir(stage); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func (m *Manager) WriteChunk(peer, id, file string, offset int64, data io.Reader, length int64) (int64, error) {
	m.life.RLock()
	defer m.life.RUnlock()
	if m.closed {
		return 0, fs.ErrClosed
	}
	if length <= 0 || length > MaxChunkSize || offset < 0 || data == nil {
		return 0, fmt.Errorf("%w: invalid or oversized chunk", ErrInvalid)
	}
	e, err := m.lookup(id)
	if err != nil {
		return 0, err
	}
	// Never wait on an unbounded network body while holding the offer lock.
	e.mu.Lock()
	_, f, p, err := e.find(peer, file)
	if err == nil {
		err = e.writable()
	}
	if err == nil && (p.Done || offset > p.Offset || offset > f.Size || length > f.Size-offset || offset < p.Offset && length > p.Offset-offset) {
		err = ErrOffset
	}
	e.mu.Unlock()
	if err != nil {
		return p.Offset, err
	}

	select {
	case m.readSlots <- struct{}{}:
		defer func() { <-m.readSlots }()
	default:
		return p.Offset, fmt.Errorf("%w: retry when other chunks finish", ErrCapacity)
	}
	buf := make([]byte, int(length))
	if _, err = io.ReadFull(data, buf); err != nil {
		return p.Offset, fmt.Errorf("%w: short chunk body", ErrInvalid)
	}
	var extra [1]byte
	if n, probe := io.ReadFull(data, extra[:]); n != 0 || probe != io.EOF {
		return p.Offset, fmt.Errorf("%w: body exceeds declared chunk or did not terminate", ErrInvalid)
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	index, f, p, err := e.find(peer, file)
	if err != nil {
		return 0, err
	}
	if err = e.writable(); err != nil {
		return p.Offset, err
	}
	if p.Done || offset > p.Offset || offset < p.Offset && length > p.Offset-offset {
		return p.Offset, ErrOffset
	}
	if err = e.openHandles(); err != nil {
		return p.Offset, err
	}
	fp, err := openPart(e.stage, index, p.Offset == 0, true)
	if errors.Is(err, fs.ErrNotExist) && p.Offset > 0 && e.r.Intents[f.Path] == "" {
		r := copyRecord(e.r)
		r.Offer.Progress[f.Path] = Progress{}
		if re := m.commit(e, r); re != nil {
			return p.Offset, re
		}
		return 0, fmt.Errorf("%w: missing partial; retry from zero", ErrIntegrity)
	}
	if err != nil {
		return p.Offset, err
	}
	defer fp.Close()
	fi, err := fp.Stat()
	if err != nil {
		return p.Offset, err
	}
	if fi.Size() < p.Offset {
		// Storage was externally truncated after an acknowledgement. Restart
		// only this unpublished file; do not falsely acknowledge missing bytes.
		if err = m.resetBroken(e, f.Path, fp); err != nil {
			return p.Offset, err
		}
		return 0, fmt.Errorf("%w: partial file shortened; retry from zero", ErrIntegrity)
	}
	if fi.Size() > p.Offset {
		// Data reached the partial before a crash, but its corresponding
		// journal commit did not. Only the journaled prefix was acknowledged.
		if err = fp.Truncate(p.Offset); err != nil {
			return p.Offset, err
		}
	}
	if offset < p.Offset {
		check := make([]byte, len(buf))
		if _, err = fp.ReadAt(check, offset); err != nil {
			return p.Offset, err
		}
		if !bytes.Equal(check, buf) {
			return p.Offset, fmt.Errorf("%w: retried chunk differs", ErrOffset)
		}
		return p.Offset, nil
	}
	if e.stop.Load() {
		return p.Offset, ErrState
	}
	if avail, se := spaceAt(e.r.Destination); se != nil {
		return p.Offset, fmt.Errorf("%w: destination free space unavailable", ErrStorage)
	} else if avail < uint64(length)+diskCushion {
		return p.Offset, fmt.Errorf("%w: destination is nearly full", ErrCapacity)
	}
	if n, we := fp.WriteAt(buf, offset); we != nil || n != len(buf) {
		_ = fp.Truncate(p.Offset)
		if we == nil {
			we = io.ErrShortWrite
		}
		return p.Offset, we
	}
	if err = fp.Sync(); err != nil {
		_ = fp.Truncate(p.Offset)
		return p.Offset, err
	}
	r := copyRecord(e.r)
	p.Offset = offset + length
	r.Offer.Progress[f.Path] = p
	if err = m.commit(e, r); err != nil {
		return offset, err
	} // uncommitted suffix is recovered on retry
	return p.Offset, nil
}
func (m *Manager) resetBroken(e *entry, file string, fp *os.File) error {
	n, err := linkCount(fp)
	if err != nil || n != 1 {
		return fmt.Errorf("%w: refusing to reset linked file", ErrUnsafe)
	}
	if err = fp.Truncate(0); err != nil {
		return err
	}
	if err = fp.Sync(); err != nil {
		return err
	}
	r := copyRecord(e.r)
	r.Offer.Progress[file] = Progress{}
	delete(r.Intents, file)
	delete(r.SourceKeys, file)
	return m.commit(e, r)
}

// Finish independently hashes staged bytes, then atomically publishes without
// replacing any user file. A matching completed request is idempotent.
func (m *Manager) Finish(peer, id, file string) error {
	return m.FinishContext(context.Background(), peer, id, file)
}
func (m *Manager) FinishContext(ctx context.Context, peer, id, file string) error {
	m.life.RLock()
	defer m.life.RUnlock()
	if m.closed {
		return fs.ErrClosed
	}
	e, err := m.lookup(id)
	if err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	index, f, p, err := e.find(peer, file)
	if err != nil {
		return err
	}
	if p.Done {
		return nil
	}
	if err = e.writable(); err != nil {
		return err
	}
	if p.Offset != f.Size {
		return fmt.Errorf("%w: missing bytes", ErrOffset)
	}
	if err = e.openHandles(); err != nil {
		return err
	}
	intent := e.r.Intents[file]
	fp, err := openPart(e.stage, index, f.Size == 0 && intent == "", false)
	if errors.Is(err, fs.ErrNotExist) && intent != "" {
		return m.recoverMoved(ctx, e, index, f, intent)
	}
	if errors.Is(err, fs.ErrNotExist) && intent == "" && p.Offset > 0 {
		r := copyRecord(e.r)
		r.Offer.Progress[file] = Progress{}
		if re := m.commit(e, r); re != nil {
			return re
		}
		return fmt.Errorf("%w: missing partial; retry from zero", ErrIntegrity)
	}
	if err != nil {
		return err
	}
	defer fp.Close()
	info, err := fp.Stat()
	if err != nil {
		return err
	}
	nlinks, err := linkCount(fp)
	if err != nil {
		return err
	}
	if nlinks != 1 {
		if nlinks != 2 || intent == "" {
			return fmt.Errorf("%w: extra staging hardlinks", ErrUnsafe)
		}
		matched, err := linkedTo(e.root, intent, info)
		if err != nil || !matched {
			return fmt.Errorf("%w: staging file has an unknown link", ErrUnsafe)
		}
	}
	if info.Size() != f.Size {
		if err = m.resetBroken(e, file, fp); err != nil {
			return err
		}
		return fmt.Errorf("%w: staged size changed; retry from zero", ErrIntegrity)
	}
	if err = verifyPayload(ctx, e.stop.Load, fp, f); err != nil {
		if !errors.Is(err, ErrIntegrity) {
			return err
		}
		if re := m.resetBroken(e, file, fp); re != nil {
			return re
		}
		return fmt.Errorf("%w: retry from zero", err)
	}
	if err = fp.Sync(); err != nil {
		return err
	}
	parent, err := openSubdir(e.root, path.Dir(file), true)
	if err != nil {
		return err
	}
	defer parent.Close()
	// Record intent BEFORE trying a no-replace link. If the process stops
	// after linking, a retry confirms inode identity and commits the receipt.
	published := ""
	for i := 1; i <= 4096; i++ {
		target := collisionName(file, i)
		if i == 1 && intent != "" {
			target = intent
		}
		if err = ValidatePath(target); err != nil {
			return err
		}
		base := path.Base(target)
		current, le := parent.Lstat(base)
		if le == nil {
			if linkLike(current) || !current.Mode().IsRegular() {
				return fmt.Errorf("%w: destination name is linked or not a regular file", ErrUnsafe)
			}
			if os.SameFile(current, info) && target == intent {
				published = target
				break
			}
			continue
		}
		if !errors.Is(le, fs.ErrNotExist) {
			return le
		}
		if e.stop.Load() {
			return ErrState
		}
		if ctx != nil {
			if err = ctx.Err(); err != nil {
				return err
			}
		}
		r := copyRecord(e.r)
		r.Intents[file] = target
		_, r.SourceKeys[file], err = objectKey(fp)
		if err != nil {
			return err
		}
		if err = m.commit(e, r); err != nil {
			return err
		}
		intent = target
		// Operate between held handles, not a second lookup through the
		// mutable destination tree. Never use a replace-capable rename.
		err = publishNative(e.stage, partName(index), fp, parent, base)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("%w: %v", ErrAtomicPublish, err)
		}
		current, err = parent.Lstat(base)
		if err != nil || linkLike(current) || !current.Mode().IsRegular() || !os.SameFile(info, current) {
			return fmt.Errorf("%w: publication identity could not be verified", ErrUnsafe)
		}
		published = target
		break
	}
	if published == "" {
		return fmt.Errorf("%w: too many same-name files", ErrCapacity)
	}
	if err = syncDir(parent); err != nil {
		return err
	}
	fp.Close()
	return m.receiptLocked(e, index, file, published)
}

func verifyPayload(ctx context.Context, stopped func() bool, fp *os.File, f File) error {
	if _, err := fp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	h := sha256.New()
	buf := make([]byte, 128<<10)
	var n int64
	for {
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		if stopped != nil && stopped() {
			return ErrState
		}
		k, err := fp.Read(buf)
		if k > 0 {
			n += int64(k)
			if n > f.Size {
				return ErrIntegrity
			}
			_, _ = h.Write(buf[:k])
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	if n != f.Size || hex.EncodeToString(h.Sum(nil)) != f.SHA256 {
		return fmt.Errorf("%w: staged bytes do not match manifest", ErrIntegrity)
	}
	return nil
}

func (m *Manager) recoverMoved(ctx context.Context, e *entry, index int, f File, intent string) error {
	// The filesystem used a move rather than a hard link. A matching name or
	// digest alone is insufficient to claim we created an existing file.
	want := e.r.SourceKeys[f.Path]
	if want == "" {
		return fmt.Errorf("%w: interrupted publication cannot be identified; inspect destination", ErrStorage)
	}
	parent, err := openSubdir(e.root, path.Dir(intent), false)
	if err != nil {
		return err
	}
	defer parent.Close()
	fp, err := regular(parent, path.Base(intent), os.O_RDONLY, false)
	if err != nil {
		return fmt.Errorf("%w: interrupted publication cannot be located", ErrStorage)
	}
	defer fp.Close()
	_, got, err := objectKey(fp)
	if err != nil || got != want {
		return fmt.Errorf("%w: interrupted publication identity differs; no file touched", ErrUnsafe)
	}
	if err = verifyPayload(ctx, e.stop.Load, fp, f); err != nil {
		return err
	}
	if err = syncDir(parent); err != nil {
		return err
	}
	fp.Close()
	return m.receiptLocked(e, index, f.Path, intent)
}

func (m *Manager) receiptLocked(e *entry, index int, file, published string) error {
	r := copyRecord(e.r)
	p := r.Offer.Progress[file]
	p.Done = true
	p.PublishedPath = published
	r.Offer.Progress[file] = p
	delete(r.Intents, file)
	delete(r.SourceKeys, file)
	allDone := true
	for _, v := range r.Offer.Progress {
		if !v.Done {
			allDone = false
			break
		}
	}
	if allDone {
		r.Offer.Status = StatusCompleted
	}
	if err := m.commit(e, r); err != nil {
		return err
	}
	_ = e.stage.Remove(partName(index))
	// Post-commit cleanup errors cannot invalidate a durable verified receipt.
	// RetryCleanup only removes known, owned staging files.
	if allDone {
		_ = m.cleanupLocked(e)
	}
	return nil
}

func linkedTo(root *os.Root, name string, info os.FileInfo) (bool, error) {
	parent, e := openSubdir(root, path.Dir(name), false)
	if e != nil {
		return false, e
	}
	defer parent.Close()
	fi, e := parent.Lstat(path.Base(name))
	if e != nil {
		return false, e
	}
	return !linkLike(fi) && fi.Mode().IsRegular() && os.SameFile(fi, info), nil
}
func collisionName(original string, i int) string {
	if i <= 1 {
		return original
	}
	dir, base := path.Split(original)
	ext := path.Ext(base)
	if ext == base || len(ext) > 64 {
		ext = ""
	}
	stem := strings.TrimSuffix(base, ext)
	suffix := fmt.Sprintf(" (%d)", i) + ext
	limit := 240 - len(suffix)
	if l := 1024 - len(dir) - len(suffix); l < limit {
		limit = l
	}
	if limit < 1 {
		return ""
	}
	if len(stem) > limit {
		stem = stem[:limit]
		for len(stem) > 0 && !utf8.ValidString(stem) {
			stem = stem[:len(stem)-1]
		}
	}
	stem = strings.TrimRight(stem, " .")
	if stem == "" {
		stem = "file"
		if len(stem) > limit {
			stem = stem[:limit]
		}
	}
	return dir + stem + suffix
}

// CancelPeer revokes all active inbox jobs for a peer. Signal every in-flight
// hash before waiting on individual offer locks. Authorized callers should
// also reject new transport requests from a revoked peer.
func (m *Manager) CancelPeer(peer string) error {
	if !peerOK(peer) {
		return ErrInvalid
	}
	m.life.RLock()
	if m.closed {
		m.life.RUnlock()
		return fs.ErrClosed
	}
	m.mu.RLock()
	var ids []string
	for id, e := range m.offers {
		if e.peer == peer {
			e.stop.Store(true)
			ids = append(ids, id)
		}
	}
	m.mu.RUnlock()
	m.life.RUnlock()
	var errs []error
	for _, id := range ids {
		if e := m.Cancel(id); e != nil && !errors.Is(e, ErrState) {
			errs = append(errs, e)
		}
	}
	return errors.Join(errs...)
}

// Reconcile the uncommon interruption between publishing a verified object
// and persisting its receipt before cancellation cleanup drops the private
// stage. If the local user has already edited or substituted the final name,
// never overwrite it and never claim an unverified success.
func (m *Manager) reconcileBeforeCleanup(e *entry) error {
	if len(e.r.Intents) == 0 {
		return nil
	}
	r := copyRecord(e.r)
	for i, f := range r.Offer.Files {
		dest := r.Intents[f.Path]
		if dest == "" {
			continue
		}
		parent, err := openSubdir(e.root, path.Dir(dest), false)
		if errors.Is(err, fs.ErrNotExist) {
			delete(r.Intents, f.Path)
			delete(r.SourceKeys, f.Path)
			continue
		}
		if err != nil {
			return err
		}
		final, er := regular(parent, path.Base(dest), os.O_RDONLY, false)
		if errors.Is(er, fs.ErrNotExist) {
			parent.Close()
			delete(r.Intents, f.Path)
			delete(r.SourceKeys, f.Path)
			continue
		}
		if er != nil {
			parent.Close()
			return er
		}
		found := false
		if source, er := regular(e.stage, partName(i), os.O_RDONLY, false); er == nil {
			si, s1 := source.Stat()
			di, d1 := final.Stat()
			found = s1 == nil && d1 == nil && os.SameFile(si, di)
			source.Close()
		} else if errors.Is(er, fs.ErrNotExist) {
			_, id, er := objectKey(final)
			found = er == nil && id != "" && id == r.SourceKeys[f.Path]
		}
		if found {
			er = verifyPayload(context.Background(), nil, final, f)
			if er == nil {
				p := r.Offer.Progress[f.Path]
				p.Offset = f.Size
				p.Done = true
				p.PublishedPath = dest
				r.Offer.Progress[f.Path] = p
			} else if !errors.Is(er, ErrIntegrity) {
				final.Close()
				parent.Close()
				return er
			}
		}
		final.Close()
		parent.Close()
		delete(r.Intents, f.Path)
		delete(r.SourceKeys, f.Path)
	}
	return m.commit(e, r)
}
