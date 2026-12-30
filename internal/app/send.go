package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strconv"
	"time"

	"offlinebridge/internal/syncplan"
	"offlinebridge/internal/transfer"
)

func safeRel(path string) bool { return transfer.ValidatePath(path) == nil }
func (a *App) handleStage(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("name")
	group := r.URL.Query().Get("group")
	size, err := strconv.ParseInt(r.URL.Query().Get("size"), 10, 64)
	if !safeRel(path) || len(group) > 100 || err != nil || size < 0 || size > maxStage || r.ContentLength != size {
		fail(w, 400, errors.New("invalid file path, size or length"))
		return
	}
	if err := a.reserveStage(size, 1); err != nil {
		fail(w, 429, err)
		return
	}
	defer a.releaseStage(size, 1)
	id := randomID()
	f, finishStage, err := a.createStageFile(id)
	if err != nil {
		fail(w, 500, errors.New("cannot create private staging file"))
		return
	}
	successful := false
	defer func() { finishStage(successful) }()
	h := sha256.New()
	// Exactly Content-Length bytes. No allocation proportional to the file.
	ctrl := http.NewResponseController(w)
	defer ctrl.SetReadDeadline(time.Time{})
	body := &stageDeadlineReader{Reader: http.MaxBytesReader(w, r.Body, size), refresh: ctrl.SetReadDeadline}
	n, err := io.Copy(io.MultiWriter(f, h), body)
	if err != nil || n != size {
		fail(w, 400, errors.New("file transfer to staging failed or incomplete"))
		return
	}
	if err = f.Sync(); err != nil {
		fail(w, 507, errors.New("storage unavailable"))
		return
	}
	if err = f.Close(); err != nil {
		fail(w, 507, errors.New("storage unavailable"))
		return
	}
	st := Stage{ID: id, Path: path, Size: size, SHA256: hex.EncodeToString(h.Sum(nil)), Group: group, CreatedAt: time.Now()}
	a.mu.Lock()
	a.disk.Stages[id] = st
	err = a.saveLocked()
	if err != nil {
		delete(a.disk.Stages, id)
	}
	a.mu.Unlock()
	if err != nil {
		fail(w, 507, errors.New("could not persist staged file"))
		return
	}
	successful = true
	writeJSON(w, 201, st)
}
func (a *App) newSend(peer string, stageIDs []string, sourceRoot, profile string, files []transfer.File, remoteGrant ...string) (SendJob, error) {
	// Ordinary offers carry no lineage and never masquerade as sync.
	return a.newSendWithPermit(peer, stageIDs, sourceRoot, profile, files, nil, nil, remoteGrant...)
}

// newSendSync admits one frozen outgoing selection. Its exact prior common
// ancestry matters as much as its bytes for safe receiver-side reconciliation:
// neither an unrelated later comparison nor a retry may reinterpret that offer.
func (a *App) newSendSync(peer string, stageIDs []string, sourceRoot, profile string, files []transfer.File, remoteGrant string, ancestors map[string]*syncplan.File, auto *AutoSendPermit) (SendJob, error) {
	if profile == "" {
		return SendJob{}, errors.New("folder profile is required for a sync offer")
	}
	return a.newSendWithPermit(peer, stageIDs, sourceRoot, profile, files, auto, ancestors, remoteGrant)
}

func validateSendAncestors(files []transfer.File, ancestors map[string]*syncplan.File) error {
	if len(files) == 0 || len(files) > transfer.MaxFiles || ancestors == nil || len(ancestors) != len(files) {
		return errors.New("folder offer lacks exact common-ancestor metadata; preview again")
	}
	present := make(syncplan.Snapshot, len(ancestors))
	seen := make(map[string]bool, len(files))
	for _, f := range files {
		if err := transfer.ValidatePath(f.Path); err != nil {
			return err
		}
		base, ok := ancestors[f.Path]
		if !ok || seen[f.Path] {
			return errors.New("folder offer lacks exact common-ancestor metadata for each unique selected path")
		}
		seen[f.Path] = true
		if base != nil {
			present[f.Path] = *base
		}
	}
	if e := syncplan.Validate(present); e != nil {
		return fmt.Errorf("invalid folder offer ancestry: %w", e)
	}
	return nil
}
func cloneSendAncestors(src map[string]*syncplan.File) map[string]*syncplan.File {
	if src == nil {
		return nil
	}
	dst := make(map[string]*syncplan.File, len(src))
	for p, b := range src {
		if b == nil {
			dst[p] = nil
			continue
		}
		v := *b
		dst[p] = &v
	}
	return dst
}

