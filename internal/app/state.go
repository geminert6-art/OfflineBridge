package app

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	qrcode "github.com/skip2/go-qrcode"
	"offlinebridge/internal/identity"
	"offlinebridge/internal/transfer"
)

type manifestStats struct {
	FileCount         int   `json:"fileCount"`
	TotalBytes        int64 `json:"totalBytes"`
	DoneBytes         int64 `json:"doneBytes"`
	ManifestTruncated bool  `json:"manifestTruncated"`
}
type localOffer struct {
	transfer.Offer
	manifestStats
	Profile          string `json:"profile,omitempty"`
	ProfileID        string `json:"profileId,omitempty"`
	SyncReview       bool   `json:"syncReview,omitempty"`
	Applied          bool   `json:"applied,omitempty"`
	Discarded        bool   `json:"discarded,omitempty"`
	Auto             bool   `json:"auto,omitempty"`
	Orphan           bool   `json:"orphan,omitempty"`
	AutoReviewReason string `json:"autoReviewReason,omitempty"`
}
type localJob struct {
	SendJob
	manifestStats
	Automatic bool `json:"auto,omitempty"`
}

func projectManifest(files []transfer.File, progress map[string]transfer.Progress, compact bool) ([]transfer.File, map[string]transfer.Progress, manifestStats) {
	stats := manifestStats{FileCount: len(files)}
	n := len(files)
	if compact && n > 2 {
		n = 2
		stats.ManifestTruncated = true
	}
	subset := make([]transfer.File, 0, n)
	offsets := make(map[string]transfer.Progress, n)
	for i, f := range files {
		stats.TotalBytes += f.Size
		p := progress[f.Path]
		stats.DoneBytes += p.Offset
		if i < n {
			subset = append(subset, f)
			offsets[f.Path] = p
		}
	}
	return subset, offsets, stats
}
func (a *App) localOfferLocked(o transfer.Offer, stats manifestStats, blocked string) localOffer {
	profileID := a.disk.SyncOffers[o.ID]
	profile := a.disk.Profiles[profileID]
	_, auto := a.disk.AutoOffers[o.ID]
	discarded := a.disk.DiscardedSync[o.ID]
	return localOffer{Offer: o, manifestStats: stats, Profile: profile.Name, ProfileID: profileID, SyncReview: profile.Enabled && profile.RemoteGrantID != "" && profile.RemoteGrantID == a.disk.SyncSourceGrants[o.ID] && o.Status == "completed" && profileID != "" && !a.disk.AppliedSync[o.ID] && !discarded, Applied: a.disk.AppliedSync[o.ID], Discarded: discarded, Auto: auto, Orphan: profileID == "" && a.rx.IsPinned(o.ID), AutoReviewReason: blocked}
}
func localJobLocked(d diskJob, compact bool) localJob {
	view := localJob{SendJob: d.SendJob, Automatic: d.Auto != nil}
	view.Auto = nil
	view.Ancestors = nil
	view.Files, view.Progress, view.manifestStats = projectManifest(d.Files, d.Progress, compact)
	return view
}
func (a *App) state() map[string]any { return a.stateView(false) }
func (a *App) stateView(compact bool) map[string]any {
	peers := a.id.Peers()
	auto := a.autoStatusSnapshot()
	blocked := a.autoBlockedSnapshot()
	var offers []transfer.Offer
	var summaries []transfer.OfferSummary
	if compact {
		summaries = a.rx.ListSummaries(2)
	} else {
		offers = a.rx.List()
	}
	addresses := a.addresses()
	primary := ""
	if len(addresses) > 0 {
		primary = addresses[0]
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.purgePairingLocked()
	known := make([]PeerView, 0, len(peers))
	for _, p := range peers {
		seen := a.seen[p.ID]
		known = append(known, PeerView{ID: p.ID, Name: p.Name, Address: a.disk.Addresses[p.ID], Trusted: true, Online: !seen.IsZero() && time.Since(seen) < 30*time.Second, LastSeen: seen})
	}
	nearby := []PeerView{}
	for id, p := range a.nearby {
		if time.Since(p.LastSeen) > 30*time.Second {
			delete(a.nearby, id)
			continue
		}
		if _, ok := a.id.Peer(id); ok {
			continue
		}
		nearby = append(nearby, p)
	}
	sort.Slice(nearby, func(i, j int) bool { return nearby[i].Name < nearby[j].Name })
	requests := []PairRequest{}
	for _, p := range a.pairing {
		if p.Status != "approved" {
			requests = append(requests, p)
		}
	}
	sort.Slice(requests, func(i, j int) bool { return requests[i].ID < requests[j].ID })
	if offers == nil {
		offers = []transfer.Offer{}
	}
	localOffers := make([]localOffer, 0, len(offers)+len(summaries))
	if compact {
		for _, o := range summaries {
			stats := manifestStats{FileCount: o.FileCount, TotalBytes: o.TotalBytes, DoneBytes: o.DoneBytes, ManifestTruncated: o.ManifestTruncated}
			localOffers = append(localOffers, a.localOfferLocked(o.Offer, stats, blocked[o.ID]))
		}
	} else {
		for _, o := range offers {
			var stats manifestStats
			o.Files, o.Progress, stats = projectManifest(o.Files, o.Progress, false)
			localOffers = append(localOffers, a.localOfferLocked(o, stats, blocked[o.ID]))
		}
	}
	jobs := []localJob{}
	history := []localJob{}
	for _, d := range a.disk.Jobs {
		view := localJobLocked(d, compact)
		jobs = append(jobs, view)
		if !compact && terminalJob(d.Status) {
			history = append(history, view)
		}
	}
	sort.Slice(jobs, func(i, j int) bool { return jobs[i].CreatedAt.After(jobs[j].CreatedAt) })
	sort.Slice(history, func(i, j int) bool { return history[i].CreatedAt.After(history[j].CreatedAt) })
	settings := a.disk.Settings
	if mobileSandbox(a.cfg.Platform) {
		if a.cfg.Platform == "android" {
			settings.ReceiveRoot = "Private Inbox (export using Android file picker)"
		} else {
			settings.ReceiveRoot = "Private Inbox (export using Files)"
		}
	}
	profiles := sortedProfiles(a.disk.Profiles)
	if mobileSandbox(a.cfg.Platform) {
		for i := range profiles {
			if a.cfg.Platform == "android" {
				profiles[i].Root = "Android private mirror"
			} else {
				profiles[i].Root = "Private sync folder"
			}
		}
	}
	var staged []Stage
	var stagedCount int
	var stagedBytes int64
	if compact {
		staged, stagedCount, stagedBytes = a.stagedPreviewLocked(8)
	} else {
		staged = a.stagedList()
		stagedCount = len(staged)
		for _, s := range staged {
			stagedBytes += s.Size
		}
	}
	return map[string]any{
		"version": Version, "platform": a.cfg.Platform,
		"self":  map[string]any{"id": a.id.Local().ID, "name": settings.DeviceName, "address": primary, "addresses": addresses, "status": "ready", "discoveryStatus": a.discoveryState},
		"peers": known, "nearby": nearby, "pairRequests": requests, "offers": localOffers, "transfers": jobs, "history": history, "profiles": profiles, "settings": settings, "staged": staged, "stagedCount": stagedCount, "stagedBytes": stagedBytes, "stagedTruncated": compact && stagedCount > len(staged), "auto": auto,
		"capabilities": map[string]any{"platform": a.cfg.Platform, "androidBridge": a.cfg.Platform == "android", "folderSync": true, "folderExclusions": true, "qr": true, "version": Version, "nativeFolderPicker": !mobileSandbox(a.cfg.Platform) && (runtime.GOOS == "windows" || runtime.GOOS == "darwin"), "androidMirror": a.cfg.Platform == "android", "iosBridge": a.cfg.Platform == "ios", "iosMirror": a.cfg.Platform == "ios", "discoveryModeManualOnly": a.cfg.Platform == "ios", "canQuit": !mobileSandbox(a.cfg.Platform), "sendLimit": true, "compactState": true, "stagedPaging": true, "backgroundSync": true, "localRecovery": true, "openInbox": !mobileSandbox(a.cfg.Platform) && (runtime.GOOS == "windows" || runtime.GOOS == "darwin")},
	}
}

type actionInput struct {
	Exclusions           []string          `json:"exclusions,omitempty"`
	Action               string            `json:"action"`
	ID                   string            `json:"id,omitempty"`
	PeerID               string            `json:"peerId,omitempty"`
	Files                []string          `json:"files,omitempty"`
	Invitation           json.RawMessage   `json:"invitation,omitempty"`
	Address              string            `json:"address,omitempty"`
	Destination          string            `json:"destination,omitempty"`
	Root                 string            `json:"root,omitempty"`
	Name                 string            `json:"name,omitempty"`
	PlanID               string            `json:"planId,omitempty"`
	ProfileID            string            `json:"profileId,omitempty"`
	Purpose              string            `json:"purpose,omitempty"`
	DeviceName           *string           `json:"deviceName,omitempty"`
	Discovery            *bool             `json:"discovery,omitempty"`
	ReceiveRoot          *string           `json:"receiveRoot,omitempty"`
	Theme                *string           `json:"theme,omitempty"`
	SendLimitKiB         *int              `json:"sendLimitKiB,omitempty"`
	AutoMode             string            `json:"autoMode,omitempty"`
	ConfirmAuto          bool              `json:"confirmAuto,omitempty"`
	Choices              map[string]string `json:"choices,omitempty"`
	ConfirmConflict      bool              `json:"confirmConflict,omitempty"`
	Query                string            `json:"query,omitempty"`
	Direction            string            `json:"direction,omitempty"`
	After                string            `json:"after,omitempty"`
	Limit                int               `json:"limit,omitempty"`
	ConfirmArchive       bool              `json:"confirmArchive,omitempty"`
	Path                 string            `json:"path,omitempty"`
	VersionID            string            `json:"versionId,omitempty"`
	TargetPath           string            `json:"targetPath,omitempty"`
	RecoveryID           string            `json:"recoveryId,omitempty"`
	ConfirmLinkedRestore bool              `json:"confirmLinkedRestore,omitempty"`
}

func (a *App) handleAction(w http.ResponseWriter, r *http.Request) {
	var in actionInput
	if err := readJSON(w, r, &in); err != nil {
		fail(w, 400, err)
		return
	}
	var out any = map[string]bool{"ok": true}
	var err error
	switch in.Action {
	case "transferDetails":
		out, err = a.transferDetails(in.ID, in.Direction)
	case "activitySearch":
		out, err = a.activitySearch(in.Query)
	case "stagedPage":
		out, err = a.stagedPage(in.Query, in.After, in.Limit)
	case "createInvite":
		address := in.Address
		if address == "" {
			address = a.PeerAddress()
		}
		allowed := false
		for _, x := range a.addresses() {
			if x == address {
				allowed = true
			}
		}
		if mobileSandbox(a.cfg.Platform) && strings.HasPrefix(address, "127.") {
			err = errors.New("Connect to Wi-Fi or a hotspot before creating an invitation")
			break
		}
		if !allowed {
			err = errors.New("select one of this device's local addresses")
			break
		}
		var inv identity.Invitation
		inv, err = a.id.CreateInvitation(address)
		if err != nil {
			break
		}
		a.mu.Lock()
		inv.Device.Name = a.disk.Settings.DeviceName
		a.mu.Unlock()
		raw, e := json.Marshal(inv)
		if e != nil {
			err = e
			break
		}
		png, e := qrcode.Encode(string(raw), qrcode.Medium, 320)
		if e != nil {
			err = e
			break
		}
		out = map[string]any{"invitation": inv, "text": string(raw), "qr": "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)}
	case "cancelInvite":
		a.id.CancelInvitation()
	case "inspectInvitation", "pair":
		// Inspection is local-only, does not consume the token or contact a peer.
		var inv identity.Invitation
		inv, err = decodeInvitationStrict(in.Invitation)
		if err != nil {
			break
		}
		if err = a.validatePairInvitation(inv); err != nil {
			break
		}
		if in.Action == "inspectInvitation" {
			out = map[string]any{"invitation": inv}
		} else {
			err = a.startPair(inv)
		}
	case "approvePair":
		err = a.approvePair(in.ID, true)
	case "rejectPair":
		a.mu.Lock()
		p, ok := a.pairing[in.ID]
		if ok && p.Direction == "outgoing" {
			delete(a.pairing, in.ID)
			a.mu.Unlock()
			break
		}
		a.mu.Unlock()
		err = a.approvePair(in.ID, false)
	case "revoke":
		err = a.revoke(in.PeerID)
	case "updateAddress":
		err = a.setAddress(in.PeerID, in.Address)
	case "send":
		out, err = a.newSend(in.PeerID, in.Files, "", "", nil)
		var missing *missingStagesError
		if errors.As(err, &missing) {
			writeJSON(w, http.StatusGone, map[string]any{
				"error":           "Some temporary copies are no longer present. This request did not queue an offer. Choose Send offer again to prepare the missing copies.",
				"missingStageIds": missing.ids,
			})
			return
		}
	case "accept":
		a.mu.Lock()
		profile := a.disk.SyncOffers[in.ID]
		a.mu.Unlock()
		if profile == "" && a.rx.IsPinned(in.ID) {
			err = errors.New("protected receipt is unlinked; discard its private copy or reconnect its original grant")
			break
		}
		err = a.approveReceive(in.ID, in.Destination)
	case "reject":
		err = a.rx.Reject(in.ID)
		if err == nil {
			a.unpinCancelled(in.ID)
		}
	case "cancel":
		if _, _, ok := a.getJob(in.ID); ok {
			err = a.cancelSend(in.ID)
		} else {
			err = a.rx.Cancel(in.ID)
			if err == nil {
				a.unpinCancelled(in.ID)
			}
		}
	case "retry":
		err = a.retrySend(in.ID)
	case "discardStage":
		err = a.discardStage(in.ID)
	case "clearFinishedStaging":
		var count int
		var bytes int64
		count, bytes, err = a.clearFinishedStaging()
		out = map[string]any{"count": count, "bytes": bytes}
	case "clearHistory":
		var count int
		count, err = a.clearHistory()
		out = map[string]int{"count": count}
	case "discardSyncReceipt":
		err = a.discardSyncReceipt(in.ID)
	case "openInbox":
		err = a.openInbox()
	case "setAutoMode":
		err = a.setAutoMode(in.ProfileID, in.AutoMode, in.ConfirmAuto)
	case "checkAuto":
		err = a.requestAutoCheck(in.ProfileID)
	case "addProfile":
		out, err = a.addProfile(in.PeerID, in.Name, in.Root, in.Exclusions)
	case "removeProfile":
		err = a.removeProfile(in.ID)
	case "previewSync":
		out, err = a.previewSync(in.ID)
	case "applySync":
		out, err = a.applySync(in.ID, in.PlanID)
	case "reviewIncoming":
		out, err = a.reviewIncoming(in.ID)
	case "commitIncoming":
		out, err = a.commitIncomingWithChoices(in.ProfileID, in.PlanID, in.Choices, in.ConfirmConflict)
	case "archiveLocal":
		res, e := a.archiveLocal(in.ProfileID, in.PlanID, in.Path, in.ConfirmArchive)
		out = res
		err = e
		if e != nil && res.VersionID != "" {
			out = map[string]any{"path": res.Path, "versionId": res.VersionID, "archived": res.Archived, "newLocalFile": res.NewLocalFile}
		}
	case "startLocalRecovery":
		out, err = a.startLocalRecovery(in.Root)
	case "closeLocalRecovery":
		a.closeLocalRecovery(in.RecoveryID)
	case "historyPaths":
		if in.RecoveryID != "" && in.ProfileID != "" {
			err = errors.New("choose only one recovery scope")
			break
		}
		if in.RecoveryID != "" {
			out, err = a.listLocalHistory(r.Context(), in.RecoveryID, in.Query, in.After, in.Limit)
		} else {
			out, err = a.listProfileHistory(r.Context(), in.ProfileID, in.Query, in.After, in.Limit)
		}
	case "listVersions":
		if in.RecoveryID != "" && in.ProfileID != "" {
			err = errors.New("choose only one recovery scope")
			break
		}
		if in.RecoveryID != "" {
			out, err = a.listLocalVersions(r.Context(), in.RecoveryID, in.Path)
		} else {
			out, err = a.listProfileVersions(r.Context(), in.ProfileID, in.Path)
		}
	case "restoreVersion":
		if !safeRel(in.Path) || !safeRel(in.TargetPath) {
			err = errors.New("invalid version/restore path")
			break
		}
		if in.RecoveryID != "" && in.ProfileID != "" {
			err = errors.New("choose only one recovery scope")
			break
		}
		if in.RecoveryID != "" {
			out, err = a.restoreLocalVersion(r.Context(), in.RecoveryID, in.Path, in.VersionID, in.TargetPath, in.ConfirmLinkedRestore)
		} else {
			out, err = a.restoreProfileVersion(r.Context(), in.ProfileID, in.Path, in.VersionID, in.TargetPath)
		}
	case "recoverVersion":
		if in.RecoveryID != "" && in.ProfileID != "" {
			err = errors.New("choose only one recovery scope")
			break
		}
		if in.RecoveryID != "" {
			err = a.repairLocalVersion(r.Context(), in.RecoveryID, in.Path, in.VersionID, in.ConfirmLinkedRestore)
		} else {
			err = a.recoverProfileVersion(r.Context(), in.ProfileID, in.Path, in.VersionID)
		}
	case "forgetVersion":
		if in.RecoveryID != "" && in.ProfileID != "" {
			err = errors.New("choose only one recovery scope")
			break
		}
		if in.RecoveryID != "" {
			err = a.forgetLocalVersion(r.Context(), in.RecoveryID, in.Path, in.VersionID)
		} else {
			err = a.forgetProfileVersion(r.Context(), in.ProfileID, in.Path, in.VersionID)
		}
	case "settings":
		err = a.updateSettings(in)
	case "quit":
		if mobileSandbox(a.cfg.Platform) {
			err = errors.New("Close the app with its system control")
		} else {
			go func() { time.Sleep(100 * time.Millisecond); a.cancel() }()
		}
	case "chooseFolder":
		if mobileSandbox(a.cfg.Platform) {
			err = errors.New("Use the system folder picker")
			break
		}
		var path string
		path, err = chooseFolder(r.Context())
		out = map[string]string{"path": path}
	default:
		err = errors.New("unknown action")
	}
	if err != nil {
		if partial, ok := out.(map[string]any); ok && len(partial) > 0 {
			writeJSON(w, 400, map[string]any{"error": err.Error(), "partial": partial})
			return
		}
		fail(w, 400, err)
		return
	}
	writeJSON(w, 200, out)
}
func chooseFolder(ctx context.Context) (string, error) {
	if runtime.GOOS == "darwin" {
		// Fixed script; never interpolate any user or peer input.
		ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		b, err := exec.CommandContext(ctx, "/usr/bin/osascript", "-e", `POSIX path of (choose folder with prompt "Choose an OfflineBridge folder")`).Output()
		if err != nil {
			return "", errors.New("folder selection cancelled or unavailable")
		}
		path := strings.TrimSuffix(string(b), "\n")
		if !filepath.IsAbs(path) {
			return "", errors.New("absolute folder selection required")
		}
		return canonicalRoot(path)
	}
	if runtime.GOOS != "windows" {
		return "", errors.New("enter the absolute path of your selected folder")
	}
	// No user text is interpolated into this static script.
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-STA", "-Command", "Add-Type -AssemblyName System.Windows.Forms; $d=New-Object System.Windows.Forms.FolderBrowserDialog; $d.Description='Choose an OfflineBridge folder'; if($d.ShowDialog() -eq 'OK'){[Console]::OutputEncoding=[Text.Encoding]::UTF8; Write-Output $d.SelectedPath}")
	b, err := cmd.Output()
	if err != nil {
		return "", errors.New("folder picker failed; enter path manually")
	}
	// Strip the single record terminator, never significant path whitespace.
	path := strings.TrimSuffix(strings.TrimSuffix(string(b), "\n"), "\r")
	if path == "" {
		return "", errors.New("folder selection cancelled")
	}
	return path, nil
}
func (a *App) updateSettings(in actionInput) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	old := a.disk.Settings
	next := old
	if in.DeviceName != nil {
		if !safeName(*in.DeviceName) {
			return errors.New("invalid device name")
		}
		next.DeviceName = *in.DeviceName
	}
	if in.Discovery != nil {
		if a.cfg.DisableDiscovery && *in.Discovery {
			return errors.New("discovery disabled by launcher")
		}
		next.Discovery = *in.Discovery
	}
	if in.Theme != nil {
		switch *in.Theme {
		case "dark", "light", "system":
			next.Theme = *in.Theme
		default:
			return errors.New("invalid theme")
		}
	}
	if in.SendLimitKiB != nil {
		v := *in.SendLimitKiB
		if v != 0 && (v < 64 || v > 100000) {
			return errors.New("speed limit must be 0 or 64–100000 KiB/s")
		}
		next.SendLimitKiB = v
	}
	if in.ReceiveRoot != nil && !mobileSandbox(a.cfg.Platform) {
		root, err := canonicalRoot(*in.ReceiveRoot)
		if err != nil {
			return err
		}
		if inside(root, a.cfg.StateDir) || inside(a.cfg.StateDir, root) && !sameApprovedRoot(root, a.cfg.ReceiveRoot) {
			return errors.New("select a directory outside application data")
		}
		next.ReceiveRoot = root
	}
	a.disk.Settings = next
	if err := a.saveLocked(); err != nil {
		a.disk.Settings = old
		return err
	}
	if old.Discovery != next.Discovery {
		a.notifyDiscoveryChange()
	}
	return nil
}
func (a *App) discardStage(id string) error {
	n, _, err := a.discardUnusedStages([]string{id})
	if err != nil {
		return err
	}
	if n == 0 {
		return errors.New("private staged file not found or still referenced by a resumable transfer")
	}
	return nil
}
func (a *App) revoke(peerID string) error {
	// Drain admitted peer operations and block new calls before revoking.
	end := a.beginRevoke(peerID)
	defer end()
	a.mu.Lock()
	var ids []string
	for id, p := range a.disk.Profiles {
		if p.PeerID == peerID {
			ids = append(ids, id)
		}
	}
	a.mu.Unlock()
	for _, id := range ids {
		release, err := a.drainSyncGrant(id)
		if err == nil {
			defer release()
		}
	}
	a.peerGate.Lock()
	defer a.peerGate.Unlock()
	a.syncGate.Lock()
	defer a.syncGate.Unlock()
	a.mu.Lock()
	err := a.id.Revoke(peerID)
	if err != nil {
		a.mu.Unlock()
		return err
	}
	delete(a.pairing, peerID)
	delete(a.disk.Addresses, peerID)
	delete(a.seen, peerID)
	for id, p := range a.disk.Profiles {
		if p.PeerID == peerID {
			p.Enabled = false
			a.disk.Profiles[id] = p
			a.idle.forget(id)
			for key, v := range a.previews {
				if v.ProfileID == id {
					delete(a.previews, key)
				}
			}
		}
	}
	for id, j := range a.disk.Jobs {
		if j.PeerID == peerID && j.Status != "completed" && j.Status != "cancelled" && j.Status != "rejected" {
			if stop, ok := a.running[id]; ok {
				stop()
			}
			j.Status = "cancelled"
			j.Error = "Device revoked"
			a.disk.Jobs[id] = j
		}
	}
	err = a.saveLocked()
	a.mu.Unlock()
	rxErr := a.rx.CancelPeer(peerID)
	if rxErr == nil {
		for _, o := range a.rx.List() {
			if o.PeerID == peerID {
				a.unpinCancelled(o.ID)
			}
		}
	}
	if err != nil {
		return err
	}
	return rxErr
}

func (a *App) deviceName() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.disk.Settings.DeviceName == "" {
		return a.id.Local().Name
	}
	return a.disk.Settings.DeviceName
}

