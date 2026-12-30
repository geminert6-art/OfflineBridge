package transfer

import "sort"

// OfferSummary provides bounded local display metadata without cloning the
// complete manifest/progress map of every retained offer. Fetch Get(id) for
// detailed review or filenames outside the preview.
type OfferSummary struct {
	Offer
	FileCount         int   `json:"fileCount"`
	TotalBytes        int64 `json:"totalBytes"`
	DoneBytes         int64 `json:"doneBytes"`
	ManifestTruncated bool  `json:"manifestTruncated"`
}

// ListSummaries copies at most limitFiles entries per offer in manifest order;
// totals use the full immutable snapshot and count durably committed bytes,
// including partial chunks. A zero/negative limit returns counts only.
func (m *Manager) ListSummaries(limitFiles int) []OfferSummary {
	m.life.RLock()
	defer m.life.RUnlock()
	if m.closed {
		return nil
	}
	if limitFiles < 0 {
		limitFiles = 0
	}
	if limitFiles > MaxFiles {
		limitFiles = MaxFiles
	}
	m.mu.RLock()
	es := make([]*entry, 0, len(m.offers))
	for _, e := range m.offers {
		es = append(es, e)
	}
	m.mu.RUnlock()
	out := make([]OfferSummary, 0, len(es))
	for _, e := range es {
		f := e.view.Load().Offer
		n := min(limitFiles, len(f.Files))
		o := OfferSummary{Offer: f, FileCount: len(f.Files), ManifestTruncated: n < len(f.Files)}
		o.Files = make([]File, n)
		copy(o.Files, f.Files[:n])
		o.Progress = make(map[string]Progress, n)
		for i, file := range f.Files {
			p := f.Progress[file.Path]
			o.TotalBytes += file.Size
			o.DoneBytes += p.Offset
			if i < n {
				o.Progress[file.Path] = p
			}
		}
		out = append(out, o)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out
}
