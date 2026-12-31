//go:build !linux && !darwin

package syncplan

import "os"

// Root constrains the lookup; the caller checks a stable, non-reparse identity
// before consuming bytes. In particular this handles Windows file identity.
func openLeaf(parent *os.Root, _ *os.File, name string) (*os.File, error) { return parent.Open(name) }
