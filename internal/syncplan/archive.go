package syncplan

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"time"
)

// ArchiveResult identifies the independently restorable previous bytes. A
// racing writer may recreate the ordinary path after capture; it is not
// touched, even if this means the two directories still differ.
type ArchiveResult struct {
	Path         string `json:"path"`
	VersionID    string `json:"versionId,omitempty"`
	Archived     bool   `json:"archived"`
	NewLocalFile bool   `json:"newLocalFile,omitempty"`
}

// ArchiveBound archives exactly one locally present, explicitly reviewed
// unchanged survivor. Unlike a normal synchronization action it never acts
// on a peer file, and never unlinks the local object: it moves that object
// into a reserved capture after durably freezing a separate verified copy.
// beforeCapture MUST recheck the remote absence and the local authorization
// after the potentially long frozen copy. ArchiveBound is never scheduled.
func ArchiveBound(ctx context.Context, selected, rootID string, expected File, beforeCapture func() error) (ArchiveResult, error) {
	return archiveBound(ctx, selected, rootID, expected, beforeCapture, nil)
}

// ArchiveFenced performs the separate remote presence check first, then
// holds a local checkpoint/consent fence only over the capture syscall.
func ArchiveFenced(ctx context.Context, selected, rootID string, expected File, beforeCapture func() error, gate PublicationFence) (ArchiveResult, error) {
	if gate == nil {
		return ArchiveResult{}, errors.New("missing local archive permission fence")
	}
	return archiveBound(ctx, selected, rootID, expected, beforeCapture, nil, gate)
}

func archiveBound(ctx context.Context, selected, rootID string, want File, beforeCapture func() error, phase func(string), gates ...PublicationFence) (res ArchiveResult, err error) {
	var gate PublicationFence
	if len(gates) > 1 {
		return res, errors.New("unexpected archive fence")
	}
	if len(gates) == 1 {
		gate = gates[0]
	}
	res.Path = want.Path
	if ctx == nil || beforeCapture == nil {
		return res, errors.New("local archive requires a current review and presence check")
	}
	if err = ctx.Err(); err != nil {
		return
	}
	if err = Validate(snapOne(want)); err != nil {
		return
	}
	lock := targetLock(selected, want.Path)
	lock.Lock()
	defer lock.Unlock()
	r, leaf, e := openParentBound(selected, want.Path, false, rootID)
	if e != nil {
		return res, e
	}
	defer r.Close()
	if e = checkCase(r, leaf); e != nil {
		return res, e
	}
	if e = checkSpace(r, want.Size); e != nil {
		return res, e
	}
	id, e := newID()
	if e != nil {
		return res, e
	}
	if e = preflightPublish(r, id); e != nil {
		return res, e
	}
	frozen, raw, journal := oldName(id), capturedName(id), journalName(id)
	src, e := openSafeNamed(r, leaf)
	if e != nil {
		return res, e
	}
	defer src.Close()
	frozenFile, e := createPinnedExclusive(r, frozen, func(f *os.File) error { return copyContent(ctx, f, src, want) })
	if e != nil {
		if errors.Is(e, ErrIntegrity) {
			e = ErrPrecondition
		}
		return res, e
	}
	defer frozenFile.Close()
	captured := false
	var doc *os.File
	defer func() {
		if !captured {
			_ = removeNamedObject(r, frozen, frozenFile)
			if doc != nil {
				_ = removeNamedObject(r, journal, doc)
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
	fid, e := directoryID(frozenFile)
	if e != nil {
		return res, e
	}
	record := versionRecord{Format: 2, Operation: "archive", ID: id, Path: want.Path, CreatedAt: time.Now().UTC(), Previous: want, SourceIdentity: sid, FrozenIdentity: fid}
	doc, e = createPinnedExclusive(r, journal, func(f *os.File) error { return json.NewEncoder(f).Encode(record) })
	if e != nil {
		return res, e
	}
	if e = flushParent(r); e != nil {
		return res, e
	}
	if phase != nil {
		phase("before-capture")
	}
	if e = ctx.Err(); e != nil {
		return res, e
	}
	if e = beforeCapture(); e != nil {
		return res, e
	}
	if e = ctx.Err(); e != nil {
		return res, e
	}
	// Native no-replace capture never overwrites a private name. Hold the
	// current baseline guard only across this exact mutation.
	e = withFileEffect(ctx, nil, gate, phase, "fenced-capture", func() error {
		if er := confirmParentBound(selected, rootID, want.Path, r); er != nil {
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
		re := restoreCapturedIfEmpty(r, raw, leaf)
		return res, withRecovery(errors.Join(e, re), id)
	}
	res.VersionID = id
	rollback := func(reason error) error {
		re := restoreCapturedIfEmpty(r, raw, leaf)
		if re == nil {
			re = markRecovered(r, id)
		}
		return withRecovery(errors.Join(reason, re), id)
	}
	if e = flushParent(r); e != nil {
		return res, rollback(e)
	}
	if phase != nil {
		phase("after-capture")
	}
	// Validate the actual captured object, not just the frozen open file. A
	// different late local edit must be put back or retained, never erased.
	if e = sameNamedObject(r, raw, src); e == nil {
		e = checkNamed(ctx, r, raw, want)
	}
	if e == nil {
		e = sameNamedObject(r, raw, src)
	}
	if e != nil {
		return res, rollback(errors.Join(ErrPrecondition, e))
	}
	if e = confirmParentBound(selected, rootID, want.Path, r); e != nil {
		return res, rollback(e)
	}
	if e = ctx.Err(); e != nil {
		return res, rollback(e)
	}
	if _, e = r.Lstat(leaf); e == nil {
		res.NewLocalFile = true
	} else if !errors.Is(e, fs.ErrNotExist) {
		return res, rollback(e)
	}
	if e = markComplete(r, id); e != nil {
		return res, withRecovery(e, id)
	}
	res.Archived = true
	if phase != nil {
		phase("after-commit")
	}
	return res, nil
}
