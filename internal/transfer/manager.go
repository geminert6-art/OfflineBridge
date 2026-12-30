package transfer

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// record is a private restart journal. Only Offer may be serialized for UI or
// peers. The absolute destination and random staging marker are never public.
type record struct {
	Version     int    `json:"version"`
	Offer       Offer  `json:"offer"`
	Destination string `json:"destination,omitempty"`
	Marker      string `json:"marker,omitempty"`
	// Path -> intended final relative name. Written before atomic publication,
	// so replay after a crash never silently creates a second copy.
	Intents        map[string]string `json:"intents,omitempty"`
	SourceKeys     map[string]string `json:"sourceKeys,omitempty"`
	Volume         string            `json:"volume,omitempty"`
	CleanupStarted bool              `json:"cleanupStarted,omitempty"`
	Pinned         bool              `json:"pinned,omitempty"`
}
type entry struct {
	mu     sync.Mutex
	peer   string
	weight int64 // immutable reservation, computed once at admission/load
	stop   atomic.Bool
	view   atomic.Pointer[record] // immutable snapshots; UI reads never wait on a large file hash
	r      record
	root   *os.Root
	stage  *os.Root
}
type Manager struct {
	life      sync.RWMutex
	closed    bool
	mu        sync.RWMutex
	stateDir  string
	state     *os.Root
	lock      *os.File
	offers    map[string]*entry
	readSlots chan struct{}
	approval  sync.Mutex
}

func makeEntry(r record, weight int64) *entry {
	e := &entry{r: r, peer: r.Offer.PeerID, weight: weight}
	e.view.Store(&r)
	return e
}
func recordName(id string) string { return "offer-" + id + ".json" }
func copyRecord(x record) record {
	x.Offer = x.Offer.clone()
	y := make(map[string]string, len(x.Intents))
	for k, v := range x.Intents {
		y[k] = v
	}
	x.Intents = y
	k := make(map[string]string, len(x.SourceKeys))
	for name, v := range x.SourceKeys {
		k[name] = v
	}
	x.SourceKeys = k
	return x
}

// Open exclusively opens a dedicated receiver state directory. Do not point
// it at a folder supplied by a peer. Reopen only after Close or process exit.
func Open(stateDir string) (*Manager, error) {
	if strings.TrimSpace(stateDir) == "" {
		return nil, fmt.Errorf("%w: empty state directory", ErrInvalid)
	}
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		return nil, err
	}
	s, abs, err := absoluteDir(stateDir)
	if err != nil {
		return nil, err
	}
	lock, err := regular(s, ".offlinebridge-receiver.lock", os.O_RDWR, true)
	if errors.Is(err, fs.ErrNotExist) {
		lock, err = s.OpenFile(".offlinebridge-receiver.lock", os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	}
	if err != nil {
		s.Close()
		return nil, err
	}
	fail := func(e error) (*Manager, error) { lock.Close(); s.Close(); return nil, e }
	li, e := lock.Stat()
	if e != nil || !li.Mode().IsRegular() {
		return fail(fmt.Errorf("%w: invalid lock file", ErrUnsafe))
	}
	if err = lockFile(lock); err != nil {
		return fail(fmt.Errorf("receiver state is already open or cannot be locked: %w", err))
	}
	m := &Manager{stateDir: abs, state: s, lock: lock, offers: map[string]*entry{}, readSlots: make(chan struct{}, 4)}
	d, err := s.Open(".")
	if err != nil {
		return fail(err)
	}
	entries, err := d.ReadDir(maxStateDirEntries + 1)
	d.Close()
	if err != nil && !errors.Is(err, io.EOF) {
		return fail(err)
	}
	if len(entries) > maxStateDirEntries {
		return fail(fmt.Errorf("%w: too many receiver state directory entries; no files removed", ErrCapacity))
	}
	var loadedBytes, reservedBytes int64
	for _, de := range entries {
		n := de.Name()
		if !strings.HasPrefix(n, "offer-") || !strings.HasSuffix(n, ".json") {
			continue
		}
		id := strings.TrimSuffix(strings.TrimPrefix(n, "offer-"), ".json")
		if !lowerHex(id, 32) {
			continue
		}
		if len(m.offers) >= MaxRecords {
			return fail(fmt.Errorf("%w: too many state records; inspect state directory", ErrCapacity))
		}
		f, e := regular(s, n, os.O_RDONLY, true)
		if e != nil {
			return fail(e)
		}
		fi, statErr := f.Stat()
		if statErr != nil {
			f.Close()
			return fail(statErr)
		}
		if fi.Size() > maxMetadataBytes || fi.Size() < 0 || fi.Size() > MaxTotalMetadataBytes-loadedBytes {
			f.Close()
			return fail(fmt.Errorf("%w: receiver metadata exceeds load budget; no records removed", ErrCapacity))
		}
		b, e := io.ReadAll(io.LimitReader(f, maxMetadataBytes+1))
		f.Close()
		if e != nil || len(b) > maxMetadataBytes {
			return fail(fmt.Errorf("%w: unreadable receiver record %s", ErrStorage, n))
		}
		loadedBytes += int64(len(b))
		if loadedBytes > MaxTotalMetadataBytes {
			return fail(fmt.Errorf("%w: receiver metadata exceeds load budget; no records removed", ErrCapacity))
		}
		var rec record
		if e = json.Unmarshal(b, &rec); e != nil {
			return fail(fmt.Errorf("%w: unreadable receiver record %s", ErrStorage, n))
		}
		if e = validateRecord(id, rec); e != nil {
			return fail(fmt.Errorf("%w: invalid receiver record %s: %v", ErrStorage, n, e))
		}
		weight := metadataWeight(rec.Offer.Files)
		// Existing journals created by older escaping policy may use more
		// encoded bytes than the estimate. Keep that larger reservation.
		if int64(len(b)) > weight {
			weight = int64(len(b))
		}
		if weight > MaxTotalMetadataBytes-reservedBytes {
			return fail(fmt.Errorf("%w: receiver metadata reservations exceed load budget; no records removed", ErrCapacity))
		}
		reservedBytes += weight
		m.offers[id] = makeEntry(rec, weight)
	}
	pinned := 0
	for _, e := range m.offers {
		if e.view.Load().Pinned {
			pinned++
		}
	}
	if pinned > MaxPinnedReceipts {
		return fail(fmt.Errorf("%w: receiver state exceeds protected receipt budget; no records removed", ErrCapacity))
	}
	// Reclaim eligible old receipts after loading and validating every
	// journal; never drop a pinned, active or cleanup-pending record.
	// If protected records exceed the soft target, retain them so local
	// review/cancel can resolve the pressure. New offers fail closed.
	if err := m.compactMetadata(0, false, 0, false); err != nil {
		return fail(err)
	}
	return m, nil
}

