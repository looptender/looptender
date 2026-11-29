//go:build darwin

package lock

import (
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

func openEvidence(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
}
func nativeIdentity(f *os.File) (string, error) {
	var s unix.Stat_t
	var fs unix.Statfs_t
	if unix.Fstat(int(f.Fd()), &s) != nil || unix.Fstatfs(int(f.Fd()), &fs) != nil {
		return "", errEvidence
	}
	typ := strings.TrimRight(string(fs.Fstypename[:]), "\x00")
	if fs.Flags&unix.MNT_LOCAL == 0 || (typ != "apfs" && typ != "hfs") {
		return "", errEvidence
	}
	return fmt.Sprintf("darwin:%x:%x", s.Dev, s.Ino), nil
}

func privateEvidence(f *os.File) bool {
	var s unix.Stat_t
	return unix.Fstat(int(f.Fd()), &s) == nil && s.Uid == uint32(os.Geteuid()) && s.Nlink == 1 && s.Mode&0777 == 0600
}
