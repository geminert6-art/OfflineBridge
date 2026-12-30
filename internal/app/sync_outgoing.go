package app

// Verified private folder staging, bounded transport batches and scoped push/pull.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"offlinebridge/internal/syncplan"
	"offlinebridge/internal/transfer"
	"time"
)

type pullWire struct {
	FilterDigest  string          `json:"filterDigest,omitempty"`
	Auto          *AutoSendPermit `json:"auto,omitempty"`
	ReturnGrantID string          `json:"returnGrantId"`
	GrantID       string          `json:"grantId,omitempty"`
	Name          string          `json:"name"`
	Paths         []syncplan.File `json:"paths"`
}

func (a *App) handleSyncPull(w http.ResponseWriter, r *http.Request, peerID string) {
	var in pullWire
	if err := readJSON(w, r, &in); err != nil {
		fail(w, 400, err)
		return
	}
	p, ok := a.profileByName(peerID, in.Name)
	if !ok || in.GrantID != p.ID {
		fail(w, 403, errors.New("matching current authorized sync folder required"))
		return
	}
	if e := profileMatchesFilter(p, in.FilterDigest); e != nil {
		fail(w, 403, e)
		return
	}
	if !validGrantWire(in.ReturnGrantID) {
		fail(w, 400, errors.New("a valid return folder grant is required"))
		return
	}
	if in.ReturnGrantID != p.RemoteGrantID {
		fail(w, 403, errRemoteLineage)
		return
	}
	scoped, done, ok := a.beginProfileRequest(p.ID, in.Auto != nil, w, r)
	if !ok {
		fail(w, 409, errors.New("folder permission is closing or busy"))
		return
	}
	defer done()
	a.syncGate.RLock()
	defer a.syncGate.RUnlock()
	if live, e := a.activeGrant(p.ID); e != nil || live.RemoteGrantID != in.ReturnGrantID || live.FilterDigest != p.FilterDigest || scoped.Err() != nil {
		fail(w, 409, errors.New("folder permission changed"))
		return
	}
	if len(in.Paths) < 1 || len(in.Paths) > transfer.MaxFiles {
		fail(w, 400, errors.New("invalid selection"))
		return
	}
	// Every requested file must match live content within this explicitly shared root.
	selected := syncplan.Snapshot{}
	for _, f := range in.Paths {
		if _, ok := selected[f.Path]; ok {
			fail(w, 400, errors.New("duplicate requested path"))
			return
		}
		selected[f.Path] = f
	}
	if err := profileValidSnapshot(p, selected); err != nil {
		fail(w, 400, errors.New("invalid or excluded shared file selection"))
		return
	}
	end, ok := a.admitIndex(p.ID)
	if !ok {
		fail(w, 429, errors.New("folder is already busy"))
		return
	}
	defer end()
	ctx, stop := beginSyncWork(scoped, w, folderWorkBudget)
	defer stop()
	lease, finish, e := a.beginSyncLease(ctx, p.ID)
	if e != nil {
		fail(w, 409, e)
		return
	}
	defer finish()
	var job SendJob
	var err error
	if in.Auto == nil {
		job, err = a.queueGrantFiles(lease, p, in.Paths, in.ReturnGrantID)
	} else {
		var reply AutoSendPermit
		if reply, err = a.authorizeAutoPull(p, peerID, in.ReturnGrantID, in.Auto, in.Paths); err != nil {
			fail(w, 403, errors.New("automatic return transfer is not authorized"))
			return
		}
		job, err = a.queueAutoGrantFiles(lease, p, in.Paths, in.ReturnGrantID, reply)
	}
	if err != nil {
		if errors.Is(lease.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
			fail(w, 409, errSyncWorkTimeout)
		} else {
			fail(w, 409, errors.New("shared files changed or could not be safely queued"))
		}
		return
	}
	writeJSON(w, 202, map[string]string{"id": job.ID, "status": job.Status})
}