func validateRecord(id string, r record) error {
	o := r.Offer
	if r.Version != 1 || id != o.ID || !peerOK(o.PeerID) || o.CreatedAt.IsZero() || o.UpdatedAt.IsZero() {
		return ErrInvalid
	}
	if o.Status != StatusPending && o.Status != StatusApproved && !terminal(o.Status) {
		return ErrState
	}
	if _, err := ValidateManifest(o.Files); err != nil {
		return err
	}
	if len(o.Progress) != len(o.Files) {
		return ErrInvalid
	}
	hasRoot := r.Destination != "" || r.Marker != ""
	if hasRoot && (!filepath.IsAbs(r.Destination) || len(r.Destination) > maxLocalRootBytes || !lowerHex(r.Marker, 64)) {
		return ErrInvalid
	}
	// A pending offer can have a durable in-progress LOCAL approval. It
	// cannot write bytes until the separate approved-state commit succeeds.
	if r.CleanupStarted && !terminal(o.Status) {
		return ErrInvalid
	}
	for k, v := range r.SourceKeys {
		if _, ok := r.Intents[k]; !ok || len(v) > 128 {
			return ErrInvalid
		}
	}
	if o.Status == StatusApproved && !hasRoot {
		return ErrInvalid
	}
	for _, f := range o.Files {
		p, ok := o.Progress[f.Path]
		if !ok || p.Offset < 0 || p.Offset > f.Size || p.Done && (p.Offset != f.Size || p.PublishedPath == "") || !p.Done && p.PublishedPath != "" {
			return ErrInvalid
		}
		if o.Status == StatusCompleted && !p.Done {
			return ErrInvalid
		}
		if p.Done && (ValidatePath(p.PublishedPath) != nil || path.Dir(p.PublishedPath) != path.Dir(f.Path) || len(p.PublishedPath) > len(f.Path)+maxReceiptNameGrowth) {
			return ErrUnsafe
		}
	}
	for file, pub := range r.Intents {
		if p, ok := o.Progress[file]; !ok || p.Done || ValidatePath(pub) != nil || path.Dir(file) != path.Dir(pub) || len(pub) > len(file)+maxReceiptNameGrowth {
			return ErrInvalid
		}
	}
	return nil
}