// Missing private copies are a definite pre-admission failure. The local
// API can identify only the missing selected handles and preserve the rest
// of the user's draft, instead of blindly restaging after an ambiguous send.
type missingStagesError struct{ ids []string }

func (e *missingStagesError) Error() string {
	return "one or more private staged files are missing"
}

func (a *App) stagedManifestLocked(ids []string) ([]transfer.File, error) {
	if len(ids) == 0 || len(ids) > transfer.MaxFiles {
		return nil, errors.New("invalid staged file selection size")
	}
	files := make([]transfer.File, 0, len(ids))
	var missing []string
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if !validStageID(id) || seen[id] {
			return nil, errors.New("invalid staged file selection")
		}
		seen[id] = true
		s, ok := a.disk.Stages[id]
		if !ok {
			missing = append(missing, id)
			continue
		}
		if s.ID != id {
			return nil, errors.New("inconsistent private staged file")
		}
		files = append(files, transfer.File{Path: s.Path, Size: s.Size, SHA256: s.SHA256})
	}
	if len(missing) != 0 {
		return nil, &missingStagesError{ids: missing}
	}
	return transfer.ValidateManifest(files)
}

func (a *App) newSendWithPermit(peer string, stageIDs []string, sourceRoot, profile string, files []transfer.File, permit *AutoSendPermit, ancestors map[string]*syncplan.File, remoteGrant ...string) (SendJob, error) {
	if _, ok := a.id.Peer(peer); !ok {
		return SendJob{}, errors.New("pair device first")
	}
	if sourceRoot != "" {
		return SendJob{}, errors.New("send requires a privately staged selection")
	}
	if len(stageIDs) == 0 {
		return SendJob{}, errors.New("select files")
	}
	if profile == "" && (ancestors != nil || permit != nil || len(remoteGrant) != 0) {
		return SendJob{}, errors.New("folder metadata is not allowed on an ordinary transfer")
	}
	if profile != "" && ancestors == nil {
		return SendJob{}, errors.New("folder transfer needs its exact reviewed common ancestor; preview again")
	}
	// Neither stored job nor its immutable wire fields may share mutable
	// memory with a caller. Validate this snapshot against private stages.
	ancestors = cloneSendAncestors(ancestors)
	if permit != nil {
		p := *permit
		permit = &p
	}
	var autoProfile string
	var authorized []transfer.File
	if permit != nil {
		if profile == "" || len(remoteGrant) != 1 || !validPermit(permit) {
			return SendJob{}, errors.New("a valid bilateral automatic folder permission is required")
		}
		// Never call checkAutoSend under app.mu; it obtains a fresh root/grant
		// snapshot then checks the independent, short-lived session.
		a.mu.Lock()
		for _, p := range a.disk.Profiles {
			if p.Enabled && p.PeerID == peer && p.Name == profile {
				autoProfile = p.ID
				break
			}
		}
		var err error
		authorized, err = a.stagedManifestLocked(stageIDs)
		a.mu.Unlock()
		if err != nil {
			return SendJob{}, err
		}
		if err = a.checkAutoSend(autoProfile, peer, remoteGrant[0], permit, authorized); err != nil {
			return SendJob{}, err
		}
	}
	a.mu.Lock()
	if _, ok := a.id.Peer(peer); !ok || a.ctx.Err() != nil {
		a.mu.Unlock()
		return SendJob{}, errors.New("device revoked or application closing")
	}
	outstanding, perPeer := 0, 0
	for _, j := range a.disk.Jobs {
		if !terminalJob(j.Status) {
			outstanding++
			if j.PeerID == peer {
				perPeer++
			}
		}
	}
	if outstanding >= 64 || perPeer >= 24 {
		a.mu.Unlock()
		return SendJob{}, errors.New("too many outstanding offers; finish or cancel some first")
	}
	if len(a.disk.Jobs) >= 5000 {
		a.mu.Unlock()
		return SendJob{}, errors.New("transfer history limit reached")
	}
	if !validAddress(a.disk.Addresses[peer]) {
		a.mu.Unlock()
		return SendJob{}, errors.New("paired device has no usable address; update it")
	}
	var validationErr error
	files, validationErr = a.stagedManifestLocked(stageIDs)
	if validationErr == nil && profile != "" {
		validationErr = validateSendAncestors(files, ancestors)
	}
	if validationErr != nil {
		a.mu.Unlock()
		return SendJob{}, validationErr
	}
	profileID, remoteGrantID, filterDigest := "", "", ""
	if profile != "" {
		if len(remoteGrant) != 1 || !validGrantWire(remoteGrant[0]) {
			a.mu.Unlock()
			return SendJob{}, errors.New("remote folder permission missing or changed; preview again")
		}
		remoteGrantID = remoteGrant[0]
		for _, p := range a.disk.Profiles {
			if p.Enabled && p.PeerID == peer && p.Name == profile && p.RemoteGrantID == remoteGrantID {
				filter, e := profileFilter(p)
				if e != nil {
					a.mu.Unlock()
					return SendJob{}, e
				}
				for _, f := range files {
					if e = filter.CheckPaths(f.Path); e != nil {
						a.mu.Unlock()
						return SendJob{}, e
					}
				}
				filterDigest = p.FilterDigest
				profileID = p.ID
				break
			}
		}
		if profileID == "" {
			a.mu.Unlock()
			return SendJob{}, errors.New("sync profile no longer active")
		}
	}
	if permit != nil {
		p := a.disk.Profiles[profileID]
		if profileID != autoProfile || modeOf(p) != "safe" || p.AutoEpoch != permit.SourceEpoch || len(authorized) != len(files) {
			a.mu.Unlock()
			return SendJob{}, errors.New("automatic folder permission changed; review again")
		}
		for i, f := range files {
			if f != authorized[i] {
				a.mu.Unlock()
				return SendJob{}, errors.New("staging changed during automatic admission")
			}
		}
	}
	job := SendJob{ID: randomID(), PeerID: peer, Auto: permit, Ancestors: ancestors, Status: "queued", Direction: "outgoing", Files: files, Progress: map[string]transfer.Progress{}, CreatedAt: time.Now(), UpdatedAt: time.Now(), StageIDs: append([]string(nil), stageIDs...), SourceRoot: sourceRoot, Profile: profile, ProfileID: profileID, RemoteGrantID: remoteGrantID, FilterDigest: filterDigest}
	a.disk.Jobs[job.ID] = diskJob{SendJob: job, StageIDs: job.StageIDs, SourceRoot: sourceRoot}
	err := a.saveLocked()
	if err != nil {
		delete(a.disk.Jobs, job.ID)
	}
	a.mu.Unlock()
	if err != nil {
		return SendJob{}, err
	}
	a.launchSend(job.ID)
	// The returned view is useful for action responses and deduplication,
	// but its ancestry must never mutate the underlying persisted job.
	job.Ancestors = cloneSendAncestors(job.Ancestors)
	if job.Auto != nil {
		p := *job.Auto
		job.Auto = &p
	}
	return job, nil
}
func (a *App) updateJob(id string, fn func(*diskJob)) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	d, ok := a.disk.Jobs[id]
	if !ok {
		return errors.New("transfer not found")
	}
	if terminalJob(d.Status) {
		return nil
	}
	prior := d
	fn(&d)
	d.UpdatedAt = time.Now()
	a.disk.Jobs[id] = d
	if err := a.saveLocked(); err != nil {
		a.disk.Jobs[id] = prior
		return err
	}
	return nil
}
func cloneProgress(p map[string]transfer.Progress) map[string]transfer.Progress {
	c := make(map[string]transfer.Progress, len(p))
	for k, v := range p {
		c[k] = v
	}
	return c
}

