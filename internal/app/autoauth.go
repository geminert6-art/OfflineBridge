package app

// Automatic reconciliation is opt-in on both specific paired folder grants.
// Each authenticated compare creates a short-lived, bounded permission for
// ONLY the safe path/content/expected-local tuples independently computed at
// both ends. A sender's claim of "automatic" never authorizes an operation.

import (
	"errors"
	"fmt"
	"sort"
	"time"

	"offlinebridge/internal/syncplan"
	"offlinebridge/internal/transfer"
)

const autoTTL = 15 * time.Minute
const autoFileLimit = 128
const autoBytesLimit int64 = 512 << 20

type AutoCompareRequest struct {
	SourceGrantID string `json:"sourceGrantId"`
	SourceEpoch   string `json:"sourceEpoch"`
}
type AutoCompareAnswer struct {
	Mode         string          `json:"mode"`
	Epoch        string          `json:"epoch,omitempty"`
	SessionID    string          `json:"sessionId,omitempty"`
	AllowSend    []syncplan.File `json:"allowSend,omitempty"`
	AllowReceive []syncplan.File `json:"allowReceive,omitempty"`
}
type AutoSendPermit struct {
	SessionID   string `json:"sessionId"`
	SourceEpoch string `json:"sourceEpoch"`
	TargetEpoch string `json:"targetEpoch"`
}
type AutoOfferPermit struct {
	SessionID     string    `json:"sessionId"`
	ProfileID     string    `json:"profileId"`
	PeerID        string    `json:"peerId"`
	SourceGrantID string    `json:"sourceGrantId"`
	LocalEpoch    string    `json:"localEpoch"`
	RemoteEpoch   string    `json:"remoteEpoch"`
	ClientID      string    `json:"clientId"`
	Expiry        time.Time `json:"expiry"`
}
type autoTuple struct {
	File     syncplan.File
	Expected *syncplan.File
}
type autoSession struct {
	ID, ProfileID, PeerID, RemoteGrant, LocalEpoch, RemoteEpoch string
	Expiry                                                      time.Time
	Send, Receive                                               map[string]autoTuple
	ReceiveClaims, SendClaims                                   map[string]string
}
type autoPlan struct {
	Outgoing, Incoming []syncplan.File
	Permit             AutoSendPermit
	RemoteGrant        string
	Manual             int
}
type AutoStatus struct {
	Mode         string    `json:"mode"`
	State        string    `json:"state"`
	Message      string    `json:"message"`
	LastCheck    time.Time `json:"lastCheck"`
	LastVerified time.Time `json:"lastVerified,omitempty"`
	FullDue      time.Time `json:"fullDue,omitempty"`
	NextCheck    time.Time `json:"nextCheck"`
	Changes      int       `json:"changes"`
	Manual       int       `json:"manual"`
}

