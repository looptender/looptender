//go:build unix

package state

import (
	"os"
	"syscall"
)

func ownedByUser(info os.FileInfo, orRoot bool) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && (int(st.Uid) == os.Getuid() || orRoot && st.Uid == 0)
}
