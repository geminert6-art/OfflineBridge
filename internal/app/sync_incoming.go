package app

// Private transport approval, reviewed conflict choices and recoverable live publication.

import (
	"context"
	"errors"
	"fmt"
	"offlinebridge/internal/syncplan"
	"offlinebridge/internal/transfer"
	"os"
	"path/filepath"
	"time"
)

func (a *App) syncOfferProfile(o transfer.Offer) (Profile, bool) {
	a.mu.Lock()
	id := a.disk.SyncOffers[o.ID]
	remote := a.disk.SyncSourceGrants[o.ID]
	discarded := a.disk.DiscardedSync[o.ID]
	a.mu.Unlock()
	if id == "" || discarded {
		return Profile{}, false
	}
	p, e := a.activeGrant(id)
	if e != nil || p.PeerID != o.PeerID || !validGrantWire(remote) || p.RemoteGrantID != remote {
		return Profile{}, false
	}
	filter, e := profileFilter(p)
	if e != nil {
		return Profile{}, false
	}
	for _, f := range o.Files {
		if filter.CheckPaths(f.Path) != nil {
			return Profile{}, false
		}
	}
	return p, true
}

func (a *App) approveReceive(id, destination string) error {
	a.syncGate.RLock()
	defer a.syncGate.RUnlock()
	return a.approveReceiveWithin(id, destination, nil)
}

// approveReceiveAuto stages only a still-authorized automatically offered
// selection in a private receiver directory. It does not authorize live writes.
func (a *App) approveReceiveAuto(id string, permit AutoOfferPermit) error {
	a.syncGate.RLock()
	defer a.syncGate.RUnlock()
	return a.approveReceiveWithin(id, "", &permit)
}

// The caller already holds syncGate; do not acquire the same RWMutex twice.
func (a *App) approveReceiveWithin(id, destination string, auto *AutoOfferPermit) error {
	offer, ok := a.rx.Get(id)
	if !ok {
		return errors.New("offer not found")
	}
	if _, ok := a.id.Peer(offer.PeerID); !ok {
		return errors.New("sender revoked")
	}
	a.mu.Lock()
	syncName := a.disk.SyncOffers[id]
	defaultRoot := a.disk.Settings.ReceiveRoot
	a.mu.Unlock()
	if auto != nil && syncName == "" {
		return errors.New("ordinary file transfer requires manual approval")
	}
	if syncName != "" {
		current, ok := a.syncOfferProfile(offer)
		if !ok {
			return errors.New("sync profile no longer exists")
		}
		if auto != nil && !a.autoPermitCurrent(current, id, *auto) {
			return errors.New("automatic receive permission expired; review manually")
		}
		destination = filepath.Join(a.cfg.StateDir, "sync-incoming", id)
		if err := os.MkdirAll(destination, 0700); err != nil {
			return err
		}
	} else {
		if destination == "" || mobileSandbox(a.cfg.Platform) {
			destination = defaultRoot
		}
		root, err := canonicalRoot(destination)
		if err != nil {
			return err
		}
		if inside(a.cfg.StateDir, root) && !sameApprovedRoot(root, a.cfg.ReceiveRoot) || inside(root, a.cfg.StateDir) {
			return errors.New("choose a folder outside protected application data")
		}
		destination = root
	}
	return a.rx.Approve(id, destination)
}