func modeOf(p Profile) string {
	switch p.AutoMode {
	case "review", "safe":
		return p.AutoMode
	default:
		return "off"
	}
}
func candidatesFor(actions []syncplan.Action) (send, receive map[string]autoTuple, manual int) {
	send = map[string]autoTuple{}
	receive = map[string]autoTuple{}
	// Deterministic path order: the receiving peer must independently derive
	// the same authorization even if its baseline or budget differs.
	sorted := append([]syncplan.Action(nil), actions...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })
	var sent, received int64
	for _, act := range sorted {
		switch act.Kind {
		case syncplan.KindSend:
			if act.Local == nil || len(send) >= autoFileLimit || act.Local.Size < 0 || act.Local.Size > autoBytesLimit-sent {
				manual++
				continue
			}
			f := *act.Local
			send[f.Path] = autoTuple{File: f, Expected: act.Remote}
			sent += f.Size
		case syncplan.KindReceive:
			if act.Remote == nil || len(receive) >= autoFileLimit || act.Remote.Size < 0 || act.Remote.Size > autoBytesLimit-received {
				manual++
				continue
			}
			f := *act.Remote
			receive[f.Path] = autoTuple{File: f, Expected: act.Local}
			received += f.Size
		default:
			manual++
		}
	}
	return
}
func autoFiles(tuples map[string]autoTuple) []syncplan.File {
	out := make([]syncplan.File, 0, len(tuples))
	for _, t := range tuples {
		out = append(out, t.File)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}
func matchAutoFiles(allowed map[string]autoTuple, files []syncplan.File) (map[string]autoTuple, error) {
	if len(files) > autoFileLimit {
		return nil, errors.New("automatic change set too large")
	}
	selected := map[string]autoTuple{}
	var n int64
	for _, f := range files {
		if _, ok := selected[f.Path]; ok {
			return nil, errors.New("duplicate auto path")
		}
		t, ok := allowed[f.Path]
		if !ok || t.File != f {
			continue
		}
		if t.File.Size < 0 || t.File.Size > autoBytesLimit-n {
			return nil, errors.New("automatic change set exceeds byte limit")
		}
		selected[f.Path] = t
		n += t.File.Size
	}
	return selected, nil
}
func (a *App) storeAutoSession(s *autoSession) error {
	a.autoMu.Lock()
	defer a.autoMu.Unlock()
	if a.autoSessions == nil {
		a.autoSessions = map[string]*autoSession{}
	}
	now := time.Now()
	for id, old := range a.autoSessions {
		if now.After(old.Expiry) || old.ProfileID == s.ProfileID {
			delete(a.autoSessions, id)
		}
	}
	if len(a.autoSessions) >= 64 {
		return errors.New("automatic reconciliation session capacity")
	}
	a.autoSessions[s.ID] = s
	return nil
}

// makeAutoAnswer is called only after an authenticated, authorized comparison
// has produced actual local and remote snapshots and their common checkpoint.
func (a *App) makeAutoAnswer(p Profile, peerID string, req *AutoCompareRequest, local, remote, base syncplan.Snapshot) (*AutoCompareAnswer, error) {
	answer := &AutoCompareAnswer{Mode: modeOf(p), Epoch: p.AutoEpoch}
	if req == nil || modeOf(p) != "safe" {
		return answer, nil
	}
	if peerID != p.PeerID || p.RemoteGrantID != req.SourceGrantID || !validGrantWire(req.SourceGrantID) || !validGrantWire(req.SourceEpoch) || !validGrantWire(p.AutoEpoch) {
		return nil, errors.New("invalid automatic reconciliation identity")
	}
	if peerID >= a.id.Local().ID {
		return nil, errors.New("automatic reconciliation requires the designated peer initiator")
	}
	if a.profileWorkPending(p.ID) {
		return nil, errors.New("finish or review prior sync items first")
	}
	plan, err := syncplan.Plan(base, local, remote)
	if err != nil {
		return nil, err
	}
	send, receive, _ := candidatesFor(plan)
	s := &autoSession{ID: randomID(), ProfileID: p.ID, PeerID: p.PeerID, RemoteGrant: req.SourceGrantID, LocalEpoch: p.AutoEpoch, RemoteEpoch: req.SourceEpoch, Expiry: time.Now().Add(autoTTL), Send: send, Receive: receive, ReceiveClaims: map[string]string{}, SendClaims: map[string]string{}}
	if err = a.storeAutoSession(s); err != nil {
		return nil, err
	}
	answer.SessionID = s.ID
	answer.AllowSend = autoFiles(send)
	answer.AllowReceive = autoFiles(receive)
	return answer, nil
}
func (a *App) installAutoSession(p Profile, v syncPreview, answer AutoCompareAnswer) (autoPlan, error) {
	plan := autoPlan{RemoteGrant: v.RemoteGrant}
	current, err := a.activeGrant(p.ID)
	if err != nil {
		return plan, err
	}
	if current.AutoEpoch != p.AutoEpoch || modeOf(current) != "safe" || current.RemoteGrantID == "" || current.RemoteGrantID != v.RemoteGrant {
		return plan, errors.New("automatic reconciliation paused")
	}
	if answer.Mode != "safe" || !validGrantWire(answer.Epoch) || !validGrantWire(answer.SessionID) || !validGrantWire(v.RemoteGrant) {
		return plan, errors.New("both devices must explicitly enable safe automatic sync")
	}
	if a.id.Local().ID >= p.PeerID {
		return plan, errors.New("the paired initiator runs this profile")
	}
	outgoing, incoming, manual := candidatesFor(v.Actions)
	send, err := matchAutoFiles(outgoing, answer.AllowReceive)
	if err != nil {
		return plan, err
	}
	receive, err := matchAutoFiles(incoming, answer.AllowSend)
	if err != nil {
		return plan, err
	}
	plan.Manual = manual + len(outgoing) - len(send) + len(incoming) - len(receive)
	s := &autoSession{ID: answer.SessionID, ProfileID: p.ID, PeerID: p.PeerID, RemoteGrant: v.RemoteGrant, LocalEpoch: p.AutoEpoch, RemoteEpoch: answer.Epoch, Expiry: time.Now().Add(autoTTL), Send: send, Receive: receive, ReceiveClaims: map[string]string{}, SendClaims: map[string]string{}}
	if err = a.withPreviewRevision(p, v, func() error { return a.storeAutoSession(s) }); err != nil {
		return plan, err
	}
	plan.Outgoing = autoFiles(send)
	plan.Incoming = autoFiles(receive)
	plan.Permit = AutoSendPermit{SessionID: s.ID, SourceEpoch: s.LocalEpoch, TargetEpoch: s.RemoteEpoch}
	return plan, nil
}
func validPermit(permit *AutoSendPermit) bool {
	return permit != nil && validGrantWire(permit.SessionID) && validGrantWire(permit.SourceEpoch) && validGrantWire(permit.TargetEpoch)
}
func permittedFile(file transfer.File, t autoTuple) bool {
	return file.Path == t.File.Path && file.Size == t.File.Size && file.SHA256 == t.File.SHA256
}

// Called outside app.mu by sender before requesting actual network writes.
func (a *App) checkAutoSend(profileID, peerID, remoteGrant string, permit *AutoSendPermit, files []transfer.File) error {
	if !validPermit(permit) {
		return errors.New("automatic sync permit unavailable")
	}
	p, err := a.activeGrant(profileID)
	if err != nil {
		return err
	}
	if modeOf(p) != "safe" || p.AutoEpoch != permit.SourceEpoch || p.PeerID != peerID || p.RemoteGrantID != remoteGrant {
		return errors.New("automatic sync consent changed")
	}
	a.autoMu.Lock()
	defer a.autoMu.Unlock()
	s := a.autoSessions[permit.SessionID]
	if s == nil || time.Now().After(s.Expiry) || s.ProfileID != profileID || s.PeerID != peerID || s.RemoteGrant != remoteGrant || s.LocalEpoch != permit.SourceEpoch || s.RemoteEpoch != permit.TargetEpoch {
		return errors.New("automatic sync session expired or changed; review manually")
	}
	if len(files) == 0 || len(files) > autoFileLimit {
		return errors.New("invalid automatic file selection")
	}
	seen := map[string]bool{}
	for _, f := range files {
		t, ok := s.Send[f.Path]
		if !ok || seen[f.Path] || !permittedFile(f, t) {
			return errors.New("file not authorized for automatic transfer")
		}
		seen[f.Path] = true
	}
	return nil
}

// The caller holds syncGate read and the profile snapshot is stable. Only a
// new sender client ID can claim an allowed receive path; idempotent existing
// receiver IDs are handled by the peer router before admission.
func (a *App) authorizeAutoOffer(p Profile, peerID, sourceGrant string, permit *AutoSendPermit, files []transfer.File, clientID string) (AutoOfferPermit, error) {
	var out AutoOfferPermit
	if !validPermit(permit) || modeOf(p) != "safe" || p.PeerID != peerID || p.AutoEpoch != permit.TargetEpoch || p.RemoteGrantID != sourceGrant {
		return out, errors.New("automatic receive consent missing")
	}
	a.autoMu.Lock()
	defer a.autoMu.Unlock()
	s := a.autoSessions[permit.SessionID]
	if s == nil || time.Now().After(s.Expiry) || s.ProfileID != p.ID || s.PeerID != peerID || s.RemoteGrant != sourceGrant || s.LocalEpoch != permit.TargetEpoch || s.RemoteEpoch != permit.SourceEpoch {
		return out, errors.New("automatic receive session expired or invalid")
	}
	if len(files) == 0 || len(files) > autoFileLimit {
		return out, errors.New("invalid automatic offer")
	}
	seen := map[string]bool{}
	for _, f := range files {
		t, ok := s.Receive[f.Path]
		if !ok || seen[f.Path] || !permittedFile(f, t) {
			return out, errors.New("incoming file not authorized by safe comparison")
		}
		if claimed := s.ReceiveClaims[f.Path]; claimed != "" && claimed != clientID {
			return out, errors.New("automatic path already offered")
		}
		seen[f.Path] = true
	}
	for _, f := range files {
		s.ReceiveClaims[f.Path] = clientID
	}
	return AutoOfferPermit{SessionID: s.ID, ProfileID: p.ID, PeerID: peerID, SourceGrantID: sourceGrant, LocalEpoch: s.LocalEpoch, RemoteEpoch: s.RemoteEpoch, ClientID: clientID, Expiry: s.Expiry}, nil
}
func (a *App) authorizeAutoPull(p Profile, peerID, returnGrant string, permit *AutoSendPermit, paths []syncplan.File) (AutoSendPermit, error) {
	var out AutoSendPermit
	if !validPermit(permit) || modeOf(p) != "safe" || p.PeerID != peerID || p.AutoEpoch != permit.TargetEpoch || p.RemoteGrantID != returnGrant {
		return out, errors.New("automatic pull consent missing")
	}
	a.autoMu.Lock()
	defer a.autoMu.Unlock()
	s := a.autoSessions[permit.SessionID]
	if s == nil || time.Now().After(s.Expiry) || s.ProfileID != p.ID || s.PeerID != peerID || s.RemoteGrant != returnGrant || s.LocalEpoch != permit.TargetEpoch || s.RemoteEpoch != permit.SourceEpoch {
		return out, errors.New("automatic pull session expired or invalid")
	}
	if len(paths) == 0 || len(paths) > autoFileLimit {
		return out, errors.New("invalid automatic pull")
	}
	seen := map[string]bool{}
	for _, f := range paths {
		t, ok := s.Send[f.Path]
		if !ok || seen[f.Path] || t.File != f {
			return out, errors.New("requested path not authorized for automatic pull")
		}
		if s.SendClaims[f.Path] != "" {
			return out, errors.New("automatic path already requested")
		}
		seen[f.Path] = true
	}
	for _, f := range paths {
		s.SendClaims[f.Path] = returnGrant
	}
	return AutoSendPermit{SessionID: s.ID, SourceEpoch: s.LocalEpoch, TargetEpoch: s.RemoteEpoch}, nil
}
func (a *App) autoOffer(id string) (AutoOfferPermit, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	p, ok := a.disk.AutoOffers[id]
	return p, ok
}
func (a *App) autoPermitCurrent(p Profile, offerID string, permit AutoOfferPermit) bool {
	if modeOf(p) != "safe" || p.ID != permit.ProfileID || p.PeerID != permit.PeerID || p.AutoEpoch != permit.LocalEpoch || time.Now().After(permit.Expiry) {
		return false
	}
	actual, ok := a.autoOffer(offerID)
	if !ok || actual != permit {
		return false
	}
	if _, ok = a.id.Peer(p.PeerID); !ok {
		return false
	}
	a.autoMu.Lock()
	defer a.autoMu.Unlock()
	s := a.autoSessions[permit.SessionID]
	return s != nil && time.Now().Before(s.Expiry) && s.ProfileID == p.ID && s.PeerID == p.PeerID && s.RemoteGrant == permit.SourceGrantID && s.LocalEpoch == permit.LocalEpoch && s.RemoteEpoch == permit.RemoteEpoch
}

// Recheck before every live-root write. The caller's syncGate read lease
// prevents a mode/permission change racing the actual verified publication.
func (a *App) checkAutoCommit(p Profile, offerID string, acts []incomingAction, permit AutoOfferPermit) error {
	current, err := a.activeGrant(p.ID)
	if err != nil {
		return err
	}
	if !a.autoPermitCurrent(current, offerID, permit) {
		return errors.New("automatic review expired or consent changed; review manually")
	}
	a.autoMu.Lock()
	defer a.autoMu.Unlock()
	s := a.autoSessions[permit.SessionID]
	if s == nil {
		return errors.New("automatic session unavailable")
	}
	for _, act := range acts {
		if act.Kind != "add" && act.Kind != "replace" && act.Kind != "skip" {
			return fmt.Errorf("file %s requires manual conflict review", act.Target)
		}
		t, ok := s.Receive[act.File.Path]
		if !ok || t.File != act.File || act.Target != t.File.Path || s.ReceiveClaims[act.File.Path] != permit.ClientID {
			return errors.New("incoming file not in authorized automatic change set")
		}
		switch act.Kind {
		case "add":
			if t.Expected != nil || act.Expected != nil {
				return errors.New("automatic new-file condition changed")
			}
		case "replace":
			if t.Expected == nil || act.Expected == nil || *t.Expected != *act.Expected {
				return errors.New("automatic previous-file condition changed")
			}
		}
	}
	return nil
}
func (a *App) autoStatusSnapshot() map[string]AutoStatus {
	a.autoMu.Lock()
	defer a.autoMu.Unlock()
	out := map[string]AutoStatus{}
	for id, s := range a.autoStatus {
		out[id] = s
	}
	return out
}
