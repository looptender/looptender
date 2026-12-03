//go:build darwin || linux

package main

import (
	"errors"
	"io"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

// Each component is opened relative to the preceding acquired directory.
// O_NOFOLLOW rejects symlinks throughout; O_NONBLOCK prevents FIFO-open waits.
// This is bounded acquisition, not an atomic multi-file snapshot or a deadline
// for filesystem I/O. Concurrent in-place writes may evade metadata comparison.
func readCortexRecordFile(path string, max int64) (data []byte, err error) {
	refused := errors.New("file_read_refused")
	if max <= 0 || max > 2<<20 || !strings.HasPrefix(path, "/") {
		return nil, refused
	}
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	if len(parts) > 64 {
		return nil, refused
	}
	fd, e := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if e != nil {
		return nil, refused
	}
	defer func() {
		if fd >= 0 {
			unix.Close(fd)
		}
	}()
	for i, part := range parts {
		if part == "" || part == "." || part == ".." {
			return nil, refused
		}
		flags := unix.O_RDONLY | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_CLOEXEC
		if i < len(parts)-1 {
			flags |= unix.O_DIRECTORY
		}
		next, e := unix.Openat(fd, part, flags, 0)
		if e != nil {
			return nil, refused
		}
		unix.Close(fd)
		fd = next
	}
	f := os.NewFile(uintptr(fd), "cortex-record-input")
	fd = -1
	defer func() {
		if f.Close() != nil {
			data = nil
			err = refused
		}
	}()
	before, e := f.Stat()
	if e != nil || !before.Mode().IsRegular() || before.Size() < 0 || before.Size() > max {
		return nil, refused
	}
	data, e = io.ReadAll(io.LimitReader(f, max+1))
	if e != nil || int64(len(data)) > max {
		return nil, refused
	}
	after, e := f.Stat()
	if e != nil || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return nil, refused
	}
	return data, nil
}
