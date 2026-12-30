package app

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"offlinebridge/internal/transfer"
)

const (
	stageMarkerPrefix        = ".offlinebridge-stage-"
	stageMarkerSuffix        = ".pending"
	maxStagedBytes    int64  = 128 << 30
	stageCushion      uint64 = 16 << 20
)

func validStageID(id string) bool {
	if len(id) != 32 {
		return false
	}
	b, err := base64.RawURLEncoding.DecodeString(id)
	return err == nil && len(b) == 24 && base64.RawURLEncoding.EncodeToString(b) == id
}
func stageMarkerName(id string) string    { return stageMarkerPrefix + id + stageMarkerSuffix }
func stageMarkerContent(id string) string { return "OfflineBridge private stage v1\n" + id + "\n" }

func (a *App) stageRoot() (*os.Root, error) {
	path := filepath.Join(a.cfg.StateDir, "staging")
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("private staging directory is not a real directory")
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	now, err := root.Stat(".")
	if err != nil || !os.SameFile(info, now) {
		root.Close()
		return nil, errors.New("private staging directory changed")
	}
	return root, nil
}
func verifyStageMarker(root *os.Root, id string) bool {
	name := stageMarkerName(id)
	st, err := root.Lstat(name)
	if err != nil || !st.Mode().IsRegular() || st.Size() != int64(len(stageMarkerContent(id))) {
		return false
	}
	f, err := root.Open(name)
	if err != nil {
		return false
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(st, opened) {
		return false
	}
	b, err := io.ReadAll(io.LimitReader(f, 128))
	return err == nil && string(b) == stageMarkerContent(id)
}
func createStageMarker(root *os.Root, id string, allowExisting bool) error {
	if !validStageID(id) {
		return errors.New("invalid private staging ID")
	}
	f, err := root.OpenFile(stageMarkerName(id), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, os.ErrExist) && allowExisting && verifyStageMarker(root, id) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = io.WriteString(f, stageMarkerContent(id))
	if e := f.Sync(); err == nil {
		err = e
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		_ = root.Remove(stageMarkerName(id))
	}
	return err
}

// createStageFile journals ownership before streaming. Call finish(true) only
// after the stage index is durable. A crash never causes startup to guess
// ownership based only on a random-looking filename.
func (a *App) createStageFile(id string) (*os.File, func(bool), error) {
	root, err := a.stageRoot()
	if err != nil {
		return nil, nil, err
	}
	f, finish, err := createStageAt(root, id)
	if err != nil {
		root.Close()
		return nil, nil, err
	}
	return f, func(keep bool) { defer root.Close(); finish(keep) }, nil
}

// createStageAt shares one already anchored private staging root across a
// batch. The caller must retain root until ALL returned finalizers finish.
// Opaque ownership marker, exclusive creation and recovery semantics are
// identical to createStageFile; this helper never closes the shared root.
func createStageAt(root *os.Root, id string) (*os.File, func(bool), error) {
	if err := createStageMarker(root, id, false); err != nil {
		return nil, nil, err
	}
	f, err := root.OpenFile(id, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		_ = root.Remove(stageMarkerName(id))
		return nil, nil, err
	}
	return f, func(keep bool) {
		_ = f.Close()
		if !keep {
			if err := removeStageObject(root, id); err != nil {
				return
			}
		}
		_ = root.Remove(stageMarkerName(id))
	}, nil
}
func removeStageObject(root *os.Root, id string) error {
	if !validStageID(id) {
		return errors.New("invalid private staging ID")
	}
	info, err := root.Lstat(id)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("not deleting abnormal private staging entry")
	}
	return root.Remove(id)
}
func (a *App) openStaged(id string, want transfer.File) (*os.File, error) {
	if !validStageID(id) {
		return nil, errors.New("invalid staged file reference")
	}
	a.mu.Lock()
	st, ok := a.disk.Stages[id]
	a.mu.Unlock()
	if !ok || st.ID != id || st.Path != want.Path || st.Size != want.Size || st.SHA256 != want.SHA256 {
		return nil, errors.New("staged file no longer matches the offer")
	}
	root, err := a.stageRoot()
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := root.Lstat(id)
	if err != nil || !info.Mode().IsRegular() || info.Size() != want.Size {
		return nil, errors.New("staged file missing or changed; select the source again")
	}
	f, err := root.Open(id)
	if err != nil {
		return nil, err
	}
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) || !opened.Mode().IsRegular() || opened.Size() != want.Size {
		f.Close()
		return nil, errors.New("staged file changed while opening")
	}
	return f, nil
}

