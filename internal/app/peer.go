package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"offlinebridge/internal/identity"
	"offlinebridge/internal/syncplan"
	"offlinebridge/internal/transfer"
)

type pairWire struct {
	Token   string `json:"token"`
	Name    string `json:"name"`
	Address string `json:"address"`
}
type pairResponse struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}
type offerWire struct {
	FilterDigest  string                    `json:"filterDigest,omitempty"`
	Files         []transfer.File           `json:"files"`
	Profile       string                    `json:"profile,omitempty"`
	ClientID      string                    `json:"clientId"`
	GrantID       string                    `json:"grantId,omitempty"`
	SourceGrantID string                    `json:"sourceGrantId,omitempty"`
	Auto          *AutoSendPermit           `json:"auto,omitempty"`
	Ancestors     map[string]*syncplan.File `json:"ancestors,omitempty"`
}

func safeName(s string) bool {
	if s == "" || len(s) > 128 || strings.TrimSpace(s) != s || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return false
		}
	}
	return true
}
func (a *App) peerClient(id string) *http.Client {
	t := &http.Transport{TLSClientConfig: a.id.ClientTLS(id), Proxy: nil, DialContext: (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext, TLSHandshakeTimeout: 8 * time.Second, ResponseHeaderTimeout: 30 * time.Second, IdleConnTimeout: 15 * time.Second, MaxIdleConnsPerHost: 2, MaxConnsPerHost: 4, DisableCompression: true}
	return &http.Client{Transport: t, Timeout: 100 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("peer redirects denied") }}
}
func peerJSON(ctx context.Context, client *http.Client, address, verb, route string, input, output any) error {
	if !validAddress(address) {
		return errors.New("Only explicit local-network IP addresses are allowed")
	}
	var body io.Reader
	if input != nil {
		b, err := json.Marshal(input)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, verb, "https://"+address+route, body)
	if err != nil {
		return err
	}
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return decodePeerResponse(resp, output)
}
func decodePeerResponse(resp *http.Response, out any) error {
	r := io.LimitReader(resp.Body, maxJSON+1)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var msg struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(r).Decode(&msg)
		if len(msg.Error) > 240 {
			msg.Error = msg.Error[:240]
		}
		if msg.Error == "" {
			msg.Error = http.StatusText(resp.StatusCode)
		}
		return &peerHTTPError{Code: resp.StatusCode, Message: msg.Error}
	}
	if out == nil {
		_, err := io.Copy(io.Discard, r)
		return err
	}
	raw, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	return decodeStrict(raw, out, false)
}
func (a *App) handlePeer(w http.ResponseWriter, r *http.Request) {
	if !a.beginHandler() {
		fail(w, 503, errors.New("OfflineBridge shutting down"))
		return
	}
	defer a.handlerWG.Done()
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	if r.TLS == nil || len(r.TLS.PeerCertificates) != 1 {
		fail(w, 401, errors.New("client identity required"))
		return
	}
	if !validAddress(r.RemoteAddr) {
		fail(w, 403, errors.New("peer must be on the local network"))
		return
	}
	cert := r.TLS.PeerCertificates[0]
	now := time.Now()
	if now.Before(cert.NotBefore) || now.After(cert.NotAfter) {
		fail(w, 401, errors.New("client certificate invalid"))
		return
	}
	peerID := identity.FingerprintDER(cert.Raw)
	if peerID == a.id.Local().ID {
		fail(w, 403, errors.New("self connection refused"))
		return
	}
	// A one-use QR invitation gives permission to ask, not authorization to transfer.
	switch r.URL.Path {
	case "/v1/pair":
		if method(w, r, "POST") {
			a.handleIncomingPair(w, r, peerID)
		}
		return
	case "/v1/pair/status":
		if method(w, r, "POST") {
			a.handlePairStatus(w, r, peerID)
		}
		return
	}
	ctx, done, ok := a.beginPeerRequest(peerID, w, r)
	if !ok {
		fail(w, 403, errors.New("device is being revoked"))
		return
	}
	defer done()
	r = r.WithContext(ctx)
	a.peerGate.RLock()
	defer a.peerGate.RUnlock()
	if _, ok := a.id.Peer(peerID); !ok {
		fail(w, 403, errors.New("device is not paired"))
		return
	}
	a.mu.Lock()
	a.seen[peerID] = time.Now()
	a.mu.Unlock()
	switch r.URL.Path {
	case "/v1/ping":
		if method(w, r, "GET") {
			writeJSON(w, 200, map[string]string{"id": a.id.Local().ID, "version": Version})
		}
	case "/v1/offer":
		if !method(w, r, "POST") {
			return
		}
		var in offerWire
		if err := readJSON(w, r, &in); err != nil {
			fail(w, 400, err)
			return
		}
		profileID := ""
		var localProfile Profile
		if in.Profile != "" {
			p, ok := a.profileByName(peerID, in.Profile)
			if !ok {
				fail(w, 403, errors.New("no matching local sync profile"))
				return
			}
			ctx, finished, admitted := a.beginProfileRequest(p.ID, in.Auto != nil, w, r)
			if !admitted {
				fail(w, 403, errors.New("folder permission is closing"))
				return
			}
			defer finished()
			r = r.WithContext(ctx)
			a.syncGate.RLock()
			defer a.syncGate.RUnlock()
			p, ok = a.profileByName(peerID, in.Profile)
			if !ok || !validGrantWire(in.GrantID) || p.ID != in.GrantID || !validGrantWire(in.SourceGrantID) || p.RemoteGrantID != in.SourceGrantID {
				fail(w, 403, errors.New("no matching current local sync profile"))
				return
			}
			if _, err := a.activeGrant(p.ID); err != nil {
				fail(w, 409, errors.New("local sync folder permission changed"))
				return
			}
			if e := profileMatchesFilter(p, in.FilterDigest); e != nil {
				fail(w, 403, e)
				return
			}
			filter, e := profileFilter(p)
			if e != nil {
				fail(w, 403, e)
				return
			}
			for _, f := range in.Files {
				if e = filter.CheckPaths(f.Path); e != nil {
					fail(w, 403, e)
					return
				}
			}
			profileID = p.ID
			localProfile = p
		} else if in.GrantID != "" || in.Auto != nil || in.SourceGrantID != "" || in.FilterDigest != "" {
			fail(w, 400, errors.New("grant without profile"))
			return
		}
		if len(in.ClientID) < 16 || len(in.ClientID) > 64 {
			fail(w, 400, errors.New("invalid sender transfer ID"))
			return
		}
		for i := range in.Files {
			in.Files[i].SHA256 = strings.ToLower(in.Files[i].SHA256)
		}
		var digest string
		if profileID != "" {
			if err := validateSendAncestors(in.Files, in.Ancestors); err != nil {
				fail(w, 400, errors.New("sync offer requires exact per-file ancestry"))
				return
			}
			digest = ancestorDigest(in.Ancestors)
		} else if in.Ancestors != nil {
			fail(w, 400, errors.New("ancestry is only allowed for sync offers"))
			return
		}
		key := peerID + ":" + in.ClientID
		a.mu.Lock()
		if a.respondExistingOfferLocked(w, peerID, key, profileID, digest, in) {
			a.mu.Unlock()
			return
		}
		a.mu.Unlock()
		var ancestors map[string]SyncAncestorPair
		if profileID != "" {
			var captureErr error
			ancestors, captureErr = a.captureOfferAncestors(localProfile, in.Files, in.Ancestors)
			if captureErr != nil {
				fail(w, 409, errors.New("folder ancestry could not be safely recorded"))
				return
			}
		}
		a.mu.Lock()
		if a.respondExistingOfferLocked(w, peerID, key, profileID, digest, in) {
			a.mu.Unlock()
			return
		}
		a.pruneOfferKeysLocked()
		if len(a.disk.OfferKeys) >= 10000 {
			a.mu.Unlock()
			fail(w, 429, errors.New("offer history limit reached"))
			return
		}
		var autoPermit AutoOfferPermit
		if in.Auto != nil {
			var authErr error
			autoPermit, authErr = a.authorizeAutoOffer(localProfile, peerID, in.SourceGrantID, in.Auto, in.Files, in.ClientID)
			if authErr != nil {
				a.mu.Unlock()
				fail(w, 403, errors.New("automatic offer not authorized; review manually"))
				return
			}
		}
		var offer transfer.Offer
		var err error
		if profileID != "" {
			offer, err = a.rx.CreatePinnedOffer(peerID, in.Files)
		} else {
			offer, err = a.rx.CreateOffer(peerID, in.Files)
		}
		if err != nil {
			a.mu.Unlock()
			fail(w, 400, errors.New("invalid or excessive file offer"))
			return
		}
		a.pruneOfferKeysLocked()
		a.disk.OfferKeys[key] = offer.ID
		if in.Auto != nil {
			if a.disk.AutoOffers == nil {
				a.disk.AutoOffers = map[string]AutoOfferPermit{}
			}
			a.disk.AutoOffers[offer.ID] = autoPermit
		}
		if in.Profile != "" {
			a.disk.SyncOffers[offer.ID] = profileID
			if a.disk.SyncSourceGrants == nil {
				a.disk.SyncSourceGrants = map[string]string{}
			}
			a.disk.SyncSourceGrants[offer.ID] = in.SourceGrantID
			if a.disk.SyncAncestors == nil {
				a.disk.SyncAncestors = map[string]map[string]SyncAncestorPair{}
			}
			if a.disk.SyncAncestorDigest == nil {
				a.disk.SyncAncestorDigest = map[string]string{}
			}
			a.disk.SyncAncestors[offer.ID] = ancestors
			a.disk.SyncAncestorDigest[offer.ID] = digest
		}
		err = a.saveLocked()
		if err != nil {
			delete(a.disk.OfferKeys, key)
			delete(a.disk.SyncOffers, offer.ID)
			delete(a.disk.SyncSourceGrants, offer.ID)
			delete(a.disk.SyncAncestors, offer.ID)
			delete(a.disk.SyncAncestorDigest, offer.ID)
			delete(a.disk.AutoOffers, offer.ID)
		}
		a.mu.Unlock()
		if err != nil {
			_ = a.rx.Reject(offer.ID)
			_ = a.rx.UnpinReceipt(offer.ID)
			fail(w, 500, errors.New("cannot persist offer"))
			return
		}
		writeJSON(w, 201, offer)
	case "/v1/sync/policy":
		if method(w, r, "POST") {
			a.handleSyncPolicy(w, r, peerID)
		}
	case "/v1/sync/presence":
		if method(w, r, "POST") {
			a.handleSyncPresence(w, r, peerID)
		}
	case "/v1/sync/idle":
		if method(w, r, "POST") {
			a.handleSyncIdle(w, r, peerID)
		}
	case "/v1/sync/background":
		if method(w, r, "POST") {
			a.handleSyncBackground(w, r, peerID)
		}
	case "/v1/sync/compare":
		if method(w, r, "POST") {
			a.handleSyncCompare(w, r, peerID)
		}
	case "/v1/sync/manifest":
		if method(w, r, "GET") {
			a.handleSyncManifest(w, r, peerID)
		}
	case "/v1/sync/pull":
		if method(w, r, "POST") {
			a.handleSyncPull(w, r, peerID)
		}
	default:
		if strings.HasPrefix(r.URL.Path, "/v1/offer/") {
			a.handleOfferOperation(w, r, peerID)
			return
		}
		fail(w, 404, errors.New("unknown peer endpoint"))
	}
}
func (a *App) handleIncomingPair(w http.ResponseWriter, r *http.Request, peerID string) {
	var in pairWire
	if err := readJSON(w, r, &in); err != nil {
		fail(w, 400, err)
		return
	}
	if !safeName(in.Name) || !validAddress(in.Address) {
		fail(w, 400, errors.New("invalid device name or address"))
		return
	}
	_, port, _ := net.SplitHostPort(in.Address)
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		fail(w, 400, errors.New("invalid peer address"))
		return
	}
	address := net.JoinHostPort(host, port)
	if !validAddress(address) {
		fail(w, 400, errors.New("peer must be on a local network"))
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.purgePairingLocked()
	if p, ok := a.pairing[peerID]; ok && (p.Status == "pending" || p.Status == "connecting") {
		fail(w, 409, errors.New("pairing already in progress for that device"))
		return
	}
	if err = a.id.RedeemInvitation(in.Token); err != nil {
		fail(w, 403, errors.New("invitation expired, invalid or already used"))
		return
	}
	if len(a.pairing) >= 64 {
		fail(w, 429, errors.New("too many pairing requests"))
		return
	}
	request := PairRequest{ID: peerID, Name: in.Name, Address: address, Direction: "incoming", Status: "pending", RequestID: randomID(), Attempt: randomID(), Expiry: time.Now().Add(3 * time.Minute)}
	a.pairing[peerID] = request
	writeJSON(w, 202, pairResponse{ID: request.RequestID, Status: request.Status})
}
func (a *App) purgePairingLocked() {
	now := time.Now()
	for id, p := range a.pairing {
		if now.After(p.Expiry) {
			delete(a.pairing, id)
		}
	}
}
func (a *App) handlePairStatus(w http.ResponseWriter, r *http.Request, peerID string) {
	var in struct {
		ID string `json:"id"`
	}
	if err := readJSON(w, r, &in); err != nil {
		fail(w, 400, err)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.purgePairingLocked()
	p, ok := a.pairing[peerID]
	if !ok || p.RequestID != in.ID || p.Direction != "incoming" {
		fail(w, 404, errors.New("pair request not found"))
		return
	}
	writeJSON(w, 200, pairResponse{ID: p.RequestID, Status: p.Status})
}
func (a *App) startPair(inv identity.Invitation) error {
	if err := a.validatePairInvitation(inv); err != nil {
		return err
	}
	if _, ok := a.id.Peer(inv.Device.ID); ok {
		return errors.New("device already paired; update address instead")
	}
	a.mu.Lock()
	a.purgePairingLocked()
	if _, ok := a.pairing[inv.Device.ID]; ok {
		a.mu.Unlock()
		return errors.New("pair request already pending")
	}
	if len(a.pairing) >= 64 {
		a.mu.Unlock()
		return errors.New("too many pairing requests")
	}
	p := PairRequest{ID: inv.Device.ID, Name: inv.Device.Name, Address: inv.Address, Status: "connecting", Direction: "outgoing", Attempt: randomID(), Expiry: time.Now().Add(3 * time.Minute)}
	a.pairing[p.ID] = p
	a.mu.Unlock()
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		client := a.peerClient(p.ID)
		defer client.CloseIdleConnections()
		ctx, cancel := context.WithTimeout(a.ctx, 3*time.Minute)
		defer cancel()
		var res pairResponse
		err := peerJSON(ctx, client, p.Address, "POST", "/v1/pair", pairWire{Token: inv.Token, Name: a.deviceName(), Address: a.PeerAddress()}, &res)
		if err == nil && res.Status == "pending" && res.ID != "" {
			if !a.updatePair(p.ID, p.Attempt, "pending", res.ID) {
				return
			}
			for ctx.Err() == nil {
				select {
				case <-ctx.Done():
				case <-time.After(time.Second):
				}
				a.mu.Lock()
				current, ok := a.pairing[p.ID]
				a.mu.Unlock()
				if !ok || current.Attempt != p.Attempt || current.Status == "rejected" {
					return
				}
				if err = peerJSON(ctx, client, p.Address, "POST", "/v1/pair/status", map[string]string{"id": res.ID}, &res); err != nil {
					break
				}
				if res.Status == "approved" {
					a.mu.Lock()
					latest, active := a.pairing[p.ID]
					if !active || latest.Direction != "outgoing" || latest.Attempt != p.Attempt || latest.RequestID != res.ID || latest.Status != "pending" || time.Now().After(latest.Expiry) {
						a.mu.Unlock()
						return
					}
					if err = a.id.Trust(inv.Device); err == nil {
						a.disk.Addresses[p.ID] = p.Address
						a.seen[p.ID] = time.Now()
						err = a.saveLocked()
						if err != nil {
							_ = a.id.Revoke(p.ID)
							delete(a.disk.Addresses, p.ID)
						}
						delete(a.pairing, p.ID)
						a.mu.Unlock()
						return
					}
					a.mu.Unlock()
					break
				}
				if res.Status == "rejected" {
					a.updatePair(p.ID, p.Attempt, "rejected", res.ID)
					return
				}
			}
		}
		a.updatePair(p.ID, p.Attempt, "failed", "")
	}()
	return nil
}
func (a *App) updatePair(id, attempt, status, requestID string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if p, ok := a.pairing[id]; ok && p.Attempt == attempt {
		p.Status = status
		if requestID != "" {
			p.RequestID = requestID
		}
		a.pairing[id] = p
		return true
	}
	return false
}
func (a *App) approvePair(id string, approve bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.purgePairingLocked()
	p, ok := a.pairing[id]
	if !ok || p.Status != "pending" || p.Direction != "incoming" {
		return errors.New("pairing request is not awaiting approval")
	}
	if !approve {
		p.Status = "rejected"
		a.pairing[id] = p
		return nil
	}
	if err := a.id.Trust(identity.Device{ID: p.ID, Name: p.Name}); err != nil {
		return err
	}
	a.disk.Addresses[id] = p.Address
	a.seen[id] = time.Now()
	if err := a.saveLocked(); err != nil {
		_ = a.id.Revoke(id)
		delete(a.disk.Addresses, id)
		return err
	}
	p.Status = "approved"
	a.pairing[id] = p
	return nil
}
func (a *App) handleOfferOperation(w http.ResponseWriter, r *http.Request, peerID string) {
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/v1/offer/"), "/")
	if len(parts) < 1 || len(parts) > 2 || parts[0] == "" {
		fail(w, 404, errors.New("invalid offer path"))
		return
	}
	id := parts[0]
	a.mu.Lock()
	profileID := a.disk.SyncOffers[id]
	_, auto := a.disk.AutoOffers[id]
	a.mu.Unlock()
	if profileID == "" && a.rx.IsPinned(id) {
		fail(w, 403, errors.New("protected receipt has no active folder grant"))
		return
	}
	if profileID != "" {
		automatic := auto && len(parts) == 2 && (parts[1] == "chunk" || parts[1] == "finish")
		ctx, finished, admitted := a.beginProfileRequest(profileID, automatic, w, r)
		if !admitted {
			fail(w, 403, errors.New("folder permission is closing"))
			return
		}
		defer finished()
		r = r.WithContext(ctx)
		a.syncGate.RLock()
		defer a.syncGate.RUnlock()
		a.mu.Lock()
		p, active := a.disk.Profiles[profileID]
		sourceGrant := a.disk.SyncSourceGrants[id]
		a.mu.Unlock()
		if !active || !p.Enabled || p.PeerID != peerID || sourceGrant == "" || p.RemoteGrantID != sourceGrant {
			fail(w, 403, errors.New("sync profile no longer authorized"))
			return
		}
		if len(parts) == 2 && (parts[1] == "chunk" || parts[1] == "finish") {
			if permit, isAuto := a.autoOffer(id); isAuto && !a.autoPermitCurrent(p, id, permit) {
				fail(w, 403, errors.New("automatic permission expired or changed; review manually"))
				return
			}
		}

	}
	offer, ok := a.rx.GetForPeer(peerID, id)
	if !ok {
		fail(w, 404, errors.New("offer not found"))
		return
	}
	if profileID != "" {
		p, ok := a.getProfile(profileID)
		if !ok {
			fail(w, 403, errRemoteLineage)
			return
		}
		filter, e := profileFilter(p)
		if e != nil {
			fail(w, 403, e)
			return
		}
		for _, f := range offer.Files {
			if e = filter.CheckPaths(f.Path); e != nil {
				fail(w, 403, e)
				return
			}
		}
	}
	if len(parts) == 1 {
		if method(w, r, "GET") {
			if r.URL.Query().Get("wait") == "pending" && offer.Status == "pending" {
				writeJSON(w, 200, map[string]string{"id": offer.ID, "peerId": offer.PeerID, "status": "pending"})
				return
			}
			writeJSON(w, 200, offer)
		}
		return
	}
	switch parts[1] {
	case "chunk":
		if !method(w, r, "PUT") {
			return
		}
		offset, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
		if err != nil || offset < 0 || r.ContentLength < 1 || r.ContentLength > chunkSize {
			fail(w, 400, errors.New("invalid chunk length or offset"))
			return
		}
		off, err := a.rx.WriteChunk(peerID, id, r.URL.Query().Get("path"), offset, contextReader{ctx: r.Context(), r: http.MaxBytesReader(w, r.Body, chunkSize)}, r.ContentLength)
		if err != nil {
			fail(w, 409, errors.New("chunk rejected; refresh transfer status"))
			return
		}
		writeJSON(w, 200, map[string]int64{"offset": off})
	case "finish":
		if !method(w, r, "POST") {
			return
		}
		var in struct {
			Path string `json:"path"`
		}
		if err := readJSON(w, r, &in); err != nil {
			fail(w, 400, err)
			return
		}
		for _, f := range offer.Files {
			if f.Path == in.Path {
				_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(finishBudget(f.Size)))
				break
			}
		}
		if err := a.rx.FinishContext(r.Context(), peerID, id, in.Path); err != nil {
			fail(w, 409, errors.New("finish rejected; integrity or destination check failed"))
			return
		}
		out, _ := a.rx.GetForPeer(peerID, id)
		if r.URL.Query().Get("ack") == "1" {
			p := out.Progress[in.Path]
			writeJSON(w, 200, map[string]any{"id": id, "path": in.Path, "offset": p.Offset, "done": p.Done, "status": out.Status})
			return
		}
		writeJSON(w, 200, out)
	case "cancel":
		if !method(w, r, "POST") {
			return
		}
		if err := a.rx.Cancel(id); err != nil {
			fail(w, 409, errors.New("unable to cancel"))
			return
		}
		a.unpinCancelled(id)
		writeJSON(w, 200, map[string]bool{"ok": true})
	default:
		fail(w, 404, errors.New("unknown operation"))
	}
}
func chunkURL(id, path string, offset int64) string {
	q := url.Values{"path": {path}, "offset": {strconv.FormatInt(offset, 10)}}
	return "/v1/offer/" + id + "/chunk?" + q.Encode()
}

