package transfer

import (
	"sort"
	"strings"
)

// SearchPathIDs provides local-only full-manifest search without cloning
// retained history. The caller controls loopback authentication.
func (m *Manager) SearchPathIDs(query string) []string {
	m.life.RLock()
	defer m.life.RUnlock()
	out := []string{}
	if m.closed {
		return out
	}
	term := strings.ToLower(strings.TrimSpace(query))
	if term == "" {
		return out
	}
	m.mu.RLock()
	entries := make([]*entry, 0, len(m.offers))
	for _, e := range m.offers {
		entries = append(entries, e)
	}
	m.mu.RUnlock()
	for _, e := range entries {
		offer := e.view.Load().Offer
		for _, f := range offer.Files {
			if strings.Contains(strings.ToLower(f.Path), term) {
				out = append(out, offer.ID)
				break
			}
		}
	}
	sort.Strings(out)
	return out
}
