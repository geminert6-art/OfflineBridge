package app

// Authenticated comparison / background consent protocol and strict manifest envelopes.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"offlinebridge/internal/syncplan"
)

const syncWireLimit = 12 << 20

type compareWire struct {
	Background    bool                `json:"background,omitempty"`
	FilterDigest  string              `json:"filterDigest,omitempty"`
	TargetEpoch   string              `json:"targetEpoch,omitempty"`
	SourceGrantID string              `json:"sourceGrantId"`
	Auto          *AutoCompareRequest `json:"auto,omitempty"`
	Name          string              `json:"name"`
	GrantID       string              `json:"grantId,omitempty"`
	Files         syncplan.Snapshot   `json:"files"`
}

type compareAnswer struct {
	FilterDigest string             `json:"filterDigest,omitempty"`
	Auto         *AutoCompareAnswer `json:"auto,omitempty"`
	GrantID      string             `json:"grantId"`
	Files        syncplan.Snapshot  `json:"files"`
}

func encodeSyncJSON(v any) ([]byte, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		return nil, err
	}
	if b.Len() > syncWireLimit {
		return nil, errors.New("Synchronization limit exceeded: 12 MiB encoded peer manifest. Choose a smaller linked folder or use matching exclusions on both devices.")
	}
	return b.Bytes(), nil
}