func (m *Manager) Close() error {
	m.life.Lock()
	defer m.life.Unlock()
	if m.closed {
		return nil
	}
	m.closed = true
	for _, e := range m.offers {
		e.closeHandles()
	}
	a := m.lock.Close()
	b := m.state.Close()
	return errors.Join(a, b)
}
func (e *entry) closeHandles() {
	if e.stage != nil {
		e.stage.Close()
		e.stage = nil
	}
	if e.root != nil {
		e.root.Close()
		e.root = nil
	}
}
func (m *Manager) lookup(id string) (*entry, error) {
	if !lowerHex(id, 32) {
		return nil, ErrNotFound
	}
	m.mu.RLock()
	e := m.offers[id]
	m.mu.RUnlock()
	if e == nil {
		return nil, ErrNotFound
	}
	return e, nil
}
func (m *Manager) persist(r record, budget int64) error {
	// These journals are private JSON data, not embedded in HTML. Avoid
	// 6x ampersand-size expansion so admitted valid paths fit their reserved
	// record budget even after a collision receipt adds the published name.
	var payload bytes.Buffer
	enc := json.NewEncoder(&payload)
	enc.SetEscapeHTML(false)
	if e := enc.Encode(r); e != nil {
		return e
	}
	b := payload.Bytes()
	if len(b) > maxMetadataBytes || int64(len(b)) > budget {
		return ErrCapacity
	}
	token, e := randomHex(12)
	if e != nil {
		return e
	}
	tmp := ".offlinebridge-state-" + token + ".tmp"
	if e = writeSmall(m.state, tmp, b); e != nil {
		return e
	}
	if e = m.state.Rename(tmp, recordName(r.Offer.ID)); e != nil {
		_ = m.state.Remove(tmp)
		return e
	}
	return syncDir(m.state)
}
func (m *Manager) commit(e *entry, r record) error {
	r.Offer.UpdatedAt = time.Now().UTC()
	if err := m.persist(r, e.weight); err != nil {
		return err
	}
	e.r = r
	e.view.Store(&r)
	return nil
}

func (m *Manager) CreateOffer(peer string, files []File) (Offer, error) {
	return m.createOffer(peer, files, false)
}

