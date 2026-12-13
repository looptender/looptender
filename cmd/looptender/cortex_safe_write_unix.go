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

	"github.com/looptender/looptender/internal/cortexjournal"
	"golang.org/x/sys/unix"
)

var (
	cortexSafeLock       = true
	cortexSafeAfterRead  func()
	cortexSafeAfterWrite func(i int) error
)

type cortexSafeHandle struct {
	op      *cortexWriteOp
	dir     int
	name    string
	file    *os.File
	perm    uint32
	created bool
}

func cortexSafeSupported() bool { return true }

func cortexOpenDirNoFollow(abs string) (int, error) {
	refused := errors.New("file_write_refused")
	if !strings.HasPrefix(abs, "/") {
		return -1, refused
	}
	dir, e := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if e != nil {
		return -1, refused
	}
	for _, part := range strings.Split(strings.TrimPrefix(abs, "/"), "/") {
		if part == "" {
			continue
		}
		if part == "." || part == ".." {
			unix.Close(dir)
			return -1, refused
		}
		next, e := unix.Openat(dir, part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		unix.Close(dir)
		if e != nil {
			return -1, refused
		}
		dir = next
	}
	return dir, nil
}

func cortexSafeOpen(root int, op *cortexWriteOp) (*cortexSafeHandle, error) {
	refused := errors.New("file_write_refused")
	parts := strings.Split(op.rel, "/")
	dir, e := unix.Dup(root)
	if e != nil {
		return nil, refused
	}
	for _, part := range parts[:len(parts)-1] {
		next, e := unix.Openat(dir, part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if errors.Is(e, unix.ENOENT) && op.create {
			if me := unix.Mkdirat(dir, part, 0700); me != nil && !errors.Is(me, unix.EEXIST) {
				unix.Close(dir)
				return nil, refused
			}
			next, e = unix.Openat(dir, part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		}
		unix.Close(dir)
		if e != nil {
			if errors.Is(e, unix.ENOENT) {
				return nil, errors.New("file_missing")
			}
			return nil, refused
		}
		dir = next
	}
	name := parts[len(parts)-1]
	h := &cortexSafeHandle{op: op, dir: dir, name: name}
	fd, e := unix.Openat(dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if errors.Is(e, unix.ENOENT) {
		if !op.create {
			unix.Close(dir)
			return nil, errors.New("file_missing")
		}
		fd, e = unix.Openat(dir, name, unix.O_RDONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
		if e == nil {
			h.created = true
		} else if errors.Is(e, unix.EEXIST) {
			fd, e = unix.Openat(dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		}
	}
	if e != nil {
		unix.Close(dir)
		return nil, refused
	}
	h.file = os.NewFile(uintptr(fd), "cortex-safe-target")
	info, e := h.file.Stat()
	if e != nil || !info.Mode().IsRegular() {
		h.close()
		return nil, refused
	}
	h.perm = uint32(info.Mode().Perm())
	if h.created {
		h.perm = 0600
	}
	return h, nil
}

func (h *cortexSafeHandle) close() {
	if h.file != nil {
		h.file.Close()
	}
	unix.Close(h.dir)
}

func (h *cortexSafeHandle) lockAndRead() error {
	fd := int(h.file.Fd())
	if cortexSafeLock {
		if e := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); e != nil {
			if errors.Is(e, unix.EWOULDBLOCK) {
				return errors.New("file_locked")
			}
			return errors.New("file_lock_unavailable")
		}
	}
	var opened, named unix.Stat_t
	if unix.Fstat(fd, &opened) != nil {
		return errors.New("file_write_refused")
	}
	if e := unix.Fstatat(h.dir, h.name, &named, unix.AT_SYMLINK_NOFOLLOW); e != nil || opened.Dev != named.Dev || opened.Ino != named.Ino {
		return errors.New("file_changed")
	}
	max := h.op.max
	if max <= 0 {
		max = cortexSafeMaxReadBytes
	}
	data, e := io.ReadAll(io.LimitReader(h.file, max+1))
	if e != nil {
		return errors.New("file_read_refused")
	}
	if int64(len(data)) > max {
		return errors.New("file_too_large")
	}
	h.op.before, h.op.existed = data, !h.created
	return nil
}

func (h *cortexSafeHandle) discardCreated() {
	if !h.created {
		return
	}
	var opened, named unix.Stat_t
	if unix.Fstat(int(h.file.Fd()), &opened) != nil || unix.Fstatat(h.dir, h.name, &named, unix.AT_SYMLINK_NOFOLLOW) != nil {
		return
	}
	if opened.Dev == named.Dev && opened.Ino == named.Ino && named.Size == 0 {
		unix.Unlinkat(h.dir, h.name, 0)
	}
}

func (h *cortexSafeHandle) replace(data []byte) error {
	refused := errors.New("file_write_refused")
	var suffix [8]byte
	if _, e := rand.Read(suffix[:]); e != nil {
		return refused
	}
	tmp := "." + h.name + ".write-" + hex.EncodeToString(suffix[:]) + ".tmp"
	tfd, e := unix.Openat(h.dir, tmp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if e != nil {
		return refused
	}
	t := os.NewFile(uintptr(tfd), "cortex-safe-replacement")
	written := false
	defer func() {
		if !written {
			unix.Unlinkat(h.dir, tmp, 0)
		}
	}()
	n, e := t.Write(data)
	if e != nil || n != len(data) || unix.Fchmod(tfd, h.perm) != nil || t.Sync() != nil {
		t.Close()
		return refused
	}
	if t.Close() != nil {
		return refused
	}
	if unix.Renameat(h.dir, tmp, h.dir, h.name) != nil {
		return refused
	}
	written = true
	if unix.Fsync(h.dir) != nil {
		return errors.New("file_sync_unconfirmed")
	}
	return nil
}

func cortexLockedWrite(root string, ops []*cortexWriteOp) error {
	if err := cortexWriteOpsValid(ops); err != nil {
		return err
	}
	rootFD, err := cortexOpenDirNoFollow(root)
	if err != nil {
		return err
	}
	defer unix.Close(rootFD)
	handles := make([]*cortexSafeHandle, 0, len(ops))
	committed := false
	defer func() {
		for _, h := range handles {
			if !committed {
				h.discardCreated()
			}
			h.close()
		}
	}()
	for _, op := range ops {
		h, err := cortexSafeOpen(rootFD, op)
		if err != nil {
			return err
		}
		handles = append(handles, h)
		if err := h.lockAndRead(); err != nil {
			return err
		}
	}
	if cortexSafeAfterRead != nil {
		cortexSafeAfterRead()
	}
	if err := cortexComputeOps(ops); err != nil {
		return err
	}
	committed = true
	for i, h := range handles {
		if h.op.existed && bytes.Equal(h.op.before, h.op.after) {
			continue
		}
		if err := h.replace(h.op.after); err != nil {
			return err
		}
		if cortexSafeAfterWrite != nil {
			if err := cortexSafeAfterWrite(i); err != nil {
				return err
			}
		}
	}
	return nil
}

func readCortexJournalFile(root string) ([]byte, error) {
	dir, err := cortexOpenDirNoFollow(root)
	if err != nil {
		return nil, err
	}
	defer unix.Close(dir)
	h, err := cortexSafeOpen(dir, &cortexWriteOp{rel: cortexjournal.Path, max: cortexJournalMaxBytes})
	if err != nil {
		return nil, err
	}
	defer h.close()
	data, e := io.ReadAll(io.LimitReader(h.file, cortexJournalMaxBytes+1))
	if e != nil || int64(len(data)) > cortexJournalMaxBytes {
		return nil, errors.New("file_read_refused")
	}
	return data, nil
}
