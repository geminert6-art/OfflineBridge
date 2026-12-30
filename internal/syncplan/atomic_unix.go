//go:build !windows

package syncplan

import "os"

func replaceCheckpoint(src, dst string) error { return os.Rename(src, dst) }
func syncDirectory(dir string) error {
	f, e := os.Open(dir)
	if e != nil {
		return e
	}
	defer f.Close()
	return f.Sync()
}

func syncDirHandle(f *os.File) error { return f.Sync() }
