//go:build !windows

package syncplan

import "io/fs"

func isReparse(_ fs.FileInfo) bool { return false }
