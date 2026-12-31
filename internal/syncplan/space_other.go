//go:build !linux && !windows && !darwin

package syncplan

import "os"

func freeBytes(_ *os.Root) (uint64, bool) { return 0, false }