func (a *App) stageProfileFiles(ctx context.Context, p Profile, files []syncplan.File) ([]string, error) {
	if _, e := a.activeGrant(p.ID); e != nil {
		return nil, e
	}
	filter, e := profileFilter(p)
	if e != nil {
		return nil, e
	}
	var total int64
	for _, f := range files {
		if e := filter.CheckPaths(f.Path); e != nil {
			return nil, e
		}
		if f.Size < 0 || f.Size > maxStage || total > 128<<30-f.Size {
			return nil, errors.New("invalid staging size")
		}
		total += f.Size
	}
	if err := a.reserveStage(total, len(files)); err != nil {
		return nil, err
	}
	defer a.releaseStage(total, len(files))
	stagingRoot, e := a.stageRoot()
	if e != nil {
		return nil, e
	}
	defer stagingRoot.Close()
	ids := []string{}
	group := randomID()
	stages := make([]Stage, 0, len(files))
	scratch := make([]byte, 256<<10)
	success := false
	finalize := make([]func(bool), 0, len(files))
	defer func() {
		for _, done := range finalize {
			done(success)
		}
	}()
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if _, ok := a.id.Peer(p.PeerID); !ok {
			return nil, errors.New("peer revoked")
		}
		if !safeRel(file.Path) || file.Size < 0 || file.Size > maxStage {
			return nil, errors.New("unsafe file")
		}
		src, err := syncplan.OpenCurrentBound(p.Root, p.RootIdentity, file)
		if err != nil {
			return nil, err
		}
		id := randomID()
		out, done, err := createStageAt(stagingRoot, id)
		if err != nil {
			src.Close()
			return nil, err
		}
		finalize = append(finalize, done)
		s := Stage{ID: id, Path: file.Path, Size: file.Size, SHA256: file.SHA256, Group: group, CreatedAt: time.Now()}
		stages = append(stages, s)
		h := sha256.New()
		n, err := copyContextBuffer(ctx, io.MultiWriter(out, h), io.LimitReader(src, file.Size+1), scratch)
		if err == nil {
			err = syncplan.ConfirmCurrentBound(p.Root, p.RootIdentity, file, src)
		}
		src.Close()
		if e := out.Sync(); err == nil {
			err = e
		}
		if e := out.Close(); err == nil {
			err = e
		}
		if e := ctx.Err(); e != nil {
			return nil, e
		}
		if err != nil || n != file.Size || hex.EncodeToString(h.Sum(nil)) != file.SHA256 {
			return nil, errors.New("file changed during staging")
		}
		ids = append(ids, id)
	}
	a.mu.Lock()
	if e := ctx.Err(); e != nil {
		a.mu.Unlock()
		return nil, e
	}
	for _, s := range stages {
		a.disk.Stages[s.ID] = s
	}
	err := a.saveLocked()
	if err != nil {
		for _, s := range stages {
			delete(a.disk.Stages, s.ID)
		}
	}
	a.mu.Unlock()
	if err != nil {
		return nil, err
	}
	success = true
	return ids, nil
}

func copyContext(ctx context.Context, dst io.Writer, src io.Reader) (int64, error) {
	return copyContextBuffer(ctx, dst, src, make([]byte, 256<<10))
}

func copyContextBuffer(ctx context.Context, dst io.Writer, src io.Reader, buf []byte) (int64, error) {
	var n int64
	for {
		if err := ctx.Err(); err != nil {
			return n, err
		}
		r, re := src.Read(buf)
		if r > 0 {
			w, we := dst.Write(buf[:r])
			n += int64(w)
			if we != nil {
				return n, we
			}
			if w != r {
				return n, io.ErrShortWrite
			}
		}
		if re == io.EOF {
			return n, nil
		}
		if re != nil {
			return n, re
		}
		if r == 0 {
			return n, io.ErrNoProgress
		}
	}
}

func (a *App) cleanupFreshStages(ids []string) { _, _, _ = a.discardUnusedStages(ids) }