// discardUnusedStages is never allowed to remove a user's source or any
// received file. It only removes app-owned private copies in the stage index,
// and preserves every copy referenced by an active or resumable job. A marker
// plus durable index update ensures cleanup can finish after interruption.
func (a *App) discardUnusedStages(ids []string) (int, int64, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	preserve := map[string]bool{}
	for _, j := range a.disk.Jobs {
		if !terminalJob(j.Status) {
			for _, id := range j.StageIDs {
				preserve[id] = true
			}
		}
	}
	root, err := a.stageRoot()
	if err != nil {
		return 0, 0, err
	}
	defer root.Close()
	removed := map[string]Stage{}
	for _, id := range ids {
		if preserve[id] || !validStageID(id) {
			continue
		}
		st, ok := a.disk.Stages[id]
		if !ok || st.ID != id {
			continue
		}
		if err = createStageMarker(root, id, true); err != nil {
			break
		}
		removed[id] = st
		delete(a.disk.Stages, id)
	}
	if len(removed) == 0 {
		return 0, 0, err
	}
	if err != nil {
		for id, s := range removed {
			a.disk.Stages[id] = s
			_ = root.Remove(stageMarkerName(id))
		}
		return 0, 0, err
	}
	if err = a.saveLocked(); err != nil {
		for id, s := range removed {
			a.disk.Stages[id] = s
			_ = root.Remove(stageMarkerName(id))
		}
		return 0, 0, err
	}
	n := 0
	var space int64
	for id, s := range removed {
		if e := removeStageObject(root, id); e != nil {
			if err == nil {
				err = e
			}
			continue
		}
		n++
		space += s.Size
		if e := root.Remove(stageMarkerName(id)); e != nil && !errors.Is(e, os.ErrNotExist) && err == nil {
			err = e
		}
	}
	return n, space, err
}

// clearFinishedStaging is explicit user cleanup. Unsubmitted uploads (drafts)
// and every active/resumable transfer are preserved even if an ID was also
// used by a completed transfer.
func (a *App) clearFinishedStaging() (int, int64, error) {
	a.mu.Lock()
	picked := map[string]bool{}
	for _, j := range a.disk.Jobs {
		if terminalJob(j.Status) {
			for _, id := range j.StageIDs {
				picked[id] = true
			}
		}
	}
	a.mu.Unlock()
	ids := make([]string, 0, len(picked))
	for id := range picked {
		ids = append(ids, id)
	}
	return a.discardUnusedStages(ids)
}

// cleanStagingAfterRestart runs with the single-instance receiver lock and
// before any intake/worker starts. Only cryptographically opaque ID + exact
// app-owned marker + private index agreement authorize cleanup. Unknown files,
// invalid markers, links, all indexed drafts, and paused jobs are untouched.
func (a *App) cleanStagingAfterRestart() error {
	root, err := a.stageRoot()
	if err != nil {
		return err
	}
	defer root.Close()
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	a.mu.Lock()
	defer a.mu.Unlock()
	for {
		entries, readErr := dir.ReadDir(128)
		for _, e := range entries {
			name := e.Name()
			if !strings.HasPrefix(name, stageMarkerPrefix) || !strings.HasSuffix(name, stageMarkerSuffix) {
				continue
			}
			id := strings.TrimSuffix(strings.TrimPrefix(name, stageMarkerPrefix), stageMarkerSuffix)
			if !validStageID(id) || !verifyStageMarker(root, id) {
				continue
			}
			if _, indexed := a.disk.Stages[id]; !indexed {
				// A referenced-but-unindexed ID is inconsistent state. Preserve
				// its data for recovery instead of guessing it can be discarded.
				used := false
				for _, j := range a.disk.Jobs {
					if terminalJob(j.Status) {
						continue
					}
					for _, ref := range j.StageIDs {
						if ref == id {
							used = true
							break
						}
					}
					if used {
						break
					}
				}
				if used {
					continue
				}
				if err = removeStageObject(root, id); err != nil {
					return err
				}
			}
			if err = root.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return readErr
		}
	}
	return nil
}

func (a *App) reserveStage(bytes int64, count int) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if count < 1 || bytes < 0 || a.stageActive >= 4 || len(a.disk.Stages)+a.stageReservedCount+count > 10000 {
		return errors.New("private staging capacity reached")
	}
	total := a.stageReservedBytes
	for _, s := range a.disk.Stages {
		if s.Size < 0 || s.Size > maxStage || total > maxStagedBytes-s.Size {
			return errors.New("private staging capacity reached")
		}
		total += s.Size
	}
	if bytes > maxStagedBytes-total {
		return errors.New("private staging size limit reached")
	}
	free, err := transfer.AvailableBytes(filepath.Join(a.cfg.StateDir, "staging"))
	if err != nil {
		return errors.New("cannot confirm available staging space")
	}
	need := uint64(bytes) + uint64(a.stageReservedBytes) + stageCushion
	if free < need {
		return fmt.Errorf("not enough private storage to stage files (keep at least %d MiB free)", stageCushion>>20)
	}
	a.stageActive++
	a.stageReservedBytes += bytes
	a.stageReservedCount += count
	return nil
}
func (a *App) releaseStage(bytes int64, count int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.stageActive--
	a.stageReservedBytes -= bytes
	a.stageReservedCount -= count
}

// Deadline is refreshed while data flows, so an abandoned local upload cannot
// hold one of the limited staging slots indefinitely.
type stageDeadlineReader struct {
	io.Reader
	refresh func(time.Time) error
	next    time.Time
}

func (r *stageDeadlineReader) Read(buf []byte) (int, error) {
	now := time.Now()
	if now.After(r.next) {
		_ = r.refresh(now.Add(45 * time.Second))
		r.next = now.Add(time.Second)
	}
	return r.Reader.Read(buf)
}