func decodeSyncJSON(body io.Reader, dst any) error {
	b, e := io.ReadAll(io.LimitReader(body, syncWireLimit+1))
	if e != nil {
		return e
	}
	if len(b) > syncWireLimit {
		return errors.New("sync manifest exceeds byte limit")
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if e = d.Decode(dst); e != nil {
		return e
	}
	if e = d.Decode(new(any)); !errors.Is(e, io.EOF) {
		return errors.New("unexpected trailing sync JSON")
	}
	return nil
}

type compareOptions struct {
	Background  bool
	TargetEpoch string
	Auto        *AutoCompareRequest
}

func (a *App) remoteCompare(ctx context.Context, p Profile, local syncplan.Snapshot, wantGrant string, options ...compareOptions) (compareAnswer, error) {
	var out compareAnswer
	a.mu.Lock()
	addr := a.disk.Addresses[p.PeerID]
	a.mu.Unlock()
	if !validAddress(addr) {
		return out, errors.New("peer has no valid LAN address")
	}
	if e := profileValidSnapshot(p, local); e != nil {
		return out, e
	}
	var opt compareOptions
	if len(options) > 1 {
		return out, errors.New("unexpected compare options")
	}
	if len(options) == 1 {
		opt = options[0]
	}
	request, e := encodeSyncJSON(compareWire{Name: p.Name, GrantID: wantGrant, SourceGrantID: p.ID, Files: local, Auto: opt.Auto, Background: opt.Background, TargetEpoch: opt.TargetEpoch, FilterDigest: p.FilterDigest})
	if e != nil {
		return out, e
	}
	req, e := http.NewRequestWithContext(ctx, "POST", "https://"+addr+"/v1/sync/compare", bytes.NewReader(request))
	if e != nil {
		return out, e
	}
	req.Header.Set("Content-Type", "application/json")
	if p.RemoteGrantID != "" {
		if wantGrant != p.RemoteGrantID {
			return out, errRemoteLineage
		}
		req.Header.Set("X-OfflineBridge-Grant-ID", wantGrant)
		req.Header.Set("X-OfflineBridge-Source-Grant", p.ID)
		req.Header.Set("X-OfflineBridge-Filter-Digest", p.FilterDigest)
	}
	if opt.Background {
		req.Header.Set("X-OfflineBridge-Background", "1")
		req.Header.Set("X-OfflineBridge-Consent-Epoch", opt.TargetEpoch)
	}
	c := a.syncWorkClient(p.PeerID)
	defer c.CloseIdleConnections()
	resp, e := c.Do(req)
	if e != nil {
		return out, syncPeerWaitFailure(ctx, e)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		if e := decodePeerResponse(resp, nil); e != nil {
			return out, backgroundErr(e)
		}
		return out, errors.New("unexpected peer compare response")
	}
	if e = decodeSyncJSON(resp.Body, &out); e != nil {
		return out, syncPeerWaitFailure(ctx, e)
	}
	if !validGrantWire(out.GrantID) || (wantGrant != "" && out.GrantID != wantGrant) {
		return out, errors.New("remote folder permission changed; preview again")
	}
	if e = profileMatchesFilter(p, out.FilterDigest); e != nil {
		return out, e
	}
	if e = profileValidSnapshot(p, out.Files); e != nil {
		return out, e
	}
	return out, nil
}

func urlQuery(s string) string { return url.QueryEscape(s) }

var errPeerBackgroundOff = errors.New("both devices must enable background comparisons")

type backgroundProbe struct {
	FilterDigest  string `json:"filterDigest,omitempty"`
	Name          string `json:"name"`
	GrantID       string `json:"grantId"`
	SourceGrantID string `json:"sourceGrantId"`
}

type backgroundProof struct {
	FilterDigest string `json:"filterDigest,omitempty"`
	GrantID      string `json:"grantId"`
	Mode         string `json:"mode"`
	Epoch        string `json:"epoch"`
}

func backgroundErr(e error) error {
	var pe *peerHTTPError
	if errors.As(e, &pe) && pe.Code == 403 && pe.Message == errPeerBackgroundOff.Error() {
		return errPeerBackgroundOff
	}
	return e
}

// This probe contains no filenames, counts or hashes, and does not scan disk.
// The actual compare revalidates both grant IDs and this exact consent epoch.
func (a *App) handleSyncBackground(w http.ResponseWriter, r *http.Request, peerID string) {
	var in backgroundProbe
	if e := readJSON(w, r, &in); e != nil {
		fail(w, 400, e)
		return
	}
	a.syncGate.RLock()
	defer a.syncGate.RUnlock()
	p, ok := a.getProfile(in.GrantID)
	if !ok || !p.Enabled || p.PeerID != peerID || p.Name != in.Name || !validGrantWire(in.SourceGrantID) || p.RemoteGrantID != in.SourceGrantID {
		fail(w, 403, errRemoteLineage)
		return
	}
	if e := profileMatchesFilter(p, in.FilterDigest); e != nil {
		fail(w, 403, e)
		return
	}
	if modeOf(p) == "off" || !validGrantWire(p.AutoEpoch) {
		fail(w, 403, errPeerBackgroundOff)
		return
	}
	writeJSON(w, 200, backgroundProof{GrantID: p.ID, Mode: modeOf(p), Epoch: p.AutoEpoch, FilterDigest: p.FilterDigest})
}

func (a *App) remoteBackground(ctx context.Context, p Profile) (backgroundProof, error) {
	var answer backgroundProof
	a.mu.Lock()
	addr := a.disk.Addresses[p.PeerID]
	a.mu.Unlock()
	c := a.peerClient(p.PeerID)
	defer c.CloseIdleConnections()
	e := peerJSON(ctx, c, addr, "POST", "/v1/sync/background", backgroundProbe{Name: p.Name, GrantID: p.RemoteGrantID, SourceGrantID: p.ID, FilterDigest: p.FilterDigest}, &answer)
	if e != nil {
		return answer, backgroundErr(e)
	}
	if e := profileMatchesFilter(p, answer.FilterDigest); e != nil {
		return answer, e
	}
	if answer.GrantID != p.RemoteGrantID || !validGrantWire(answer.Epoch) || (answer.Mode != "review" && answer.Mode != "safe") {
		return answer, errPeerBackgroundOff
	}
	return answer, nil
}

func (a *App) checkBackgroundGate(p Profile, peer, source, epoch string) error {
	if !p.Enabled || p.PeerID != peer || !validGrantWire(source) || p.RemoteGrantID != source {
		return errRemoteLineage
	}
	if modeOf(p) == "off" || !validGrantWire(epoch) || p.AutoEpoch != epoch {
		return errPeerBackgroundOff
	}
	return nil
}

func peerIndexError(e error) error {
	if errors.Is(e, context.DeadlineExceeded) {
		return errSyncWorkTimeout
	}
	if msg, ok := syncplan.IndexLimitMessage(e); ok {
		return errors.New(msg)
	}
	return errors.New("folder could not be safely indexed")
}
func (a *App) handleSyncManifest(w http.ResponseWriter, r *http.Request, peerID string) {
	p, ok := a.profileByName(peerID, r.URL.Query().Get("name"))
	if !ok {
		fail(w, 404, errors.New("matching authorized sync folder not found"))
		return
	}
	if r.URL.Query().Get("grantId") != p.ID || !validGrantWire(p.RemoteGrantID) || r.URL.Query().Get("sourceGrantId") != p.RemoteGrantID {
		fail(w, 403, errors.New("current linked source and destination folder permissions are required"))
		return
	}
	if e := profileMatchesFilter(p, r.URL.Query().Get("filterDigest")); e != nil {
		fail(w, 403, e)
		return
	}
	scoped, done, ok := a.beginProfileRequest(p.ID, false, w, r)
	if !ok {
		fail(w, 409, errors.New("folder permission is closing or busy"))
		return
	}
	defer done()
	a.syncGate.RLock()
	defer a.syncGate.RUnlock()
	if live, e := a.activeGrant(p.ID); e != nil || live.RemoteGrantID != p.RemoteGrantID || live.FilterDigest != p.FilterDigest {
		fail(w, 409, errors.New("folder grant changed"))
		return
	}
	end, ok := a.admitIndex(p.ID)
	if !ok {
		fail(w, 429, errors.New("folder is already indexing"))
		return
	}
	defer end()
	ctx, stop := beginSyncWork(scoped, w, folderWorkBudget)
	defer stop()
	lease, finish, leaseErr := a.beginSyncLease(ctx, p.ID)
	if leaseErr != nil {
		fail(w, 409, leaseErr)
		return
	}
	defer finish()
	s, e := scanGranted(lease, p)
	if e != nil {
		fail(w, 409, peerIndexError(syncWorkFailure(lease, e)))
		return
	}
	b, e := encodeSyncJSON(s)
	if e != nil {
		fail(w, 413, e)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-OfflineBridge-Grant-ID", p.ID)
	w.Header().Set("X-OfflineBridge-Filter-Digest", p.FilterDigest)
	_, _ = w.Write(b)
}

func (a *App) handleSyncCompare(w http.ResponseWriter, r *http.Request, peerID string) {
	media, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if e != nil || media != "application/json" {
		fail(w, 400, errors.New("JSON content type required"))
		return
	}
	// Once a peer already knows the linked grant, register its request
	// before decoding the possible large manifest. This allows consent
	// withdrawal to interrupt a slow body as well as an active disk scan.
	// Initial manual rendezvous has no linked target ID yet: no local gate
	// or scan is held until the bounded request has been completely parsed.
	headerGrant := r.Header.Get("X-OfflineBridge-Grant-ID")
	headerSource := r.Header.Get("X-OfflineBridge-Source-Grant")
	headerBackground := r.Header.Get("X-OfflineBridge-Background")
	headerFilter := r.Header.Get("X-OfflineBridge-Filter-Digest")
	scoped := r.Context()
	if headerGrant != "" || headerSource != "" || headerBackground != "" {
		p, ok := a.getProfile(headerGrant)
		if !ok || !validGrantWire(headerGrant) || !validGrantWire(headerSource) || p.PeerID != peerID || !p.Enabled || p.RemoteGrantID != headerSource {
			fail(w, 403, errRemoteLineage)
			return
		}
		if e := profileMatchesFilter(p, headerFilter); e != nil {
			fail(w, 403, e)
			return
		}
		if headerBackground != "" && headerBackground != "1" {
			fail(w, 400, errors.New("invalid background flag"))
			return
		}
		var finish func()
		scoped, finish, ok = a.beginProfileRequest(p.ID, headerBackground != "", w, r)
		if !ok {
			fail(w, 409, errors.New("folder permission is closing or busy"))
			return
		}
		defer finish()
		if headerBackground != "" {
			a.syncGate.RLock()
			live, ok := a.getProfile(p.ID)
			why := errRemoteLineage
			if ok {
				why = a.checkBackgroundGate(live, peerID, headerSource, r.Header.Get("X-OfflineBridge-Consent-Epoch"))
			}
			a.syncGate.RUnlock()
			if why != nil {
				fail(w, 403, why)
				return
			}
		}
	}
	var in compareWire
	if e = decodeSyncJSON(contextReader{ctx: scoped, r: r.Body}, &in); e != nil || in.Files == nil {
		fail(w, 400, errors.New("invalid or incomplete peer manifest"))
		return
	}
	p, ok := a.profileByName(peerID, in.Name)
	if !ok || in.GrantID != "" && in.GrantID != p.ID {
		fail(w, 403, errors.New("matching current folder permission required"))
		return
	}
	if headerGrant != "" {
		if in.GrantID != headerGrant || in.SourceGrantID != headerSource || in.FilterDigest != headerFilter || in.Background != (headerBackground != "") || in.Background && in.TargetEpoch != r.Header.Get("X-OfflineBridge-Consent-Epoch") {
			fail(w, 400, errors.New("inconsistent folder permissions in comparison"))
			return
		}
	} else {
		var finish func()
		scoped, finish, ok = a.beginProfileRequest(p.ID, in.Background, w, r)
		if !ok {
			fail(w, 409, errors.New("folder permission is closing or busy"))
			return
		}
		defer finish()
	}
	a.syncGate.RLock()
	defer a.syncGate.RUnlock()
	p, ok = a.getProfile(p.ID)
	if !ok || !p.Enabled || p.PeerID != peerID || p.Name != in.Name || scoped.Err() != nil {
		fail(w, 403, errRemoteLineage)
		return
	}
	if e = profileMatchesFilter(p, in.FilterDigest); e != nil {
		fail(w, 403, e)
		return
	}
	if p.FilterDigest != "" && in.GrantID != p.ID {
		fail(w, 403, errRemoteLineage)
		return
	}
	if e = profileValidSnapshot(p, in.Files); e != nil {
		fail(w, 400, errors.New("invalid or excluded peer manifest path"))
		return
	}
	if in.Background {
		if e = a.checkBackgroundGate(p, peerID, in.SourceGrantID, in.TargetEpoch); e != nil {
			fail(w, 403, e)
			return
		}
		if in.GrantID != p.ID {
			fail(w, 403, errRemoteLineage)
			return
		}
	} else if in.Auto != nil || in.TargetEpoch != "" || r.Header.Get("X-OfflineBridge-Background") != "" {
		fail(w, 400, errors.New("automatic consent requires a background comparison"))
		return
	}
	if !validGrantWire(in.SourceGrantID) || in.Auto != nil && (in.Auto.SourceGrantID != in.SourceGrantID || in.GrantID != p.ID || p.RemoteGrantID == "") {
		fail(w, 403, errUnboundLineage)
		return
	}
	if p.RemoteGrantID != "" && p.RemoteGrantID != in.SourceGrantID {
		fail(w, 403, errRemoteLineage)
		return
	}
	if _, e = a.activeGrant(p.ID); e != nil {
		fail(w, 409, errors.New("folder grant changed"))
		return
	}
	if !in.Background {
		a.idle.forget(p.ID)
	}
	end, ok := a.admitIndex(p.ID)
	if !ok {
		fail(w, 429, errors.New("folder is already indexing"))
		return
	}
	defer end()
	ctx, stop := beginSyncWork(scoped, w, folderWorkBudget)
	defer stop()
	lease, finish, leaseErr := a.beginSyncLease(ctx, p.ID)
	if leaseErr != nil {
		fail(w, 409, leaseErr)
		return
	}
	defer finish()
	witness, e := a.captureCheckpoint(p, in.SourceGrantID)
	if e != nil {
		fail(w, 409, errors.New("shared folder checkpoint unavailable"))
		return
	}
	s, e := scanGranted(lease, p)
	if e != nil {
		fail(w, 409, peerIndexError(syncWorkFailure(lease, e)))
		return
	}
	// Confirm only agreed entries in the exact exchanged snapshots. No writes
	// into user folders, no blind baseline advance for a divergent path.
	if p.RemoteGrantID == "" {
		if _, e = syncplan.Plan(nil, s, in.Files); e != nil {
			fail(w, 409, errors.New("incompatible folder manifests"))
			return
		}
	}
	p, e = a.bindLineage(p, in.SourceGrantID, !in.Background)
	if e != nil {
		fail(w, 409, e)
		return
	}
	var auto *AutoCompareAnswer
	_, _, e = a.reconcileFrom(p, s, in.Files, witness, func(base syncplan.Snapshot) error {
		if er := lease.Err(); er != nil {
			return er
		}
		var er error
		auto, er = a.makeAutoAnswer(p, peerID, in.Auto, s, in.Files, base)
		return er
	})
	if e != nil {
		if errors.Is(lease.Err(), context.DeadlineExceeded) {
			fail(w, 409, errSyncWorkTimeout)
		} else if errors.Is(e, errCheckpointAdvanced) {
			fail(w, 409, errCheckpointAdvanced)
		} else {
			fail(w, 409, errors.New("comparison, checkpoint or requested automatic session unavailable"))
		}
		return
	}
	if e = lease.Err(); e != nil {
		fail(w, 409, syncWorkFailure(lease, e))
		return
	}
	b, e := encodeSyncJSON(compareAnswer{GrantID: p.ID, Files: s, Auto: auto, FilterDigest: p.FilterDigest})
	if e != nil {
		fail(w, 413, e)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(b)
}

// The outer manifest/type fields must be unique too. Native JSON decoding
// would otherwise allow a second "files" or "grantId" to silently win.
func parseCompareEnvelope(raw []byte, request bool) (name, grant, source, epoch, filter string, background bool, files syncplan.Snapshot, auto json.RawMessage, err error) {
	if len(raw) > syncWireLimit {
		err = errors.New("oversized compare envelope")
		return
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	t, e := d.Token()
	if e != nil || t != json.Delim('{') {
		err = errors.New("invalid compare envelope")
		return
	}
	mask := byte(0)
	for d.More() {
		k, e := d.Token()
		if e != nil {
			err = e
			return
		}
		var bit byte
		switch k {
		case "name":
			if !request {
				err = errors.New("unexpected compare field")
				return
			}
			bit = 1
			e = d.Decode(&name)
		case "grantId":
			bit = 2
			e = d.Decode(&grant)
		case "sourceGrantId":
			if !request {
				err = errors.New("unexpected compare sender grant")
				return
			}
			bit = 16
			e = d.Decode(&source)
		case "background":
			if !request {
				err = errors.New("unexpected compare option")
				return
			}
			bit = 32
			var flag *bool
			e = d.Decode(&flag)
			if e == nil && flag == nil {
				err = errors.New("null background flag")
				return
			}
			if flag != nil {
				background = *flag
			}
		case "targetEpoch":
			if !request {
				err = errors.New("unexpected compare epoch")
				return
			}
			bit = 64
			e = d.Decode(&epoch)
		case "filterDigest":
			bit = 128
			var digest *string
			e = d.Decode(&digest)
			if e == nil && digest == nil {
				err = errors.New("null exclusion digest")
				return
			}
			if digest != nil {
				filter = *digest
			}
		case "files":
			bit = 4
			e = d.Decode(&files)
		case "auto":
			bit = 8
			e = d.Decode(&auto)
			if e == nil && (len(auto) == 0 || bytes.Equal(auto, []byte("null")) || len(auto) > 1<<20) {
				err = errors.New("invalid automatic comparison fields")
				return
			}
		default:
			err = errors.New("unexpected compare field")
			return
		}
		if e != nil {
			err = e
			return
		}
		if mask&bit != 0 {
			err = errors.New("duplicate compare field")
			return
		}
		mask |= bit
	}
	if t, e = d.Token(); e != nil || t != json.Delim('}') || mask&4 == 0 || request && (mask&1 == 0 || mask&16 == 0 || !validGrantWire(source)) || !request && mask&2 == 0 {
		err = errors.New("incomplete compare envelope")
		return
	}
	if e = d.Decode(new(any)); !errors.Is(e, io.EOF) {
		err = errors.New("invalid trailing compare data")
	}
	return
}

func (v *compareWire) UnmarshalJSON(b []byte) error {
	name, id, source, epoch, filter, background, s, auto, e := parseCompareEnvelope(b, true)
	if e != nil {
		return e
	}
	*v = compareWire{Name: name, GrantID: id, SourceGrantID: source, TargetEpoch: epoch, Background: background, Files: s, FilterDigest: filter}
	if auto != nil {
		var opt AutoCompareRequest
		if e = decodeStrict(auto, &opt, true); e != nil {
			return e
		}
		if !validGrantWire(opt.SourceGrantID) || !validGrantWire(opt.SourceEpoch) {
			return errors.New("invalid source sync permission")
		}
		v.Auto = &opt
	}
	return nil
}

func (v *compareAnswer) UnmarshalJSON(b []byte) error {
	_, id, _, _, filter, _, s, auto, e := parseCompareEnvelope(b, false)
	if e != nil {
		return e
	}
	*v = compareAnswer{GrantID: id, Files: s, FilterDigest: filter}
	if auto != nil {
		var opt AutoCompareAnswer
		if e = decodeStrict(auto, &opt, true); e != nil {
			return e
		}
		v.Auto = &opt
	}
	return nil
}
