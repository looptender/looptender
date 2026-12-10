//go:build darwin || linux

package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

var (
	cortexRecordLock         = true
	cortexRecordSameFile     = true
	cortexRecordBeforeLock   func()
	cortexRecordAfterCompare func()
	cortexRecordDirSync      = unix.Fsync
)

func replaceCortexRecordFile(path string, before, data []byte) error {
	refused := errors.New("file_write_refused")
	if !strings.HasPrefix(path, "/") {
		return refused
	}
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	if len(parts) > 64 {
		return refused
	}
	dir, e := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if e != nil {
		return refused
	}
	defer func() { unix.Close(dir) }()
	for _, part := range parts[:len(parts)-1] {
		if part == "" || part == "." || part == ".." {
			return refused
		}
		next, e := unix.Openat(dir, part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if e != nil {
			return refused
		}
		unix.Close(dir)
		dir = next
	}
	name := parts[len(parts)-1]
	if name == "" || name == "." || name == ".." {
		return refused
	}
	fd, e := unix.Openat(dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if e != nil {
		return refused
	}
	f := os.NewFile(uintptr(fd), "cortex-record-target")
	defer f.Close()
	info, e := f.Stat()
	if e != nil || !info.Mode().IsRegular() {
		return refused
	}
	if cortexRecordBeforeLock != nil {
		cortexRecordBeforeLock()
	}
	if cortexRecordLock {
		if e := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); e != nil {
			if errors.Is(e, unix.EWOULDBLOCK) {
				return errors.New("file_locked")
			}
			return errors.New("file_lock_unavailable")
		}
	}
	if cortexRecordSameFile {
		var opened, named unix.Stat_t
		if unix.Fstat(fd, &opened) != nil {
			return refused
		}
		if e := unix.Fstatat(dir, name, &named, unix.AT_SYMLINK_NOFOLLOW); e != nil || opened.Dev != named.Dev || opened.Ino != named.Ino {
			return errors.New("file_changed")
		}
	}
	current, e := io.ReadAll(io.LimitReader(f, int64(len(before))+1))
	if e != nil || !bytes.Equal(current, before) {
		return errors.New("file_changed")
	}
	if cortexRecordAfterCompare != nil {
		cortexRecordAfterCompare()
	}
	var suffix [8]byte
	if _, e := rand.Read(suffix[:]); e != nil {
		return refused
	}
	tmp := "." + name + ".append-" + hex.EncodeToString(suffix[:]) + ".tmp"
	perm := uint32(info.Mode().Perm())
	tfd, e := unix.Openat(dir, tmp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if e != nil {
		return refused
	}
	t := os.NewFile(uintptr(tfd), "cortex-record-replacement")
	written := false
	defer func() {
		if !written {
			unix.Unlinkat(dir, tmp, 0)
		}
	}()
	n, e := t.Write(data)
	if e != nil || n != len(data) || unix.Fchmod(tfd, perm) != nil || t.Sync() != nil {
		t.Close()
		return refused
	}
	if t.Close() != nil {
		return refused
	}
	if unix.Renameat(dir, tmp, dir, name) != nil {
		return refused
	}
	written = true
	if cortexRecordDirSync(dir) != nil {
		return errors.New("file_sync_unconfirmed")
	}
	return nil
}
