package syncplan

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"sort"
	"strings"
)

const maxVersionRecordBytes = 8192

func readRecord(r *os.Root, id string) (versionRecord, error) {
	var rec versionRecord
	if !validID(id) {
		return rec, fmt.Errorf("%w: invalid version identifier", ErrRecovery)
	}
	f, e := openSafeNamed(r, journalName(id))
	if e != nil {
		return rec, e
	}
	defer f.Close()
	raw, e := io.ReadAll(io.LimitReader(f, maxVersionRecordBytes+1))
	if e != nil {
		return rec, e
	}
	if len(raw) > maxVersionRecordBytes {
		return rec, ErrRecovery
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if e = d.Decode(&rec); e != nil {
		return rec, e
	}
	if e = d.Decode(new(any)); !errors.Is(e, io.EOF) {
		return rec, ErrRecovery
	}
	if (rec.Format != 1 && rec.Format != 2) || rec.ID != id || rec.Path != rec.Previous.Path || rec.CreatedAt.IsZero() {
		return rec, ErrRecovery
	}
	if rec.Format == 2 && (rec.SourceIdentity == "" || rec.FrozenIdentity == "" || len(rec.SourceIdentity) > 256 || len(rec.FrozenIdentity) > 256) {
		return rec, ErrRecovery
	}
	if rec.Format == 1 && (rec.SourceIdentity != "" || rec.FrozenIdentity != "") {
		return rec, ErrRecovery
	}
	if e = Validate(snapOne(rec.Previous)); e != nil {
		return rec, e
	}
	switch rec.Operation {
	case "", "replace":
		if rec.Path != rec.Incoming.Path {
			return rec, ErrRecovery
		}
		if e = Validate(snapOne(rec.Incoming)); e != nil {
			return rec, e
		}
	case "archive":
		if rec.Incoming != (File{}) {
			return rec, ErrRecovery
		}
	default:
		return rec, ErrRecovery
	}
	return rec, nil
}
func ownRecord(r *os.Root, path, id string) (versionRecord, error) {
	rec, e := readRecord(r, id)
	if e != nil {
		return rec, e
	}
	if rec.Path != path {
		return rec, fmt.Errorf("%w: version is for another path", ErrPrecondition)
	}
	return rec, nil
}
func requireRecordObject(r *os.Root, name, identity string) error {
	if identity == "" {
		return nil
	} // legacy format1 still verifies bytes
	f, e := openSafeNamed(r, name)
	if e != nil {
		return e
	}
	defer f.Close()
	actual, e := directoryID(f)
	if e != nil {
		return e
	}
	if actual != identity {
		return ErrPrecondition
	}
	return sameNamedObject(r, name, f)
}
func visibleVersion(r *os.Root, rec versionRecord) Version {
	v := Version{ID: rec.ID, Path: rec.Path, CreatedAt: rec.CreatedAt, Previous: rec.Previous, Incoming: rec.Incoming, Operation: rec.Operation}
	if v.Operation == "" {
		v.Operation = "replace"
	}
	if st, e := r.Lstat(oldName(rec.ID)); e == nil && safeFileInfo(st) {
		v.Captured = st.Size() == rec.Previous.Size
		v.StoredBytes = st.Size()
	}
	if st, e := r.Lstat(committedName(rec.ID)); e == nil && safeFileInfo(st) && st.Size() == 0 {
		v.Committed = true
	}
	if st, e := r.Lstat(recoveredName(rec.ID)); e == nil && safeFileInfo(st) && st.Size() == 0 {
		v.Recovered = true
	}
	return v
}

// ListVersions returns recorded transactions for exactly one authorized path,
// newest first. Names with invented or malformed journals are ignored; a
// journal by itself never grants restore permission. Previous hashes are
// independently reverified before restoration.
func ListVersions(ctx context.Context, root, relativePath string) ([]Version, error) {
	return ListVersionsBound(ctx, root, "", relativePath)
}
func ListVersionsBound(ctx context.Context, root, rootID, relativePath string) ([]Version, error) {
	if ctx == nil {
		return nil, errors.New("syncplan: nil list context")
	}
	r, _, e := openParentBound(root, relativePath, false, rootID)
	if e != nil {
		return nil, e
	}
	defer r.Close()
	d, e := r.Open(".")
	if e != nil {
		return nil, e
	}
	defer d.Close()
	out := make([]Version, 0)
	const prefix = ".offlinebridge-receipt-"
	const suffix = ".json"
	n := 0
	for {
		if e = ctx.Err(); e != nil {
			return nil, e
		}
		entries, er := d.ReadDir(128)
		for _, ent := range entries {
			n++
			if n > MaxTreeEntries {
				return nil, ErrLimit
			}
			name := ent.Name()
			if !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, suffix) {
				continue
			}
			id := strings.TrimSuffix(strings.TrimPrefix(name, prefix), suffix)
			if !validID(id) {
				continue
			}
			rec, e := readRecord(r, id)
			if e != nil || rec.Path != relativePath {
				continue
			}
			out = append(out, visibleVersion(r, rec))
		}
		if errors.Is(er, io.EOF) {
			break
		}
		if er != nil {
			return nil, er
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out, nil
}

// RestoreVersion restores the previous content under targetPath. For the
// safest default choose a new name and expectedTarget=nil. Replacing the
// current file requires the caller's fresh, explicit, target-specific expected
// digest; the superseded version is retained too. No backup is consumed.
func RestoreVersion(ctx context.Context, root, originalPath, versionID, targetPath string, expectedTarget *File) (result ApplyResult, err error) {
	return RestoreVersionBound(ctx, root, "", originalPath, versionID, targetPath, expectedTarget)
}
func RestoreVersionBound(ctx context.Context, root, rootID, originalPath, versionID, targetPath string, expectedTarget *File) (result ApplyResult, err error) {
	if ctx == nil {
		return result, errors.New("syncplan: nil restore context")
	}
	if e := ValidatePath(targetPath); e != nil {
		return result, e
	}
	r, _, e := openParentBound(root, originalPath, false, rootID)
	if e != nil {
		return result, e
	}
	defer r.Close()
	rec, e := ownRecord(r, originalPath, versionID)
	if e != nil {
		return result, e
	}
	f, e := openSafeNamed(r, oldName(versionID))
	if e != nil {
		return result, e
	}
	defer f.Close()
	wanted := rec.Previous
	wanted.Path = targetPath
	// ApplyCopy stages and verifies the recorded content before modifying
	// anything. A changed/forged backup fails instead of being restored
	// under silently different content.
	return ApplyCopyBound(ctx, root, rootID, expectedTarget, wanted, f)
}

// RecoverInterrupted repairs an interrupted replacement only upon local
// request. A committed transaction is not rolled back if its current live
// file was later deliberately removed. If a new file has appeared, it is
// never overwritten. The backup survives every path, including a successful
// repair. Live bytes that already match the new file are marked committed.
func RecoverInterrupted(ctx context.Context, root, relativePath, versionID string) error {
	return RecoverInterruptedBound(ctx, root, "", relativePath, versionID)
}
func RecoverInterruptedBound(ctx context.Context, root, rootID, relativePath, versionID string) error {
	if ctx == nil {
		return errors.New("syncplan: nil recovery context")
	}
	if e := ctx.Err(); e != nil {
		return e
	}
	lock := targetLock(root, relativePath)
	lock.Lock()
	defer lock.Unlock()
	r, leaf, e := openParentBound(root, relativePath, false, rootID)
	if e != nil {
		return e
	}
	defer r.Close()
	rec, e := ownRecord(r, relativePath, versionID)
	if e != nil {
		return e
	}
	v := visibleVersion(r, rec)
	if v.Committed || v.Recovered {
		return nil
	}

	if st, e := r.Lstat(leaf); e == nil {
		if !safeFileInfo(st) {
			return ErrPrecondition
		}
		if rec.Operation != "archive" {
			if e = checkNamed(ctx, r, leaf, rec.Incoming); e == nil {
				return markComplete(r, versionID)
			}
		}
		if e = checkNamed(ctx, r, leaf, rec.Previous); e == nil {
			return markRecovered(r, versionID)
		}

		return fmt.Errorf("%w: live file has different content; left untouched", ErrPrecondition)
	} else if !errors.Is(e, fs.ErrNotExist) {
		return e
	}
	if e = requireRecordObject(r, oldName(versionID), rec.FrozenIdentity); e != nil {
		return withRecovery(e, versionID)
	}
	if e = checkNamed(ctx, r, oldName(versionID), rec.Previous); e != nil {
		return withRecovery(e, versionID)
	}
	if e = confirmParentBound(root, rootID, relativePath, r); e != nil {
		return e
	}
	// Never hardlink the immutable version back as a user-writable live file.
	// Prefer the actual captured inode when present to preserve concurrent
	// writes; if its contents diverged from the agreed prior hash, keep it as
	// an incident for explicit human recovery rather than guessing.
	raw := capturedName(versionID)
	if e = requireRecordObject(r, raw, rec.SourceIdentity); e != nil {
		return withRecovery(e, versionID)
	}
	if e = checkNamed(ctx, r, raw, rec.Previous); e != nil {
		return withRecovery(e, versionID)
	}
	if e = restoreCapturedIfEmpty(r, raw, leaf); e != nil {
		return withRecovery(e, versionID)
	}
	return markRecovered(r, versionID)

}

func markRecovered(r *os.Root, id string) error {
	if e := createExclusive(r, recoveredName(id), func(*os.File) error { return nil }); e != nil && !errors.Is(e, fs.ErrExist) {
		return e
	}
	return flushParent(r)
}

// ForgetVersion removes one user-selected, settled previous version without
// touching the live path. It is never called automatically. If another
// program changed the separately captured old inode, refuse to delete it: a
// human can copy that distinct edit from the local recovery filename first.
// A cancelled or incomplete transaction cannot be pruned this way.
func ForgetVersion(ctx context.Context, root, relativePath, versionID string) error {
	return ForgetVersionBound(ctx, root, "", relativePath, versionID)
}
func ForgetVersionBound(ctx context.Context, root, rootID, relativePath, versionID string) error {
	if ctx == nil {
		return errors.New("syncplan: nil discard context")
	}
	if e := ctx.Err(); e != nil {
		return e
	}
	lock := targetLock(root, relativePath)
	lock.Lock()
	defer lock.Unlock()
	r, _, e := openParentBound(root, relativePath, false, rootID)
	if e != nil {
		return e
	}
	defer r.Close()
	rec, e := ownRecord(r, relativePath, versionID)
	if e != nil {
		return e
	}
	v := visibleVersion(r, rec)
	if !v.Committed && !v.Recovered {
		return fmt.Errorf("%w: an unsettled transaction cannot be discarded", ErrRecovery)
	}
	if e = requireRecordObject(r, oldName(versionID), rec.FrozenIdentity); e != nil {
		return withRecovery(e, versionID)
	}
	if e = checkNamed(ctx, r, oldName(versionID), rec.Previous); e != nil {
		return withRecovery(e, versionID)
	}
	raw := capturedName(versionID)
	if st, se := r.Lstat(raw); se == nil {
		if !safeFileInfo(st) {
			return ErrSpecialFile
		}
		// A pre-capture crash can leave an empty placeholder that has never
		// held data. Otherwise preserve any content not matching the record.
		if e = requireRecordObject(r, raw, rec.SourceIdentity); e != nil {
			return withRecovery(e, versionID)
		}
		if !(rec.Format == 1 && v.Recovered && st.Size() == 0 && rec.Previous.Size != 0) {
			if e = checkNamed(ctx, r, raw, rec.Previous); e != nil {
				return fmt.Errorf("%w: original capture has different data and was retained", ErrRecovery)
			}
		}
	} else if !errors.Is(se, fs.ErrNotExist) {
		return se
	}
	if e = ctx.Err(); e != nil {
		return e
	}
	// Only deterministic internal names derived from a validated 128-bit ID.
	// No file/folder path from the journal is used as a delete target.
	names := []string{raw, oldName(versionID), stagedName(versionID), committedName(versionID), recoveredName(versionID), journalName(versionID)}
	for _, name := range names {
		st, se := r.Lstat(name)
		if errors.Is(se, fs.ErrNotExist) {
			continue
		}
		if se != nil {
			return se
		}
		if !safeFileInfo(st) {
			return ErrSpecialFile
		}
	}
	for _, name := range names {
		identity := ""
		if name == raw {
			identity = rec.SourceIdentity
		} else if name == oldName(versionID) {
			identity = rec.FrozenIdentity
		}
		if identity != "" {
			if er := requireRecordObject(r, name, identity); er != nil {
				if errors.Is(er, fs.ErrNotExist) && name == raw {
					continue
				}
				return withRecovery(er, versionID)
			}
		}
		if e = r.Remove(name); e != nil && !errors.Is(e, fs.ErrNotExist) {
			return e
		}
	}
	return flushParent(r)
}
