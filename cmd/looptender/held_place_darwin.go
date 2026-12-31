package main

import (
	"fmt"
	"slices"
	"syscall"

	"golang.org/x/sys/unix"
)

func createdAt(path string, s *syscall.Stat_t) string {
	var fs unix.Statfs_t
	if unix.Statfs(path, &fs) != nil || !slices.Contains([]string{"apfs", "hfs", "exfat", "msdos"}, unix.ByteSliceToString(fs.Fstypename[:])) || s.Birthtimespec.Sec <= 0 {
		return ""
	}
	return fmt.Sprintf("%d.%09d", s.Birthtimespec.Sec, s.Birthtimespec.Nsec)
}
