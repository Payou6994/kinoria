//go:build unix

package play

import (
	"os"
	"syscall"
)

// fileGID donne le groupe propriétaire d'un fichier (pour indiquer le group_add à ajouter).
func fileGID(fi os.FileInfo) (uint32, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return st.Gid, true
}