func (a *App) transferDetails(id, direction string) (any, error) {
	switch direction {
	case "incoming":
		o, ok := a.rx.Get(id)
		if !ok {
			return nil, errors.New("receipt no longer retained")
		}
		blocked := a.autoBlockedSnapshot()
		var stats manifestStats
		o.Files, o.Progress, stats = projectManifest(o.Files, o.Progress, false)
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.localOfferLocked(o, stats, blocked[id]), nil
	case "outgoing":
		a.mu.Lock()
		defer a.mu.Unlock()
		d, ok := a.disk.Jobs[id]
		if !ok {
			return nil, errors.New("outgoing transfer no longer retained")
		}
		return localJobLocked(d, false), nil
	default:
		return nil, errors.New("specify incoming or outgoing transfer")
	}
}
func (a *App) activitySearch(query string) (map[string]any, error) {
	if len(query) > 720 {
		return nil, errors.New("search query too long")
	}
	term := strings.ToLower(strings.TrimSpace(query))
	matches := []string{}
	if term == "" {
		return map[string]any{"matches": matches}, nil
	}
	// User-authorized local-only read. No path or query transmitted to peers.
	for _, id := range a.rx.SearchPathIDs(term) {
		matches = append(matches, "incoming:"+id)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for id, j := range a.disk.Jobs {
		for _, f := range j.Files {
			if strings.Contains(strings.ToLower(f.Path), term) {
				matches = append(matches, "outgoing:"+id)
				break
			}
		}
	}
	sort.Strings(matches)
	return map[string]any{"matches": matches}, nil
}