// UI reads immutable progress copies; do not marshal a map mutated by a worker.
// Durable transitions and occasional checkpoints matter, not a full-state
// fsync for every network packet: the receiver owns authoritative offsets.
func (a *App) publishSend(id, status, msg string, p map[string]transfer.Progress, durable bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	d, ok := a.disk.Jobs[id]
	if !ok {
		return errors.New("transfer not found")
	}
	if terminalJob(d.Status) {
		return nil
	}
	changed := d.Status != status || d.Error != msg
	if !changed && p == nil && !durable {
		return nil
	}
	prior := d
	d.Status = status
	d.Error = msg
	d.UpdatedAt = time.Now()
	if p != nil {
		d.Progress = cloneProgress(p)
	}
	a.disk.Jobs[id] = d
	if changed || durable {
		if err := a.saveLocked(); err != nil {
			a.disk.Jobs[id] = prior
			return err
		}
	}
	return nil
}

const maxRunningSends = 6
const maxRunningSendsPerPeer = 2

// Queued jobs are durable and scheduled fairly (by creation time), rather than
// being falsely marked failed when another peer's large transfers fill slots.
func (a *App) launchSend(id string) { a.pumpSends() }
func (a *App) pumpSends() {
	type work struct {
		id     string
		ctx    context.Context
		cancel context.CancelFunc
	}
	launch := []work{}
	a.mu.Lock()
	if a.ctx == nil || a.ctx.Err() != nil || len(a.running) >= maxRunningSends {
		a.mu.Unlock()
		return
	}
	perPeer := map[string]int{}
	for id := range a.running {
		if d, ok := a.disk.Jobs[id]; ok {
			perPeer[d.PeerID]++
		}
	}
	candidates := make([]diskJob, 0)
	for id, d := range a.disk.Jobs {
		if d.Status == "queued" {
			if _, busy := a.running[id]; !busy {
				candidates = append(candidates, d)
			}
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].CreatedAt.Equal(candidates[j].CreatedAt) {
			return candidates[i].ID < candidates[j].ID
		}
		return candidates[i].CreatedAt.Before(candidates[j].CreatedAt)
	})
	for _, d := range candidates {
		if len(a.running) >= maxRunningSends {
			break
		}
		if perPeer[d.PeerID] >= maxRunningSendsPerPeer {
			continue
		}
		ctx, cancel := context.WithCancel(a.ctx)
		a.running[d.ID] = cancel
		perPeer[d.PeerID]++
		launch = append(launch, work{d.ID, ctx, cancel})
		a.wg.Add(1)
	}
	a.mu.Unlock()
	for _, w := range launch {
		go func(w work) {
			defer a.wg.Done()
			err := a.runSend(w.ctx, w.id)
			w.cancel()
			if err != nil {
				_ = a.publishSend(w.id, "paused", err.Error(), nil, true)
			}
			a.mu.Lock()
			delete(a.running, w.id)
			final := a.disk.Jobs[w.id]
			a.mu.Unlock()
			// Generated profile snapshots have no independent draft purpose.
			// Retain partial/resumable jobs; never delete user's shared originals.
			if terminalJob(final.Status) && final.ProfileID != "" {
				_, _, _ = a.discardUnusedStages(final.StageIDs)
			}
			a.pumpSends()
		}(w)
	}
}
func (a *App) getJob(id string) (diskJob, string, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	j, ok := a.disk.Jobs[id]
	return j, a.disk.Addresses[j.PeerID], ok
}

