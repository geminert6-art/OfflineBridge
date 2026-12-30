package syncplan

import (
	"errors"
	"fmt"
	"os"
)

var ErrNoSpace = errors.New("not enough free space to stage and recover this change")

const minimumReserve int64 = 8 << 20

// Advisory preflight only: concurrent writers can consume space after this.
// Staging and frozen-backup writes must also succeed and flush before capture.
func checkSpace(r *os.Root, required int64) error {
	available, known := freeBytes(r)
	need := uint64(required + minimumReserve)
	if known && available < need {
		return fmt.Errorf("%w: need %d bytes including reserve, %d available", ErrNoSpace, need, available)
	}
	return nil
}

// CheckStagingSpace estimates free space at an app-private directory before
// reserving incoming or outbound staging. Callers must serialize reservations.
func CheckStagingSpace(dir string, bytes int64) error {
	if bytes < 0 || bytes > MaxTreeSize {
		return ErrLimit
	}
	r, e := openSelected(dir)
	if e != nil {
		return e
	}
	defer r.Close()
	return checkSpace(r, bytes)
}
