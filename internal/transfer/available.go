package transfer

// AvailableBytes returns storage available to the current user on the volume
// containing an existing path. Both sender staging and receiver reservations
// use the same platform-specific query. A failure is never treated as space.
func AvailableBytes(path string) (uint64, error) { return spaceAt(path) }