// CreatePinnedOffer creates and pins a locally authorized review workflow in
// one durable receiver journal commit. Calling a peer-facing offer method
// must not grant the sender an unrestricted right to pin history.
func (m *Manager) CreatePinnedOffer(peer string, files []File) (Offer, error) {
	return m.createOffer(peer, files, true)
}
func (m *Manager) createOffer(peer string, files []File, pin bool) (Offer, error) {
	m.life.RLock()
	defer m.life.RUnlock()
	if m.closed {
		return Offer{}, fs.ErrClosed
	}
	if !peerOK(peer) {
		return Offer{}, fmt.Errorf("%w: invalid peer ID", ErrInvalid)
	}
	files, err := ValidateManifest(files)
	if err != nil {
		return Offer{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	active, perPeer, pinned := 0, 0, 0
	for _, e := range m.offers {
		r := e.view.Load()
		o := r.Offer
		if r.Pinned {
			pinned++
		}
		if !terminal(o.Status) {
			active++
			if o.PeerID == peer {
				perPeer++
			}
		}
	}
	if active >= MaxActive || perPeer >= MaxActivePerPeer {
		return Offer{}, fmt.Errorf("%w: too many active offers", ErrCapacity)
	}
	if pin && pinned >= MaxPinnedReceipts {
		return Offer{}, fmt.Errorf("%w: protected review receipts are full; finish or discard older reviews", ErrCapacity)
	}
	weight := metadataWeight(files)
	if weight > maxMetadataBytes {
		return Offer{}, fmt.Errorf("%w: this manifest cannot reserve a bounded receipt", ErrCapacity)
	}
	if err = m.compactMetadata(weight, pin, 1, true); err != nil {
		return Offer{}, err
	}

	id, err := randomHex(16)
	if err != nil {
		return Offer{}, err
	}
	if _, ok := m.offers[id]; ok {
		return Offer{}, ErrState
	}
	now := time.Now().UTC()
	o := Offer{ID: id, PeerID: peer, Status: StatusPending, Files: files, Progress: make(map[string]Progress, len(files)), CreatedAt: now, UpdatedAt: now}
	for _, f := range files {
		o.Progress[f.Path] = Progress{}
	}
	rec := record{Version: 1, Offer: o, Pinned: pin}
	if err = m.persist(rec, weight); err != nil {
		return Offer{}, err
	}
	m.offers[id] = makeEntry(rec, weight)
	return o.clone(), nil
}

// PinReceipt protects a locally chosen offer from history pruning, even after
// it is completed/rejected/cancelled. The flag survives restart and is not
// exposed in Offer or GetForPeer. Prefer CreatePinnedOffer for new sync jobs.
func (m *Manager) PinReceipt(id string) error   { return m.setPinned(id, true) }
func (m *Manager) UnpinReceipt(id string) error { return m.setPinned(id, false) }
func (m *Manager) setPinned(id string, want bool) error {
	m.life.RLock()
	defer m.life.RUnlock()
	if m.closed {
		return fs.ErrClosed
	}
	// Serialize with creation and compaction: a receipt cannot be evicted
	// between our membership lookup and the persisted pin commit.
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.offers[id]
	if e == nil {
		return ErrNotFound
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.r.Pinned == want {
		return nil
	}
	if want {
		n := 0
		for _, x := range m.offers {
			if x.view.Load().Pinned {
				n++
			}
		}
		if n >= MaxPinnedReceipts {
			return fmt.Errorf("%w: protected review receipts are full", ErrCapacity)
		}
	}
	r := copyRecord(e.r)
	r.Pinned = want
	if err := m.commit(e, r); err != nil {
		return err
	}
	if !want {
		// Once the local owner durably releases protection, normal history
		// pruning may apply. Protected cleanup/active records remain, even
		// if they temporarily prevent reaching the soft target.
		// The release itself was persisted. A later cleanup failure cannot
		// falsely report that the pin is still durable; future admissions
		// retry compaction and enforce the hard aggregate cap.
		_ = m.compactMetadata(0, false, 0, false)
	}
	return nil
}
func (m *Manager) IsPinned(id string) bool {
	m.life.RLock()
	defer m.life.RUnlock()
	if m.closed {
		return false
	}
	e, er := m.lookup(id)
	return er == nil && e.view.Load().Pinned
}

func (m *Manager) Get(id string) (Offer, bool) {
	m.life.RLock()
	defer m.life.RUnlock()
	if m.closed {
		return Offer{}, false
	}
	e, err := m.lookup(id)
	if err != nil {
		return Offer{}, false
	}
	return e.view.Load().Offer.clone(), true
}

// GetForPeer also checks session ownership. Prefer this on all LAN routes.
func (m *Manager) GetForPeer(peer, id string) (Offer, bool) {
	m.life.RLock()
	defer m.life.RUnlock()
	if m.closed {
		return Offer{}, false
	}
	e, err := m.lookup(id)
	if err != nil || e.peer != peer {
		return Offer{}, false
	}
	o := e.view.Load().Offer.clone()
	// A sender does not need local collision-derived receipt names.
	for k, p := range o.Progress {
		p.PublishedPath = ""
		o.Progress[k] = p
	}
	return o, true
}
func (m *Manager) List() []Offer {
	m.life.RLock()
	defer m.life.RUnlock()
	if m.closed {
		return nil
	}
	m.mu.RLock()
	es := make([]*entry, 0, len(m.offers))
	for _, e := range m.offers {
		es = append(es, e)
	}
	m.mu.RUnlock()
	out := make([]Offer, 0, len(es))
	for _, e := range es {
		out = append(out, e.view.Load().Offer.clone())
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out
}

// Approve is a LOCAL consent operation. The root must be a user-selected
// existing ordinary directory; no remote caller may choose it.
const diskCushion uint64 = 8 << 20

// remainingCommitments is called with approval held. Outstanding reservations
// are counted per destination volume; already flushed bytes are in the OS's
// free-space figure and must not be charged twice.
func (m *Manager) remainingCommitments(except, volume string) uint64 {
	m.mu.RLock()
	es := make([]*entry, 0, len(m.offers))
	for id, e := range m.offers {
		if id != except {
			es = append(es, e)
		}
	}
	m.mu.RUnlock()
	var bytes uint64
	for _, e := range es {
		r := e.view.Load()
		if r.Offer.Status == StatusApproved && (r.Volume == volume || r.Volume == "") {
			for _, f := range r.Offer.Files {
				bytes += uint64(f.Size - r.Offer.Progress[f.Path].Offset)
			}
		}
	}
	return bytes
}
func (m *Manager) Approve(id, rootName string) error {
	m.life.RLock()
	defer m.life.RUnlock()
	if m.closed {
		return fs.ErrClosed
	}
	e, err := m.lookup(id)
	if err != nil {
		return err
	}
	m.approval.Lock()
	defer m.approval.Unlock()
	if !filepath.IsAbs(rootName) || len(rootName) > maxLocalRootBytes {
		return fmt.Errorf("%w: destination must be an absolute local selection within metadata limit", ErrInvalid)
	}
	root, abs, err := absoluteDir(rootName)
	if err != nil {
		return err
	}
	keep := false
	defer func() {
		if !keep {
			root.Close()
		}
	}()
	if len(abs) > maxLocalRootBytes {
		return fmt.Errorf("%w: destination path exceeds metadata limit", ErrCapacity)
	}
	if overlap(m.stateDir, abs) {
		return fmt.Errorf("%w: receiver state and destination must not overlap", ErrUnsafe)
	}
	df, err := root.Open(".")
	if err != nil {
		return err
	}
	volume, _, err := objectKey(df)
	df.Close()
	if err != nil {
		return err
	}
	reserved := m.remainingCommitments(id, volume)
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.r.Offer.Status != StatusPending || e.stop.Load() {
		return ErrState
	}
	var total uint64
	for _, f := range e.r.Offer.Files {
		total += uint64(f.Size)
	}
	avail, err := spaceAt(abs)
	if err != nil {
		return fmt.Errorf("%w: cannot check destination free space: %v", ErrStorage, err)
	}
	if avail < total+reserved+diskCushion {
		return fmt.Errorf("%w: insufficient space after current reservations", ErrCapacity)
	}

	r := copyRecord(e.r)
	if r.Destination != "" && r.Destination != abs {
		return fmt.Errorf("%w: restore or cancel the original in-progress approval first", ErrState)
	}
	if r.Marker == "" {
		r.Marker, err = randomHex(32)
		if err != nil {
			return err
		}
		r.Destination = abs
		r.Volume = volume
		// Before touching the selected destination, persist the staging
		// ownership secret so a process interruption can resume approval.
		if err = m.commit(e, r); err != nil {
			return err
		}
	}
	if r.Volume != "" && r.Volume != volume {
		return fmt.Errorf("%w: selected storage volume changed", ErrUnsafe)
	}
	name := stageName(id)
	var stage *os.Root
	if err = root.Mkdir(name, 0700); err == nil {
		stage, err = childDir(root, name, false)
		if err != nil {
			return err
		}
		if err = writeSmall(stage, "owner", []byte(r.Marker)); err == nil {
			err = syncDir(stage)
		}
		if err == nil {
			err = syncDir(root)
		}
		if err != nil {
			stage.Close()
			return err
		}
	} else if errors.Is(err, fs.ErrExist) {
		// Only adopt a staging directory we can prove was created for this
		// exact local approval. An unmarked or replaced dir is never reused.
		stage, err = ownedStage(root, id, r.Marker)
		if err != nil {
			return fmt.Errorf("%w: cannot verify existing staging: %v", ErrUnsafe, err)
		}
	} else {
		return fmt.Errorf("%w: cannot create private staging: %v", ErrStorage, err)
	}
	r.Offer.Status = StatusApproved
	if err = m.commit(e, r); err != nil {
		stage.Close()
		return err
	}
	e.root = root
	e.stage = stage
	keep = true
	return nil
}

func (e *entry) openHandles() error {
	if e.r.Destination == "" {
		return ErrState
	}
	if e.root != nil && e.stage != nil {
		current, er := os.Lstat(e.r.Destination)
		if er != nil {
			return fmt.Errorf("%w: selected directory is not available", ErrStorage)
		}
		pinned, er := e.root.Stat(".")
		if er != nil || linkLike(current) || !os.SameFile(current, pinned) {
			return fmt.Errorf("%w: selected directory changed", ErrUnsafe)
		}
		named, er := e.root.Lstat(stageName(e.r.Offer.ID))
		if er != nil {
			return er
		}
		held, er := e.stage.Stat(".")
		if er != nil || linkLike(named) || !os.SameFile(named, held) {
			return fmt.Errorf("%w: staging directory changed", ErrUnsafe)
		}
		return nil
	}
	r, _, err := absoluteDir(e.r.Destination)
	if err != nil {
		return fmt.Errorf("%w: destination unavailable: %v", ErrStorage, err)
	}
	s, err := ownedStage(r, e.r.Offer.ID, e.r.Marker)
	if err != nil {
		r.Close()
		return err
	}
	e.root = r
	e.stage = s
	return nil
}
func (m *Manager) Reject(id string) error { return m.stop(id, StatusRejected) }
func (m *Manager) Cancel(id string) error { return m.stop(id, StatusCancelled) }
func (m *Manager) stop(id, status string) error {
	m.life.RLock()
	defer m.life.RUnlock()
	if m.closed {
		return fs.ErrClosed
	}
	e, err := m.lookup(id)
	if err != nil {
		return err
	}
	if status == StatusCancelled {
		e.stop.Store(true)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	old := e.r.Offer.Status
	if old == status {
		return m.cleanupLocked(e)
	}
	if terminal(old) || status == StatusRejected && old != StatusPending {
		return ErrState
	}
	r := copyRecord(e.r)
	r.Offer.Status = status
	if err = m.commit(e, r); err != nil {
		return err
	}
	return m.cleanupLocked(e)
}

// Remove only our known staging names. Never recurse into a user's folder.
// Unknown entries cause the directory removal to fail and remain for review.
func (m *Manager) cleanupLocked(e *entry) error {
	if e.r.Destination == "" {
		e.closeHandles()
		return nil
	}
	if err := e.openHandles(); err != nil {
		if e.r.CleanupStarted || e.r.Offer.Status == StatusCancelled || e.r.Offer.Status == StatusRejected {
			r, _, re := absoluteDir(e.r.Destination)
			if re == nil {
				fi, le := r.Lstat(stageName(e.r.Offer.ID))
				if errors.Is(le, fs.ErrNotExist) {
					r.Close()
					return m.clearCleanup(e)
				}
				if e.r.CleanupStarted && le == nil && fi.IsDir() && !linkLike(fi) {
					s, se := childDir(r, stageName(e.r.Offer.ID), false)
					if se == nil {
						d, de := s.Open(".")
						if de == nil {
							v, ve := d.ReadDir(1)
							d.Close()
							if len(v) == 0 && errors.Is(ve, io.EOF) {
								s.Close()
								r.Close()
								return m.clearCleanup(e)
							}
						}
						s.Close()
					}
				}
				r.Close()
			}
		}
		return err
	}
	if err := m.reconcileBeforeCleanup(e); err != nil {
		return err
	}
	for i := range e.r.Offer.Files {
		if err := e.stage.Remove(partName(i)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	ds, err := e.stage.Open(".")
	if err != nil {
		return err
	}
	entries, err := ds.ReadDir(-1)
	ds.Close()
	if err != nil {
		return err
	}
	for _, de := range entries {
		if de.Name() != "owner" {
			return fmt.Errorf("%w: unexpected private staging entry; no recursive cleanup performed", ErrUnsafe)
		}
	}
	// Check the named staging directory still matches our held handle.
	fi, err := e.root.Lstat(stageName(e.r.Offer.ID))
	if err != nil {
		return err
	}
	opened, err := e.stage.Stat(".")
	if err != nil || linkLike(fi) || !os.SameFile(fi, opened) {
		return fmt.Errorf("%w: staging directory moved", ErrUnsafe)
	}
	// Persist cleared cleanup state only once the user-visible results are
	// durable. Should a process stop during cleanup, RetryCleanup can retry.
	if !e.r.CleanupStarted {
		r := copyRecord(e.r)
		r.CleanupStarted = true
		if err = m.commit(e, r); err != nil {
			return err
		}
	}
	if err = e.stage.Remove("owner"); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err = e.stage.Close(); err != nil {
		return err
	}
	e.stage = nil
	if err = e.root.Remove(stageName(e.r.Offer.ID)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err = syncDir(e.root); err != nil {
		return err
	}
	return m.clearCleanup(e)
}
func (m *Manager) clearCleanup(e *entry) error {
	e.closeHandles()
	r := copyRecord(e.r)
	r.Destination = ""
	r.Marker = ""
	r.Intents = nil
	r.SourceKeys = nil
	r.Volume = ""
	r.CleanupStarted = false
	return m.commit(e, r)
}

// RetryCleanup retries cleanup of completed/cancelled local transfers. It
// never removes receipt files or reopens an active offer.
func (m *Manager) RetryCleanup(id string) error {
	m.life.RLock()
	defer m.life.RUnlock()
	if m.closed {
		return fs.ErrClosed
	}
	e, err := m.lookup(id)
	if err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if !terminal(e.r.Offer.Status) {
		return ErrState
	}
	return m.cleanupLocked(e)
}
