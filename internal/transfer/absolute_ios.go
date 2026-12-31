//go:build ios

package transfer

import "os"

// The native ios launcher supplies an app-private root, not a picker URL.
func absoluteDir(name string) (*os.Root, string, error) { return absoluteDirMobile(name) }