func splitSyncBatches(files []syncplan.File) [][]syncplan.File {
	var out [][]syncplan.File
	var batch []syncplan.File
	var bytesN int64
	meta, wire := 0, 0
	for _, f := range files {
		m := len(f.Path) + len(f.SHA256)
		// encoding/json may expand one ampersand into six wire bytes. The
		// offered path also appears as the ancestor key and ancestor File.Path.
		quoted, _ := json.Marshal(f.Path)
		oneWire := 3*len(quoted) + 400
		// Use a transport-safe metadata envelope; leave headroom and avoid
		// repeated full-manifest validation while constructing large batches.
		if len(batch) > 0 && (len(batch) >= transfer.MaxFiles || bytesN > transfer.MaxOfferSize-f.Size || meta+m > 240<<10 || wire+oneWire > 3<<20) {
			out = append(out, batch)
			batch = nil
			bytesN = 0
			meta, wire = 0, 0
		}
		batch = append(batch, f)
		bytesN += f.Size
		meta += m
		wire += oneWire
	}
	if len(batch) > 0 {
		out = append(out, batch)
	}
	return out
}

func (a *App) queueGrantFiles(ctx context.Context, p Profile, files []syncplan.File, remoteGrant string) (SendJob, error) {
	// Caller holds syncGate.RLock, so remove/revoke cannot switch grants
	// between stage and admission. Metadata in persisted SendJob retains ID.
	ancestors, e := a.senderAncestors(p, files)
	if e != nil {
		return SendJob{}, e
	}
	j, ok, e := a.pendingGrantJob(ctx, p, remoteGrant, files, ancestors, nil)
	if e != nil {
		return SendJob{}, e
	}
	if ok {
		return j, nil
	}
	ids, e := a.stageProfileFiles(ctx, p, files)
	if e != nil {
		return SendJob{}, e
	}
	if e = ctx.Err(); e != nil {
		a.cleanupFreshStages(ids)
		return SendJob{}, e
	}
	job, e := a.newSendSync(p.PeerID, ids, "", p.Name, nil, remoteGrant, ancestors, nil)
	if e != nil {
		a.cleanupFreshStages(ids)
	}
	return job, e
}

// queueAutoGrantFiles is a local effect; its caller holds syncGate.RLock and
// already checked the session/consent. Recheck before staging, and again in
// sender admission. An auto queue cannot silently consume a manual offer.
func (a *App) queueAutoGrantFiles(ctx context.Context, p Profile, files []syncplan.File, remoteGrant string, permit AutoSendPermit) (SendJob, error) {
	selection := make([]transfer.File, len(files))
	for i, f := range files {
		selection[i] = transfer.File{Path: f.Path, Size: f.Size, SHA256: f.SHA256}
	}
	if e := a.checkAutoSend(p.ID, p.PeerID, remoteGrant, &permit, selection); e != nil {
		return SendJob{}, e
	}
	ancestors, e := a.senderAncestors(p, files)
	if e != nil {
		return SendJob{}, e
	}
	existing, ok, e := a.pendingGrantJob(ctx, p, remoteGrant, files, ancestors, &permit)
	if e != nil {
		return SendJob{}, e
	}
	if ok {
		return existing, nil
	}
	ids, e := a.stageProfileFiles(ctx, p, files)
	if e != nil {
		return SendJob{}, e
	}
	if e = ctx.Err(); e != nil {
		a.cleanupFreshStages(ids)
		return SendJob{}, e
	}
	j, e := a.newSendSync(p.PeerID, ids, "", p.Name, nil, remoteGrant, ancestors, &permit)
	if e != nil {
		a.cleanupFreshStages(ids)
	}
	return j, e
}