func (a *App) beginPeerRequest(peerID string, w http.ResponseWriter, r *http.Request) (context.Context, func(), bool) {
	a.requestMu.Lock()
	defer a.requestMu.Unlock()
	if a.revoking != nil && a.revoking[peerID] {
		return nil, nil, false
	}
	if a.peerRequests == nil {
		a.peerRequests = map[string]map[string]func(){}
	}
	if a.peerRequests[peerID] == nil {
		a.peerRequests[peerID] = map[string]func(){}
	}
	if len(a.peerRequests[peerID]) >= 16 {
		return nil, nil, false
	}
	ctx, cancel := context.WithCancel(r.Context())
	requestID := randomID()
	a.peerRequests[peerID][requestID] = func() { cancel(); _ = http.NewResponseController(w).SetReadDeadline(time.Now()) }
	done := func() {
		cancel()
		a.requestMu.Lock()
		delete(a.peerRequests[peerID], requestID)
		if len(a.peerRequests[peerID]) == 0 {
			delete(a.peerRequests, peerID)
		}
		a.requestMu.Unlock()
	}
	return ctx, done, true
}
func (a *App) beginRevoke(peerID string) func() {
	a.requestMu.Lock()
	if a.revoking == nil {
		a.revoking = map[string]bool{}
	}
	a.revoking[peerID] = true
	for _, cancel := range a.peerRequests[peerID] {
		cancel()
	}
	a.requestMu.Unlock()
	return func() { a.requestMu.Lock(); delete(a.revoking, peerID); a.requestMu.Unlock() }
}