type peerHTTPError struct {
	Code    int
	Message string
}

func (e *peerHTTPError) Error() string { return fmt.Sprintf("peer returned %d: %s", e.Code, e.Message) }
func permanentPeerError(err error) bool {
	var e *peerHTTPError
	if errors.As(err, &e) {
		switch e.Code {
		case 400, 401, 403, 404, 405, 410, 413, 422:
			return true
		}
	}
	return false
}
func (a *App) remoteOffer(ctx context.Context, c *http.Client, address string, j diskJob, pending *transfer.Offer) (transfer.Offer, error) {
	var out transfer.Offer
	if !validAddress(address) {
		return out, errors.New("peer address not available")
	}
	if j.RemoteID == "" {
		err := peerJSON(ctx, c, address, "POST", "/v1/offer", offerWire{Files: j.Files, Profile: j.Profile, GrantID: j.RemoteGrantID, SourceGrantID: j.ProfileID, Auto: j.Auto, Ancestors: j.Ancestors, ClientID: j.ID, FilterDigest: j.FilterDigest}, &out)
		if err != nil {
			return out, err
		}
		if out.PeerID != a.id.Local().ID {
			return out, errors.New("receiver returned mismatching offer identity")
		}
		if err = validateRemoteOffer(j, out); err != nil {
			return out, err
		}
		if err = a.updateJob(j.ID, func(d *diskJob) { d.RemoteID = out.ID; d.Status = "waiting"; d.Error = "" }); err != nil {
			return out, err
		}
		return out, nil
	}
	if !validOfferID(j.RemoteID) {
		return out, errors.New("invalid saved receiver ID")
	}
	route := "/v1/offer/" + j.RemoteID
	wait := pending != nil && pending.ID == j.RemoteID && pending.Status == transfer.StatusPending && pending.PeerID == a.id.Local().ID
	if wait {
		route += "?wait=pending"
	}
	err := peerJSON(ctx, c, address, "GET", route, nil, &out)
	if err != nil {
		return out, err
	}
	if out.ID != j.RemoteID || out.PeerID != a.id.Local().ID {
		return out, errors.New("receiver returned mismatching offer identity")
	}
	// An abbreviated response may say only that the *already validated*
	// pending offer is still pending. It cannot grant permission to send,
	// change an offset, or claim success. Every other state requires the full
	// authoritative manifest/progress, including responses from older peers.
	if wait && out.Status == transfer.StatusPending && out.Files == nil && out.Progress == nil && out.CreatedAt.IsZero() && out.UpdatedAt.IsZero() {
		return *pending, nil
	}
	return out, nil
}
func (a *App) sendGuard(ctx context.Context, id string) (diskJob, string, int, error) {
	if err := ctx.Err(); err != nil {
		return diskJob{}, "", 0, err
	}
	a.mu.Lock()
	j, ok := a.disk.Jobs[id]
	addr := a.disk.Addresses[j.PeerID]
	rate := a.disk.Settings.SendLimitKiB
	var validProfile bool
	var profile Profile
	if j.Profile != "" {
		p, present := a.disk.Profiles[j.ProfileID]
		profile = p
		validProfile = present && p.Enabled && p.PeerID == j.PeerID && p.Name == j.Profile && p.RemoteGrantID == j.RemoteGrantID && validGrantWire(j.RemoteGrantID) && p.FilterDigest == j.FilterDigest
	}
	a.mu.Unlock()
	if !ok {
		return j, addr, rate, errors.New("outbound transfer no longer exists")
	}
	if terminalJob(j.Status) {
		return j, addr, rate, errors.New("outbound transfer is closed")
	}
	if _, ok = a.id.Peer(j.PeerID); !ok {
		return j, addr, rate, errors.New("device was revoked")
	}
	if j.SourceRoot != "" || len(j.StageIDs) != len(j.Files) {
		return j, addr, rate, errors.New("transfer does not have its original private staged selection")
	}
	if j.Profile != "" && !validProfile {
		return j, addr, rate, errors.New("folder permission changed; preview again")
	}
	if j.Profile != "" {
		filter, e := profileFilter(profile)
		if e != nil {
			return j, addr, rate, e
		}
		for _, f := range j.Files {
			if e = filter.CheckPaths(f.Path); e != nil {
				return j, addr, rate, e
			}
		}
	}
	if j.Profile != "" && (j.Ancestors == nil || len(j.Ancestors) != len(j.Files)) {
		return j, addr, rate, errors.New("legacy folder transfer lacks exact offered ancestry; cancel and preview again")
	}
	if j.Profile == "" && (j.Ancestors != nil || j.Auto != nil || j.RemoteGrantID != "" || j.ProfileID != "" || j.FilterDigest != "") {
		return j, addr, rate, errors.New("invalid folder metadata on ordinary transfer")
	}
	if j.Auto != nil {
		if err := a.checkAutoSend(j.ProfileID, j.PeerID, j.RemoteGrantID, j.Auto, j.Files); err != nil {
			return j, addr, rate, err
		}
	} else if j.ProfileID != "" {
		// A reused directory name is not the authorized filesystem object.
		// Even while streaming immutable staged data, stop on replacement.
		if _, err := a.activeGrant(j.ProfileID); err != nil {
			return j, addr, rate, err
		}
	}
	if !validAddress(addr) {
		return j, addr, rate, errors.New("paired device has no valid local address")
	}
	if rate != 0 && (rate < 64 || rate > 100000) {
		return j, addr, rate, errors.New("invalid saved transfer rate")
	}
	return j, addr, rate, nil
}
func retryBackoff(failures int) time.Duration {
	d := 250 * time.Millisecond
	for i := 1; i < failures && d < 8*time.Second; i++ {
		d *= 2
	}
	if d > 8*time.Second {
		d = 8 * time.Second
	}
	return d
}
func (a *App) runSend(ctx context.Context, id string) error {
	initial, _, _, err := a.sendGuard(ctx, id)
	if err != nil {
		return err
	}
	if initial.Profile != "" {
		if err = validateSendAncestors(initial.Files, initial.Ancestors); err != nil {
			return err
		}
	}
	client := a.peerClient(initial.PeerID)
	defer client.CloseIdleConnections()
	// Large verification has its own pinned transport and per-file context.
	finishClient := a.peerClient(initial.PeerID)
	finishClient.Timeout = 0
	if tr, ok := finishClient.Transport.(*http.Transport); ok {
		tr.ResponseHeaderTimeout = 0
	}
	defer finishClient.CloseIdleConnections()

	var snapshot, pendingSnapshot *transfer.Offer
	var snapshotAddr string
	var source *os.File
	cursor := -1
	sourceIndex := -1
	closeSource := func() {
		if source != nil {
			source.Close()
			source = nil
		}
		sourceIndex = -1
	}
	defer closeSource()
	refresh := func() { snapshot = nil; cursor = -1; closeSource() }
	var pacer sendPacer
	lastUI, lastDisk := time.Time{}, time.Time{}
	connectionFailures, progressFailures := 0, 0
	lastAck := map[string]int64{}
	for path, p := range initial.Progress {
		lastAck[path] = p.Offset
	}
	fileIndexes := make(map[string]int, len(initial.Files))
	for i, f := range initial.Files {
		fileIndexes[f.Path] = i
	}
	rollbacks := map[string]int{}
	pendingWait := 300 * time.Millisecond
	for {
		j, address, rate, guardErr := a.sendGuard(ctx, id)
		if guardErr != nil {
			return guardErr
		}
		if snapshot != nil && address != snapshotAddr {
			refresh()
		}
		if snapshot == nil {
			o, e := a.remoteOffer(ctx, client, address, j, pendingSnapshot)
			if e != nil {
				if permanentPeerError(e) {
					return fmt.Errorf("the paired device did not authorize this transfer: %w", e)
				}
				connectionFailures++
				if connectionFailures >= 12 {
					return fmt.Errorf("connection interrupted; retry to resume: %w", e)
				}
				_ = a.publishSend(id, "reconnecting", "Waiting for the paired device", nil, false)
				if e = sleepContext(ctx, retryBackoff(connectionFailures)); e != nil {
					return e
				}
				continue
			}
			if e = validateRemoteOffer(j, o); e != nil {
				return e
			}
			if o.PeerID != a.id.Local().ID {
				return errors.New("receiver returned a different sender identity")
			}
			for path, p := range o.Progress {
				if p.Offset < lastAck[path] {
					rollbacks[path]++
					if rollbacks[path] > 2 {
						return fmt.Errorf("receiver repeatedly lost committed bytes for %s; retry after checking storage", path)
					}
					// The receiver may have reset a file after a whole-file hash
					// mismatch, not just lost its private partial. Distinguish those
					// cases before needlessly uploading the same invalid bytes.
					i := fileIndexes[path]
					if e = a.verifyRollbackSource(ctx, j.StageIDs[i], j.Files[i]); e != nil {
						return e
					}
				}
				lastAck[path] = p.Offset
			}
			snapshot = &o
			if o.Status != transfer.StatusPending {
				pendingSnapshot = nil
			}
			snapshotAddr = address
			cursor = 0
			connectionFailures = 0
			a.mu.Lock()
			a.seen[j.PeerID] = time.Now()
			a.mu.Unlock()
		}
		switch snapshot.Status {
		case "rejected", "cancelled":
			return a.publishSend(id, snapshot.Status, "Receiver "+snapshot.Status+" the offer", snapshot.Progress, true)
		case "completed":
			// Reaches this branch only after a full validated authoritative status
			// in which *every* listed file is done at its exact offered size.
			return a.publishSend(id, "completed", "", snapshot.Progress, true)
		case "pending":
			pendingSnapshot = snapshot
			if e := a.publishSend(id, "waiting", "", nil, false); e != nil {
				return e
			}
			if e := sleepContext(ctx, pendingWait); e != nil {
				return e
			}
			if pendingWait < 2*time.Second {
				pendingWait += 250 * time.Millisecond
			}
			refresh()
			continue
		case "approved":
		default:
			return errors.New("unknown receiver state")
		}
		for cursor < len(j.Files) && snapshot.Progress[j.Files[cursor].Path].Done {
			cursor++
		}
		if cursor >= len(j.Files) {
			return errors.New("receiver did not finalize completed files")
		}
		file := j.Files[cursor]
		p := snapshot.Progress[file.Path]
		if time.Since(lastUI) >= 200*time.Millisecond || lastUI.IsZero() {
			flush := lastDisk.IsZero() || time.Since(lastDisk) >= 3*time.Second
			if e := a.publishSend(id, "sending", "", snapshot.Progress, flush); e != nil {
				return e
			}
			lastUI = time.Now()
			if flush {
				lastDisk = lastUI
			}
		}
		var e error
		if p.Offset < file.Size {
			if source == nil || sourceIndex != cursor {
				closeSource()
				source, e = a.openStaged(j.StageIDs[cursor], file)
				if e != nil {
					return e
				}
				sourceIndex = cursor
			}
			var next int64
			next, e = a.uploadRange(ctx, client, address, snapshot.ID, file, p.Offset, source, rate, &pacer)
			if e == nil {
				p.Offset = next
				snapshot.Progress[file.Path] = p
				lastAck[file.Path] = next
				progressFailures = 0
				continue
			}
		} else {
			closeSource()
			c := client
			if file.Size > 128<<20 {
				c = finishClient
			}
			vctx, done := context.WithTimeout(ctx, finishBudget(file.Size))
			var complete bool
			complete, e = a.finishRemote(vctx, c, address, j, snapshot.ID, file)
			done()
			if e == nil {
				p.Done = true
				snapshot.Progress[file.Path] = p
				cursor++
				progressFailures = 0
				if complete || cursor == len(j.Files) {
					refresh()
				} // one authoritative terminal GET
				continue
			}
		}
		if permanentPeerError(e) {
			return e
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		progressFailures++
		if progressFailures >= 6 {
			return fmt.Errorf("cannot verify further progress; retry after checking the receiver: %w", e)
		}
		_ = a.publishSend(id, "reconnecting", "Checking the receiver’s last verified position", nil, false)
		refresh() // Never guess whether a request committed when its ACK was lost.
		if e = sleepContext(ctx, retryBackoff(progressFailures)); e != nil {
			return e
		}
	}
}

// Verification is intentionally rare (only after a rollback of acknowledged
// bytes), streamed and cancellable. The normal fast path is not double-hashed.
func (a *App) verifyRollbackSource(ctx context.Context, stageID string, f transfer.File) error {
	reader, err := a.openStaged(stageID, f)
	if err != nil {
		return err
	}
	defer reader.Close()
	h := sha256.New()
	n, err := copyContext(ctx, h, io.LimitReader(reader, f.Size+1))
	if err != nil {
		return err
	}
	if n != f.Size || hex.EncodeToString(h.Sum(nil)) != f.SHA256 {
		return fmt.Errorf("private staged copy of %q no longer matches the selected file; cancel and select the original again", f.Path)
	}
	return nil
}
func (a *App) uploadRange(ctx context.Context, c *http.Client, address, remoteID string, file transfer.File, offset int64, f *os.File, rate int, pacer *sendPacer) (int64, error) {
	length := file.Size - offset
	if length > chunkSize {
		length = chunkSize
	}
	// On a deliberately slow link, don't make one request take minutes.
	if rate > 0 {
		max := int64(rate) * 1024 * 2
		if length > max {
			length = max
		}
	}
	if length <= 0 {
		return offset, errors.New("invalid chunk boundary")
	}
	var body io.Reader = io.NewSectionReader(f, offset, length)
	if rate > 0 {
		body = &pacedReader{ctx: ctx, r: body, rate: rate, p: pacer}
	}
	req, err := http.NewRequestWithContext(ctx, "PUT", "https://"+address+chunkURL(remoteID, file.Path, offset), body)
	if err != nil {
		return offset, err
	}
	req.ContentLength = length
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := c.Do(req)
	if err != nil {
		return offset, err
	}
	defer resp.Body.Close()
	var res struct {
		Offset *int64 `json:"offset"`
	}
	if err = decodePeerResponse(resp, &res); err != nil {
		return offset, err
	}
	if res.Offset == nil || *res.Offset != offset+length {
		return offset, errors.New("receiver did not acknowledge the exact chunk boundary")
	}
	return *res.Offset, nil
}
func (a *App) finishRemote(ctx context.Context, c *http.Client, address string, j diskJob, offerID string, f transfer.File) (bool, error) {
	var raw json.RawMessage
	if err := peerJSON(ctx, c, address, "POST", "/v1/offer/"+offerID+"/finish?ack=1", map[string]string{"path": f.Path}, &raw); err != nil {
		return false, err
	}
	var ack struct {
		ID     string `json:"id"`
		Path   string `json:"path"`
		Offset *int64 `json:"offset"`
		Done   bool   `json:"done"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(raw, &ack); err != nil {
		return false, err
	}
	if ack.Path != "" {
		if ack.ID != offerID || ack.Path != f.Path || ack.Offset == nil || *ack.Offset != f.Size || !ack.Done || (ack.Status != "approved" && ack.Status != "completed") {
			return false, errors.New("invalid verified-file receipt")
		}
		return ack.Status == "completed", nil
	}
	// Earlier v1 peers return a full receipt. Validate, rather than trusting
	// a generic HTTP 200 or setting completion based on bytes written locally.
	var full transfer.Offer
	if err := json.Unmarshal(raw, &full); err != nil {
		return false, err
	}
	if err := validateRemoteOffer(j, full); err != nil {
		return false, err
	}
	if full.ID != offerID || full.PeerID != a.id.Local().ID || !full.Progress[f.Path].Done {
		return false, errors.New("receiver did not verify the offered file")
	}
	return full.Status == "completed", nil
}
func (a *App) cancelSend(id string) error {
	a.mu.Lock()
	j, ok := a.disk.Jobs[id]
	if !ok {
		a.mu.Unlock()
		return errors.New("transfer not found")
	}
	if terminalJob(j.Status) {
		a.mu.Unlock()
		return errors.New("transfer already closed")
	}
	prior := j
	j.Status = "cancelled"
	j.Error = ""
	j.UpdatedAt = time.Now()
	a.disk.Jobs[id] = j
	if err := a.saveLocked(); err != nil {
		a.disk.Jobs[id] = prior
		a.mu.Unlock()
		return err
	}
	addr := a.disk.Addresses[j.PeerID]
	stop, busy := a.running[id]
	if busy {
		stop()
	}
	a.mu.Unlock()
	if !busy && j.ProfileID != "" {
		_, _, _ = a.discardUnusedStages(j.StageIDs)
	}
	if validOfferID(j.RemoteID) && validAddress(addr) {
		a.wg.Add(1)
		go func() {
			defer a.wg.Done()
			ctx, cancel := context.WithTimeout(a.ctx, 10*time.Second)
			defer cancel()
			c := a.peerClient(j.PeerID)
			defer c.CloseIdleConnections()
			_ = peerJSON(ctx, c, addr, "POST", "/v1/offer/"+j.RemoteID+"/cancel", map[string]any{}, nil)
		}()
	}
	a.pumpSends()
	return nil
}
func (a *App) retrySend(id string) error {
	j, _, ok := a.getJob(id)
	if !ok {
		return errors.New("transfer not found")
	}
	if terminalJob(j.Status) {
		return errors.New("transfer is closed; create a new offer")
	}
	if _, _, _, err := a.sendGuard(a.ctx, id); err != nil {
		return err
	}
	if j.Profile != "" {
		if err := validateSendAncestors(j.Files, j.Ancestors); err != nil {
			return err
		}
	}
	a.mu.Lock()
	_, busy := a.running[id]
	a.mu.Unlock()
	if !busy {
		if err := a.publishSend(id, "queued", "", nil, true); err != nil {
			return err
		}
	}
	a.pumpSends()
	return nil
}
func (a *App) stagedList() []Stage {
	out := []Stage{}
	for _, st := range a.disk.Stages {
		out = append(out, st)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out
}

func validOfferID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for _, c := range id {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}
func validateRemoteOffer(j diskJob, o transfer.Offer) error {
	if !validOfferID(o.ID) || len(o.Files) != len(j.Files) {
		return errors.New("receiver returned invalid manifest")
	}
	allDone := true
	for i, f := range j.Files {
		if o.Files[i] != f {
			return errors.New("receiver changed file manifest")
		}
		p, ok := o.Progress[f.Path]
		if !p.Done {
			allDone = false
		}
		if !ok || p.Offset < 0 || p.Offset > f.Size || p.Done && p.Offset != f.Size || p.PublishedPath != "" && !safeRel(p.PublishedPath) {
			return errors.New("receiver progress invalid")
		}
	}
	switch o.Status {
	case "pending", "approved", "cancelled", "rejected":
	case "completed":
		if !allDone {
			return errors.New("receiver claimed completion without verifying every file")
		}
	default:
		return errors.New("receiver returned invalid transfer status")
	}
	if len(o.Progress) != len(j.Files) {
		return errors.New("unexpected transfer progress")
	}
	return nil
}
