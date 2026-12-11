//go:build unix

package main

import (
	"fmt"

	"golang.org/x/sys/unix"
)

func accountProgramIdentity(path string) (string, bool) {
	var st unix.Stat_t
	if unix.Stat(path, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG {
		return "", false
	}
	return fmt.Sprintf("%d:%d:%d:%d:%d:%d:%d", uint64(st.Dev), uint64(st.Ino), st.Size, st.Mtim.Nano(), st.Ctim.Nano(), uint32(st.Mode), st.Uid), true
}