func (a *App) reviewIncoming(id string) (syncPreview, error) {
	a.syncGate.RLock()
	defer a.syncGate.RUnlock()
	o, ok := a.rx.Get(id)
	if !ok || o.Status != transfer.StatusCompleted {
		return syncPreview{}, errors.New("transfer must finish first")
	}
	p, ok := a.syncOfferProfile(o)
	if !ok {
		return syncPreview{}, errors.New("not a current authorized sync offer")
	}
	ctx, cancel := context.WithTimeout(a.opContext(), 5*time.Minute)
	defer cancel()
	lease, finish, leaseErr := a.beginSyncLease(ctx, p.ID)
	if leaseErr != nil {
		return syncPreview{}, leaseErr
	}
	defer finish()
	ctx = lease
	lock := a.receiptLock(id)
	lock.Lock()
	defer lock.Unlock()
	ledger, e := a.loadLedger(p, o)
	if e != nil {
		return syncPreview{}, e
	}
	filter, e := profileFilter(p)
	if e != nil {
		return syncPreview{}, e
	}
	local, e := scanGranted(ctx, p)
	if e != nil {
		return syncPreview{}, e
	}
	base, e := a.readBaseline(p)
	if e != nil {
		return syncPreview{}, e
	}
	// Reserve all incoming primary names so a generated conflict name cannot
	// take a later member's destination. Keep the actual local snapshot as
	// the preferred source of identities when both maps contain a name.
	reserved := syncplan.Snapshot{}
	for _, f := range o.Files {
		reserved[f.Path] = syncplan.File{Path: f.Path, Size: f.Size, SHA256: f.SHA256}
	}
	// Detect cross-device aliases/prefix collisions before composing any plan.
	if _, e = syncplan.Plan(base, local, reserved); e != nil {
		return syncPreview{}, e
	}
	names, e := syncplan.NewConflictIndex(reserved, local)
	if e != nil {
		return syncPreview{}, e
	}
	ancestry := a.offerAncestors(o.ID)
	inc := make([]incomingAction, 0, len(o.Files))
	for _, f := range o.Files {
		progress := o.Progress[f.Path]
		if !progress.Done || !safeRel(progress.PublishedPath) || !safeRel(f.Path) {
			return syncPreview{}, errors.New("invalid verified transfer staging path")
		}
		proposed := syncplan.File{Path: f.Path, Size: f.Size, SHA256: f.SHA256}
		act := incomingAction{Original: f.Path, OriginalPath: f.Path, Source: progress.PublishedPath, Target: f.Path, Kind: "add", File: proposed, Reason: "New file"}
		current := getFile(local, f.Path)
		before := getFile(base, f.Path)
		pair, proof := ancestry[f.Path]
		lineageOK := matchesAncestor(before, pair, proof)
		// Recognize previous intents after a killed process. A final receipt
		// never undoes edits made after the user already applied that offer.
		if line, yes := ledger.Entries[f.Path]; yes {
			prior := line.Action
			seen := getFile(local, prior.Target)
			if line.Done {
				prior.Choices = nil
				prior.PrimaryExpected = nil
				prior.Kind = "already-applied"
				prior.Receipt = true
				prior.Reason = "Already reviewed. Any later local edit is left alone."
				inc = append(inc, prior)
				continue
			}
			if !skipKind(prior.Kind) && fileEqual(seen, &prior.File) {
				prior.Choices = nil
				prior.PrimaryExpected = nil
				prior.Resolution = ""
				prior.Kind = "skip"
				prior.Expected = seen
				prior.Reason = "Verified prior target already contains these bytes."
				inc = append(inc, prior)
				continue
			}
			if seen == nil && prior.Expected != nil && !skipKind(prior.Kind) {
				vs, er := syncplan.ListVersionsBound(ctx, p.Root, p.RootIdentity, prior.Target)
				if er == nil {
					for _, version := range vs {
						if !version.Committed && !version.Recovered && fileEqual(&version.Previous, prior.Expected) && fileEqual(&version.Incoming, &prior.File) {
							return syncPreview{}, fmt.Errorf("interrupted replacement of %s; repair version %s in local recovery before reviewing this offer", prior.Target, version.ID)
						}
					}
				}
			}
			// Never silently promote a previous nondefault intent on a fresh
			// review. Unless its exact postcondition is already verified, rebuild
			// the conflict and require the user to explicitly choose/confirm again.
			if lineageOK && prior.Resolution == "" && len(prior.Choices) == 0 && fileEqual(seen, prior.Expected) {
				inc = append(inc, prior)
				if e := names.Reserve(prior.File); e != nil {
					return syncPreview{}, e
				}
				continue
			}
		}
		chooseAlternate := func(reason string) error {
			if current != nil {
				act.PrimaryExpected = current
				act.Choices = []string{"keep-both", "use-peer"}
			} else {
				act.Choices = []string{"keep-both", "restore-peer"}
			}
			target, reused, er := names.TargetFiltered(f.Path, proposed, true, filter)
			if er != nil {
				return er
			}
			act.Target = target
			act.File.Path = target
			act.Kind = "conflict"
			act.Reason = reason
			if reused {
				// Only a real verified *local* file is eligible for a skip.
				if exist := getFile(local, target); exist != nil && fileEqual(exist, &act.File) {
					act.Kind = "skip"
					act.Expected = exist
					act.Reason = "This exact conflict copy is already preserved."
				} else {
					// A different offer member already reserves this future name.
					target, _, er = names.TargetFiltered(f.Path, proposed, false, filter)
					if er != nil {
						return er
					}
					act.Target = target
					act.File.Path = target
				}
			}
			return names.Reserve(act.File)
		}
		switch {
		case current != nil && fileEqual(current, &proposed):
			act.Kind = "skip"
			act.Expected = current
			act.Reason = "Identical content is already here."
		case !lineageOK:
			if e = chooseAlternate("This offer came from an older or unverified common version. Keep its bytes separately; do not replace the current primary."); e != nil {
				return syncPreview{}, e
			}
		case current == nil && before != nil:
			if fileEqual(before, &proposed) {
				act.Kind = "keep-deletion"
				act.Choices = []string{"keep-deletion", "restore-peer"}
				act.Reason = "You removed the previously shared file. Do not recreate it."
			} else if e = chooseAlternate("You removed the original while the peer edited it. Keep the edit under another name."); e != nil {
				return syncPreview{}, e
			}
		case current == nil:
			// Fresh addition, require that it is still absent when approved.
		case before != nil && fileEqual(current, before):
			act.Kind = "replace"
			act.Expected = current
			act.Reason = "Replace only this unchanged prior version; retain a restorable copy."
		case before != nil && fileEqual(before, &proposed):
			act.Kind = "keep-local"
			act.Expected = current
			act.Reason = "Incoming copy matches an older shared version. Keep your newer local edit."
		default:
			if e = chooseAlternate("Preserve both independent versions, without replacing your file."); e != nil {
				return syncPreview{}, e
			}
		}
		inc = append(inc, act)
	}
	v := syncPreview{ID: randomID(), ProfileID: p.ID, OfferID: id, Incoming: inc, FilterDigest: p.FilterDigest, Expiry: time.Now().Add(10 * time.Minute)}
	a.mu.Lock()
	a.storePreviewLocked(v)
	a.mu.Unlock()
	return v, nil
}

