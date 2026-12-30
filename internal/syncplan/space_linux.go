//go:build linux

package syncplan

import (
	"os"
	"syscall"
)

func freeBytes(r *os.Root) (uint64, bool) {
	f, e := r.Open(".")
	if e != nil {
		return 0, false
	}
	defer f.Close()
	var st syscall.Statfs_t
	if e = syscall.Fstatfs(int(f.Fd()), &st); e != nil {
		return 0, false
	}
	if st.Bsize <= 0 {
		return 0, false
	}
	b := uint64(st.Bsize)
	a := uint64(st.Bavail)
	if a > ^uint64(0)/b {
		return ^uint64(0), true
	}
	return a * b, true
}