func (a *App) applySync(id, planID string) (map[string]any, error) {
	v, e := a.consumePreview(planID, id)
	if e != nil {
		return nil, e
	}
	if v.OfferID != "" {
		return nil, errors.New("use incoming review")
	}
	ctx, cancel := context.WithTimeout(a.opContext(), 5*time.Minute)
	defer cancel()
	lease, finish, e := a.beginSyncLease(ctx, id)
	if e != nil {
		return nil, e
	}
	defer finish()
	ctx = lease
	p, remote, actions, e := a.revalidateManualPlan(ctx, id, v)
	if e != nil {
		return nil, e
	}
	outgoing, incoming := []syncplan.File{}, []syncplan.File{}
	for _, act := range actions {
		switch act.Kind {
		case syncplan.KindSend:
			if act.Local != nil {
				outgoing = append(outgoing, *act.Local)
			}
		case syncplan.KindReceive:
			if act.Remote != nil {
				incoming = append(incoming, *act.Remote)
			}
		case syncplan.KindConflict:
			if act.Local != nil && act.Remote != nil {
				outgoing = append(outgoing, *act.Local)
				incoming = append(incoming, *act.Remote)
			}
		}
	}
	result := map[string]any{"outgoing": len(outgoing), "incoming": len(incoming), "status": "reviewed"}
	sends, pulls := []string{}, []string{}
	for _, batch := range splitSyncBatches(outgoing) {
		a.syncGate.RLock()
		_, e = a.activeGrant(id)
		var job SendJob
		if e == nil {
			job, e = a.queueGrantFiles(ctx, p, batch, remote.GrantID)
		}
		a.syncGate.RUnlock()
		if e != nil {
			return result, syncWorkFailure(ctx, e)
		}
		sends = append(sends, job.ID)
		result["sendIds"] = sends
		result["sendId"] = sends[0]
	}
	a.mu.Lock()
	addr := a.disk.Addresses[p.PeerID]
	a.mu.Unlock()
	for _, batch := range splitSyncBatches(incoming) {
		if e = ctx.Err(); e != nil {
			return result, syncWorkFailure(ctx, e)
		}
		a.syncGate.RLock()
		_, e = a.activeGrant(id)
		a.syncGate.RUnlock()
		if e != nil {
			return result, e
		}
		c := a.syncWorkClient(p.PeerID)
		var reply map[string]string
		e = peerJSON(ctx, c, addr, "POST", "/v1/sync/pull", pullWire{Name: p.Name, GrantID: remote.GrantID, ReturnGrantID: p.ID, Paths: batch, FilterDigest: p.FilterDigest}, &reply)
		c.CloseIdleConnections()
		if e != nil {
			return result, syncPeerWaitFailure(ctx, e)
		}
		pulls = append(pulls, reply["id"])
		result["pullIds"] = pulls
		result["pullId"] = pulls[0]
	}
	return result, nil
}

// Return an already admitted equivalent job only while the source files and
// both grants still match. This prevents duplicate jobs after a lost response
// without turning an old immutable staging file into a public history API.
func (a *App) pendingGrantJob(ctx context.Context, p Profile, remoteID string, files []syncplan.File, ancestors map[string]*syncplan.File, perm *AutoSendPermit) (SendJob, bool, error) {
	want := map[string]syncplan.File{}
	filter, e := profileFilter(p)
	if e != nil {
		return SendJob{}, false, e
	}
	for _, f := range files {
		if e := filter.CheckPaths(f.Path); e != nil {
			return SendJob{}, false, e
		}
		want[f.Path] = f
	}
	a.mu.Lock()
	var found SendJob
	ok := false
	for _, j := range a.disk.Jobs {
		if !equalAncestors(j.Ancestors, ancestors) || (j.Auto == nil) != (perm == nil) || perm != nil && (j.Auto.SessionID != perm.SessionID || j.Auto.SourceEpoch != perm.SourceEpoch || j.Auto.TargetEpoch != perm.TargetEpoch) || j.ProfileID != p.ID || j.PeerID != p.PeerID || j.RemoteGrantID != remoteID || j.FilterDigest != p.FilterDigest || terminalJob(j.Status) || len(j.Files) != len(files) {
			continue
		}
		same := true
		for _, actual := range j.Files {
			f, yes := want[actual.Path]
			if !yes || f.Size != actual.Size || f.SHA256 != actual.SHA256 {
				same = false
				break
			}
		}
		if same {
			found = j.SendJob
			ok = true
			break
		}
	}
	a.mu.Unlock()
	if !ok {
		return SendJob{}, false, nil
	}
	for _, f := range files {
		got, e := syncplan.CurrentBound(ctx, p.Root, p.RootIdentity, f.Path)
		if e != nil {
			return SendJob{}, false, e
		}
		if !fileEqual(got, &f) {
			return SendJob{}, false, errors.New("requested source changed since earlier transfer")
		}
	}
	return found, true, nil
}

