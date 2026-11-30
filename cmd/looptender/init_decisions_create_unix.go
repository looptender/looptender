//go:build unix

package main

import (
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// createDecisionsRecordEmpty creates path empty, mode 0600, without
// following a symbolic link in any component: each folder is opened from
// the root with O_NOFOLLOW relative to the one before, and the file is
// created exclusively relative to the last, also with O_NOFOLLOW. A folder
// swapped for a link after the checks makes it fail; nothing is created
// through the link. Nothing is ever written to the file.
func createDecisionsRecordEmpty(path string) error {
	dir, name := filepath.Dir(path), filepath.Base(path)
	fd, err := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	for _, part := range strings.Split(strings.TrimPrefix(dir, "/"), "/") {
		if part == "" {
			continue
		}
		next, err := unix.Openat(fd, part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		unix.Close(fd)
		if err != nil {
			return err
		}
		fd = next
	}
	defer unix.Close(fd)
	file, err := unix.Openat(fd, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return err
	}
	return unix.Close(file)
}