func (a *App) commitIncoming(profileID, planID string) (map[string]any, error) {
	return a.commitIncomingWith(profileID, planID, nil, nil, false)
}

func (a *App) commitIncomingWithChoices(profileID, planID string, choices map[string]string, confirm bool) (map[string]any, error) {
	return a.commitIncomingWith(profileID, planID, nil, choices, confirm)
}

func (a *App) commitIncomingAuto(profileID, planID string, permit AutoOfferPermit) (map[string]any, error) {
	return a.commitIncomingWith(profileID, planID, &permit, nil, false)
}

// consumeIncomingChoices validates every decision before consuming the
// preview or performing any file effect. Only immutable, reviewed source
// names and offered enum values are accepted; names or hashes never come
// from a caller. Off-default writes require an explicit local confirmation.
func (a *App) consumeIncomingChoices(profileID, planID string, choices map[string]string, confirm bool) (syncPreview, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.prunePreviewsLocked()
	v, ok := a.previews[planID]
	if !ok || v.ProfileID != profileID {
		return syncPreview{}, errors.New("preview expired, refresh")
	}
	if v.OfferID == "" {
		return syncPreview{}, errors.New("not an incoming review")
	}
	if len(choices) > len(v.Incoming) {
		return syncPreview{}, errors.New("too many conflict choices")
	}
	selected := append([]incomingAction(nil), v.Incoming...)
	n := 0
	for i := range selected {
		t := &selected[i]
		choice, ok := choices[t.Original]
		if !ok {
			continue
		}
		n++
		if t.Receipt || len(t.Choices) == 0 {
			return syncPreview{}, fmt.Errorf("%s has no pending conflict choice", t.Original)
		}
		allowed := false
		for _, value := range t.Choices {
			if value == choice {
				allowed = true
				break
			}
		}
		if !allowed {
			return syncPreview{}, fmt.Errorf("invalid resolution for %s", t.Original)
		}
		if choice == t.Choices[0] {
			continue
		}
		if !confirm {
			return syncPreview{}, errors.New("explicit confirmation required before changing primary files")
		}
		// Only the server's persisted original name, verified incoming bytes
		// and exact prior-local snapshot are eligible as effect parameters.
		if t.OriginalPath != t.Original || t.Original == "" {
			return syncPreview{}, errors.New("invalid original conflict target")
		}
		switch choice {
		case "use-peer":
			if t.PrimaryExpected == nil || t.PrimaryExpected.Path != t.Original {
				return syncPreview{}, errors.New("reviewed original version unavailable")
			}
			t.Kind = "resolve-primary"
			t.Expected = t.PrimaryExpected
			t.Reason = "Explicitly use peer version at the original path and retain your exact prior version."
		case "restore-peer":
			if t.PrimaryExpected != nil {
				return syncPreview{}, errors.New("reviewed original was not absent")
			}
			t.Kind = "restore-primary"
			t.Expected = nil
			t.Reason = "Explicitly recreate this missing original from the peer, only if it is still absent."
		default:
			return syncPreview{}, errors.New("unsupported primary resolution")
		}
		t.Target = t.Original
		t.File.Path = t.Original
		t.Resolution = choice
		t.Choices = nil
	}
	if n != len(choices) {
		return syncPreview{}, errors.New("unknown or stale incoming conflict path")
	}
	v.Incoming = selected
	delete(a.previews, planID)
	return v, nil
}

