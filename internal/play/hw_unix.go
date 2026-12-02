//go:build unix

package play

import (
	"os"
	"syscall"
)

// fileGID gives the owning group of a file (to suggest the group_add to add).
func fileGID(fi os.FileInfo) (uint32, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return st.Gid, true
}
