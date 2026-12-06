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

// Test seams, left at their defaults outside tests. cortexRecordLock and
// cortexRecordSameFile are turned off only by the controls that show what
// each prevents; cortexRecordBeforeLock runs after the target is opened and
// before it is locked, cortexRecordAfterCompare between the comparison and
// the rename; cortexRecordDirSync stands in for the final directory sync.
var (
	cortexRecordLock         = true
	cortexRecordSameFile     = true
	cortexRecordBeforeLock   func()
	cortexRecordAfterCompare func()
	cortexRecordDirSync      = unix.Fsync
)

// replaceCortexRecordFile replaces path with data when its content is still
// before. The parent directory is acquired component by component without
// following symlinks. The opened target is locked with an exclusive advisory
// flock without waiting (file_locked if another writer holds it), checked to
// still be the file at that name, re-read and compared; data then goes to a
// new private file in the same directory that is synced and renamed over the
// target, so a reader sees the old file or the new one, never a prefix. The
// lock is held until after the rename, so a second writer that follows the
// lock is refused rather than overwriting the first. Errors are fixed codes.
// The lock is advisory: an editor that ignores flock is caught only by the
// comparison, as before.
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
	// Closing f releases the lock; it stays open until after the rename.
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
		// A writer that renamed its replacement and released the lock leaves
		// this descriptor on the old file; its name now names another one.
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
	// The rename has happened; a failed directory sync leaves it in place but
	// not yet durable, which is reported rather than hidden.
	if cortexRecordDirSync(dir) != nil {
		return errors.New("file_sync_unconfirmed")
	}
	return nil
}
