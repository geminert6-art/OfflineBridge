package transfer

// Status returns only the immutable published state. Background maintenance
// must not clone a potentially large manifest just to skip a closed offer.
func (m *Manager) Status(id string) (string, bool) {
	m.life.RLock()
	defer m.life.RUnlock()
	if m.closed {
		return "", false
	}
	e, err := m.lookup(id)
	if err != nil {
		return "", false
	}
	return e.view.Load().Offer.Status, true
}