func ancestorDigest(ancestors map[string]*syncplan.File) string {
	if ancestors == nil {
		return ""
	}
	b, err := json.Marshal(ancestors)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// app.mu is held. Retry compares captured sender evidence, not the current
// receiver baseline, which may have advanced while the offer was in flight.
func (a *App) respondExistingOfferLocked(w http.ResponseWriter, peerID, key, profileID, digest string, in offerWire) bool {
	existing, ok := a.disk.OfferKeys[key]
	if !ok {
		if _, retired := a.disk.RetiredOfferKeys[key]; retired {
			fail(w, 409, errors.New("sender offer receipt retired; create a fresh explicitly reviewed offer"))
			return true
		}
		return false
	}
	offer, exists := a.rx.GetForPeer(peerID, existing)
	profile := a.disk.SyncOffers[existing]
	sourceGrant := a.disk.SyncSourceGrants[existing]
	permit, wasAuto := a.disk.AutoOffers[existing]
	if !exists || offer.PeerID != peerID || !reflect.DeepEqual(offer.Files, in.Files) || profile != profileID || sourceGrant != in.SourceGrantID || a.disk.SyncAncestorDigest[existing] != digest || wasAuto != (in.Auto != nil) || wasAuto && (permit.SessionID != in.Auto.SessionID || permit.SourceGrantID != in.SourceGrantID || permit.LocalEpoch != in.Auto.TargetEpoch || permit.RemoteEpoch != in.Auto.SourceEpoch) {
		fail(w, 409, errors.New("sender ID was already used"))
		return true
	}
	writeJSON(w, 200, offer)
	return true
}

func (a *App) pruneOfferKeysLocked() {
	if a.disk.RetiredOfferKeys == nil {
		a.disk.RetiredOfferKeys = map[string]time.Time{}
	}
	now := time.Now()
	for key, id := range a.disk.OfferKeys {
		if _, ok := a.rx.Status(id); ok {
			continue
		}
		a.disk.RetiredOfferKeys[key] = now
		delete(a.disk.OfferKeys, key)
		delete(a.disk.SyncOffers, id)
		delete(a.disk.SyncSourceGrants, id)
		delete(a.disk.SyncAncestors, id)
		delete(a.disk.SyncAncestorDigest, id)
		delete(a.disk.DiscardedSync, id)
		delete(a.disk.AppliedSync, id)
		delete(a.disk.AutoOffers, id)
	}
	for key, when := range a.disk.RetiredOfferKeys {
		if now.Sub(when) > 30*24*time.Hour {
			delete(a.disk.RetiredOfferKeys, key)
		}
	}
	if len(a.disk.RetiredOfferKeys) > 4096 {
		keys := make([]string, 0, len(a.disk.RetiredOfferKeys))
		for k := range a.disk.RetiredOfferKeys {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			aTime, bTime := a.disk.RetiredOfferKeys[keys[i]], a.disk.RetiredOfferKeys[keys[j]]
			if aTime.Equal(bTime) {
				return keys[i] < keys[j]
			}
			return aTime.Before(bTime)
		})
		for _, k := range keys[:len(keys)-4096] {
			delete(a.disk.RetiredOfferKeys, k)
		}
	}
}
