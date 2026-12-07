//go:build unix

package sessionpipe

import (
	"fmt"
	"os"
	"syscall"
)

func openEvents(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}

func fileIdentity(_ *os.File, info os.FileInfo) string {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	return fmt.Sprintf("unix:%d:%d", st.Dev, st.Ino)
}

func othersCanWrite(_ string, info os.FileInfo) (refused bool, known bool) {
	return info.Mode().Perm()&0o022 != 0, true
}
