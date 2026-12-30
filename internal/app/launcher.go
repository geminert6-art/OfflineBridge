package app

// DesktopActiveTransfers returns the number of active or pending transfers the
// native Quit confirmation should mention. It does not alter transfer state or
// expose filenames, sizes, or peer identities to the desktop shell.
func (a *App) DesktopActiveTransfers() int {
	n := 0
	for _, o := range a.rx.List() {
		if o.Status == "pending" || o.Status == "approved" {
			n++
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, j := range a.disk.Jobs {
		switch j.Status {
		case "queued", "waiting", "sending", "reconnecting":
			n++
		}
	}
	return n
}
