//go:build android

package transfer

import "os"

// The native android launcher supplies an app-private root, not a picker URL.
func absoluteDir(name string) (*os.Root, string, error) { return absoluteDirMobile(name) }
