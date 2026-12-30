package transfer

import (
	"fmt"
	"sort"
	"time"
)

const (
	// The record's base reservation covers bounded absolute local destination
	// escaping (up to 6 bytes per input byte), ID, marker, timestamps, etc.
	maxStateDirEntries         = 2048
	maxLocalRootBytes          = 4096
	maxReceiptNameGrowth       = 16
	metadataBaseWeight   int64 = 32 << 10
)

// metadataWeight reserves potential *future* journal and heap cost at offer
// creation. Six path copies cover File, progress key, published name, intent
// key/target, source-key map key, even if several file publications are
// suspended. Per-file overhead covers digest/source ID, maps, structs,
// offsets, JSON keys, alignment and allocator slack. Private JSON has HTML
// escaping disabled; path validation excludes remaining escapable characters.
// The same immutable weight is reused for all chunk commits. This budget is a
// conservative metadata estimate, not an operating-system RSS guarantee.
func metadataWeight(files []File) int64 {
	weight := metadataBaseWeight
	for _, f := range files {
		weight += 6*int64(len(f.Path)+maxReceiptNameGrowth) + 1024
	}
	return weight
}

// MetadataUsage is a cheap diagnostic for retained receiver journals. Bytes
// are reservation weights, not file payloads or measured live process RSS.
type MetadataUsage struct {
	Records               int   `json:"records"`
	Pinned                int   `json:"pinned"`
	ReservedBytes         int64 `json:"reservedBytes"`
	UnpinnedBytes         int64 `json:"unpinnedBytes"`
	TerminalUnpinnedBytes int64 `json:"terminalUnpinnedBytes"`
}

func (m *Manager) MetadataUsage() MetadataUsage {
	m.life.RLock()
	defer m.life.RUnlock()
	if m.closed {
		return MetadataUsage{}
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	var u MetadataUsage
	for _, e := range m.offers {
		r := e.view.Load()
		u.Records++
		u.ReservedBytes += e.weight
		if r.Pinned {
			u.Pinned++
		} else {
			u.UnpinnedBytes += e.weight
			if terminal(r.Offer.Status) {
				u.TerminalUnpinnedBytes += e.weight
			}
		}
	}
	return u
}

type oldReceipt struct {
	id      string
	updated time.Time
	weight  int64
}

// compactMetadata is called before admission under m.mu or on isolated startup.
// It selects only immutable, terminal CLEAN receipts without a pin, in oldest
// update order (ID tie-breaker). No receipt or destination data is erased
// before verifying that protected entries permit the requested new budget.
// There is no per-file iteration here: only immutable entry weights/views.
func (m *Manager) compactMetadata(addWeight int64, addPinned bool, addRecords int, strict bool) error {
	var all, unpinned int64
	unpinnedTerminal := 0
	candidates := make([]oldReceipt, 0, len(m.offers))
	for id, e := range m.offers {
		r := e.view.Load()
		all += e.weight
		if r.Pinned {
			continue
		}
		unpinned += e.weight
		if !terminal(r.Offer.Status) {
			continue
		}
		unpinnedTerminal++
		if r.Destination == "" && !r.CleanupStarted {
			candidates = append(candidates, oldReceipt{id, r.Offer.UpdatedAt, e.weight})
		}
	}
	all += addWeight
	if !addPinned {
		unpinned += addWeight
	}
	totalCount := len(m.offers) + addRecords
	// Reserve the new active entry's potential history weight as well;
	// completion then cannot fail just because its receipt grows.
	targetHistory := MaxHistory
	if addRecords > 0 {
		targetHistory--
	}
	needs := func() bool {
		return all > MaxTotalMetadataBytes || unpinned > MaxUnpinnedMetadataBytes || totalCount > MaxRecords || unpinnedTerminal > targetHistory
	}
	if !needs() {
		return nil
	}
	sort.Slice(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if a.updated.Equal(b.updated) {
			return a.id < b.id
		}
		return a.updated.Before(b.updated)
	})
	remove := 0
	for remove < len(candidates) && needs() {
		v := candidates[remove]
		remove++
		all -= v.weight
		unpinned -= v.weight
		totalCount--
		unpinnedTerminal--
	}
	if strict && needs() {
		return fmt.Errorf("%w: retained protected receipts or active offers use the receiver metadata budget; finish or release a review before adding more", ErrCapacity)
	}
	for _, v := range candidates[:remove] {
		// m.mu excludes concurrent pin/unpin and creation. A clean terminal
		// record has no later payload mutation to resurrect its metadata.
		if err := m.state.Remove(recordName(v.id)); err != nil {
			return err
		}
		delete(m.offers, v.id)
	}
	if remove > 0 {
		return syncDir(m.state)
	}
	return nil
}
