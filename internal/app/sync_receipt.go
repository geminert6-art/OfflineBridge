package app

// Durable per-offer, per-file intent/completion receipts in app-private storage.

import (
	"bytes"
	"encoding/json"
	"errors"
	"hash/fnv"
	"io"
	"io/fs"
	"offlinebridge/internal/transfer"
	"os"
	"path/filepath"
	"runtime"
	"sync"
)

type syncLedger struct {
	FilterDigest  string              `json:"filterDigest,omitempty"`
	SourceGrantID string              `json:"sourceGrantId"`
	Format        int                 `json:"format"`
	OfferID       string              `json:"offerId"`
	PeerID        string              `json:"peerId"`
	ProfileID     string              `json:"profileId"`
	Entries       map[string]syncLine `json:"entries"`
}

type syncLine struct {
	Action    incomingAction `json:"action"`
	Done      bool           `json:"done"`
	VersionID string         `json:"versionId,omitempty"`
}

var receiptStripes [64]sync.Mutex

func (a *App) receiptLock(id string) *sync.Mutex {
	h := fnv.New32a()
	_, _ = io.WriteString(h, a.cfg.StateDir+"#"+id)
	return &receiptStripes[h.Sum32()%64]
}

func (a *App) ledgerPath(id string) string {
	return filepath.Join(a.cfg.StateDir, "sync-receipts", id+".json")
}

func (a *App) loadLedger(p Profile, o transfer.Offer) (syncLedger, error) {
	if !validOfferID(o.ID) || !validGrantWire(p.ID) {
		return syncLedger{}, errors.New("invalid private receipt identifiers")
	}
	if !validGrantWire(p.RemoteGrantID) {
		return syncLedger{}, errUnboundLineage
	}
	blank := syncLedger{Format: 2, ProfileID: p.ID, SourceGrantID: p.RemoteGrantID, FilterDigest: p.FilterDigest, PeerID: p.PeerID, OfferID: o.ID, Entries: map[string]syncLine{}}
	path := a.ledgerPath(o.ID)
	st, e := os.Lstat(path)
	if errors.Is(e, fs.ErrNotExist) {
		return blank, nil
	}
	if e != nil {
		return syncLedger{}, e
	}
	if !st.Mode().IsRegular() || st.Size() > 4<<20 {
		return syncLedger{}, errors.New("invalid private sync receipt")
	}
	f, e := os.Open(path)
	if e != nil {
		return syncLedger{}, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, (4<<20)+1))
	if e != nil {
		return syncLedger{}, e
	}
	if len(b) > 4<<20 {
		return syncLedger{}, errors.New("private sync receipt exceeds limit")
	}
	var l syncLedger
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if e = d.Decode(&l); e != nil {
		return syncLedger{}, e
	}
	if e = d.Decode(new(any)); !errors.Is(e, io.EOF) {
		return syncLedger{}, errors.New("invalid trailing receipt data")
	}
	if l.Format != 2 || l.FilterDigest != p.FilterDigest || l.SourceGrantID != p.RemoteGrantID || l.ProfileID != p.ID || l.PeerID != p.PeerID || l.OfferID != o.ID || l.Entries == nil || len(l.Entries) > len(o.Files) {
		return syncLedger{}, errors.New("receipt no longer belongs to this offer and folder")
	}
	filter, e := profileFilter(p)
	if e != nil {
		return syncLedger{}, e
	}
	offered := map[string]transfer.File{}
	for _, f := range o.Files {
		offered[f.Path] = f
	}
	for key, line := range l.Entries {
		x := line.Action
		f, ok := offered[key]
		if !ok || filter.CheckPaths(x.Original, x.Target) != nil || key != x.Original || x.OriginalPath != x.Original || x.Expected != nil && x.Expected.Path != x.Target || x.PrimaryExpected != nil && x.PrimaryExpected.Path != x.Original || !safeRel(x.Source) || !safeRel(x.Target) || x.File.Path != x.Target || x.File.Size != f.Size || x.File.SHA256 != f.SHA256 {
			return syncLedger{}, errors.New("receipt file identity mismatch")
		}
		progress := o.Progress[key]
		if x.Source != progress.PublishedPath || !progress.Done {
			return syncLedger{}, errors.New("receipt no longer matches verified staging")
		}
	}
	return l, nil
}

func (a *App) saveLedger(l syncLedger) error {
	if !validOfferID(l.OfferID) || len(l.Entries) > transfer.MaxFiles {
		return errors.New("invalid receipt bounds")
	}
	path := a.ledgerPath(l.OfferID)
	dir := filepath.Dir(path)
	if e := os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	buf := bytes.Buffer{}
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if e := enc.Encode(l); e != nil {
		return e
	}
	if buf.Len() > 4<<20 {
		return errors.New("receipt exceeds byte limit")
	}
	f, e := os.CreateTemp(dir, ".receipt-*.tmp")
	if e != nil {
		return e
	}
	name := f.Name()
	defer func() { _ = f.Close(); _ = os.Remove(name) }()
	if _, e = f.Write(buf.Bytes()); e != nil {
		return e
	}
	if e = f.Sync(); e != nil {
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	if e = os.Rename(name, path); e != nil {
		return e
	}
	if runtime.GOOS != "windows" {
		df, er := os.Open(dir)
		if er != nil {
			return er
		}
		defer df.Close()
		return df.Sync()
	}
	return nil
}