func (a *App) commitIncomingWith(profileID, planID string, auto *AutoOfferPermit, choices map[string]string, confirm bool) (map[string]any, error) {
	a.syncGate.RLock()
	defer a.syncGate.RUnlock()
	if auto != nil && (len(choices) != 0 || confirm) {
		return nil, errors.New("automatic sync cannot resolve conflicts")
	}
	v, e := a.consumeIncomingChoices(profileID, planID, choices, confirm)
	if e != nil {
		return nil, e
	}
	if v.OfferID == "" {
		return nil, errors.New("not an incoming review")
	}
	p, e := a.activeGrant(profileID)
	if e != nil {
		return nil, e
	}
	o, ok := a.rx.Get(v.OfferID)
	if !ok || o.Status != transfer.StatusCompleted || o.PeerID != p.PeerID {
		return nil, errors.New("incoming offer unavailable")
	}
	a.mu.Lock()
	bound := a.disk.SyncOffers[v.OfferID]
	sourceGrant := a.disk.SyncSourceGrants[v.OfferID]
	discarded := a.disk.DiscardedSync[v.OfferID]
	a.mu.Unlock()
	if discarded || bound != p.ID || !validGrantWire(sourceGrant) || sourceGrant != p.RemoteGrantID {
		return nil, errors.New("offer belongs to a different grant")
	}
	filter, e := profileFilter(p)
	if e != nil {
		return nil, e
	}
	if v.FilterDigest != p.FilterDigest {
		return nil, errSyncFilterMismatch
	}
	for _, act := range v.Incoming {
		if e = filter.CheckPaths(act.Original, act.Target); e != nil {
			return nil, e
		}
	}
	for _, f := range o.Files {
		if e = filter.CheckPaths(f.Path); e != nil {
			return nil, e
		}
	}
	ctx, cancel := context.WithTimeout(a.opContext(), 10*time.Minute)
	defer cancel()
	lease, finish, e := a.beginSyncLease(ctx, profileID)
	if e != nil {
		return nil, e
	}
	defer finish()
	ctx = lease
	lock := a.receiptLock(v.OfferID)
	lock.Lock()
	defer lock.Unlock()
	ledger, e := a.loadLedger(p, o)
	if e != nil {
		return nil, e
	}
	applied := []string{}
	skipped := []string{}
	versions := []string{}
	resolved := []string{}
	result := func() map[string]any {
		return map[string]any{"applied": applied, "skipped": skipped, "versions": versions, "resolved": resolved}
	}
	fence := &commitLineage{app: a, profile: p, pairs: a.offerAncestors(o.ID)}
	checkConsent := func() error {
		if auto == nil {
			return nil
		}
		return a.checkAutoCommit(p, o.ID, v.Incoming, *auto)
	}
	if e = checkConsent(); e != nil {
		return nil, e
	}
	if len(v.Incoming) != len(o.Files) {
		return nil, errors.New("incomplete incoming review")
	}
	// Persist every explicit decision before the first effect. A recovery
	// can recognize an already-published target at the exact approved name,
	// even if the process died before its completion receipt.
	for _, act := range v.Incoming {
		line := ledger.Entries[act.Original]
		if line.Done {
			continue
		}
		if act.Receipt {
			return nil, errors.New("receipt changed; review again")
		}
		ledger.Entries[act.Original] = syncLine{Action: act}
	}
	if e = a.saveLedger(ledger); e != nil {
		return nil, e
	}
	source := filepath.Join(a.cfg.StateDir, "sync-incoming", v.OfferID)
	for _, act := range v.Incoming {
		if e = ctx.Err(); e != nil {
			return result(), e
		}
		currentGrant, er := a.activeGrant(p.ID)
		if er != nil {
			return result(), er
		}
		if currentGrant.FilterDigest != p.FilterDigest {
			return result(), errSyncFilterMismatch
		}
		if e = checkConsent(); e != nil {
			return result(), e
		}
		line := ledger.Entries[act.Original]
		if line.Done {
			skipped = append(skipped, act.Target)
			continue
		}
		current, e := syncplan.CurrentBound(ctx, p.Root, p.RootIdentity, act.Target)
		if e != nil {
			return result(), e
		}
		// A pending receipt can meet its postcondition after an interrupted
		// return. No second overwrite or duplicate conflict copy is necessary.
		match := fileEqual(current, &act.File)
		if skipKind(act.Kind) {
			if !fileEqual(current, act.Expected) {
				return result(), fmt.Errorf("%s changed since review; review again", act.Target)
			}
			skipped = append(skipped, act.Target)
		} else if match {
			skipped = append(skipped, act.Target)
		} else {
			if !fileEqual(current, act.Expected) {
				return result(), fmt.Errorf("%s changed or a prior version needs recovery; review again", act.Target)
			}
			srcWant := act.File
			srcWant.Path = act.Source
			f, e := syncplan.OpenCurrent(source, srcWant)
			if e != nil {
				return result(), e
			}
			if e = checkConsent(); e != nil {
				_ = f.Close()
				return result(), e
			}
			guard := func() error {
				if er := checkConsent(); er != nil {
					return er
				}
				return fence.check(act)
			}
			res, e := syncplan.ApplyCopyFenced(ctx, p.Root, p.RootIdentity, act.Expected, act.File, f, guard, func() (func(), error) { return fence.acquire(act, checkConsent) })
			a.idle.forget(p.ID)
			_ = f.Close()
			if res.VersionID != "" {
				line.VersionID = res.VersionID
				versions = append(versions, res.VersionID)
			}
			if e != nil {
				ledger.Entries[act.Original] = line
				_ = a.saveLedger(ledger)
				return result(), fmt.Errorf("stopped safely at %s: %w", act.Target, e)
			}
			applied = append(applied, act.Target)
		}
		if act.Resolution != "" {
			resolved = append(resolved, act.Original)
		}
		line.Done = true
		ledger.Entries[act.Original] = line
		if e = a.saveLedger(ledger); e != nil {
			return result(), e
		}
	}
	a.mu.Lock()
	live, exists := a.disk.Profiles[p.ID]
	if !exists || !live.Enabled || live.PeerID != p.PeerID || live.RootIdentity != p.RootIdentity || live.RemoteGrantID != p.RemoteGrantID || live.FilterDigest != p.FilterDigest {
		a.mu.Unlock()
		return result(), errors.New("profile permission removed")
	}
	previousProfile := live
	live.LastSync = time.Now()
	a.disk.Profiles[p.ID] = live
	if a.disk.AppliedSync == nil {
		a.disk.AppliedSync = map[string]bool{}
	}
	previousApplied, hadApplied := a.disk.AppliedSync[o.ID]
	a.disk.AppliedSync[o.ID] = true
	e = a.saveLocked()
	if e != nil {
		// Do not let an in-memory success trigger cleanup of the only
		// staged copy if the completion receipt failed to become durable.
		a.disk.Profiles[p.ID] = previousProfile
		if hadApplied {
			a.disk.AppliedSync[o.ID] = previousApplied
		} else {
			delete(a.disk.AppliedSync, o.ID)
		}
	}
	a.mu.Unlock()
	if e != nil {
		return result(), e
	}
	// The proven incoming bytes have moved to user-selected files, or were
	// explicitly left unchanged. Replays now consult durable receipts only.
	_ = a.cleanupAppliedSync(o.ID) // on cleanup failure retain the safe pin; startup retries
	return result(), nil
}