// Re-derive a previously reviewed, complete manual plan. A noise-only
// change in either directory still requires a refreshed review. Callers must
// carry a cancellable profile lease; no local read gate is held across TLS.
func (a *App) revalidateManualPlan(ctx context.Context, id string, v syncPreview) (Profile, compareAnswer, []syncplan.Action, error) {
	a.syncGate.RLock()
	p, e := a.activeGrant(id)
	a.syncGate.RUnlock()
	if e != nil {
		return Profile{}, compareAnswer{}, nil, e
	}
	if !validGrantWire(v.RemoteGrant) || p.RemoteGrantID != v.RemoteGrant || p.FilterDigest != v.FilterDigest {
		return Profile{}, compareAnswer{}, nil, errRemoteLineage
	}
	if _, e = a.remotePolicy(ctx, p); e != nil {
		return Profile{}, compareAnswer{}, nil, e
	}
	a.syncGate.RLock()
	live, e := a.activeGrant(id)
	if e == nil && (live.FilterDigest != p.FilterDigest || live.RemoteGrantID != p.RemoteGrantID) {
		e = errRemoteLineage
	}
	var local syncplan.Snapshot
	if e == nil {
		e = a.withPreviewRevision(p, v, func() error { return nil })
	}
	if e == nil {
		end, ok := a.admitIndex(id)
		if !ok {
			e = errors.New("folder is already indexing")
		} else {
			local, e = scanGranted(ctx, p)
			end()
		}
	}
	a.syncGate.RUnlock()
	if e != nil {
		return Profile{}, compareAnswer{}, nil, e
	}
	if !validGrantWire(v.RemoteGrant) || v.RemoteGrant != p.RemoteGrantID {
		return Profile{}, compareAnswer{}, nil, errRemoteLineage
	}
	remote, e := a.remoteCompare(ctx, p, local, v.RemoteGrant)
	if e != nil {
		return Profile{}, compareAnswer{}, nil, e
	}
	lo, e := syncplan.Fingerprint(local)
	if e != nil {
		return Profile{}, compareAnswer{}, nil, e
	}
	ro, e := syncplan.Fingerprint(remote.Files)
	if e != nil {
		return Profile{}, compareAnswer{}, nil, e
	}
	if lo != v.LocalDigest || ro != v.RemoteDigest {
		return Profile{}, compareAnswer{}, nil, errors.New("folders changed after review; preview again")
	}
	base, e := a.readBaseline(p)
	if e != nil {
		return Profile{}, compareAnswer{}, nil, e
	}
	bo, e := syncplan.Fingerprint(base)
	if e != nil {
		return Profile{}, compareAnswer{}, nil, e
	}
	if bo != v.BaseDigest {
		return Profile{}, compareAnswer{}, nil, errors.New("shared folder history changed after review; preview again")
	}
	actions, e := syncplan.Plan(base, local, remote.Files)
	if e != nil {
		return Profile{}, compareAnswer{}, nil, e
	}
	if e = a.withPreviewRevision(p, v, func() error { return nil }); e != nil {
		return Profile{}, compareAnswer{}, nil, e
	}
	return p, remote, actions, nil
}
