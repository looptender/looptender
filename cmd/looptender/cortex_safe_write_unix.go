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
	cortexSafeLock         = true
	cortexSafeRecheck      = true
	cortexSafeBeforeLock   func(i int)
	cortexSafeAfterRead    func()
	cortexSafeBeforeRename func(i int)
	cortexSafeAfterRecheck func()
	cortexSafeAfterWrite   func(i int) error
)

type cortexSafeTxn struct {
	lockedDirs map[[2]uint64]bool
}

type cortexSafeHandle struct {
	op       *cortexWriteOp
	dir      int
	name     string
	file     *os.File
	perm     uint32
	creating bool
	dev, ino uint64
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

func cortexDirNames(dir int) ([]string, error) {
	fd, e := unix.Openat(dir, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if e != nil {
		return nil, e
	}
	f := os.NewFile(uintptr(fd), "cortex-safe-dir")
	defer f.Close()
	return f.Readdirnames(-1)
}

func cortexExactName(dir int, name string) error {
	names, err := cortexDirNames(dir)
	if err != nil {
		return errors.New("file_write_refused")
	}
	folded := false
	for _, n := range names {
		if n == name {
			return nil
		}
		folded = folded || strings.EqualFold(n, name)
	}
	if folded {
		return errors.New("file_name_case")
	}
	return nil
}

func (t *cortexSafeTxn) lockDir(dir int) error {
	var st unix.Stat_t
	if unix.Fstat(dir, &st) != nil {
		return errors.New("file_write_refused")
	}
	key := [2]uint64{uint64(st.Dev), st.Ino}
	if t.lockedDirs[key] {
		return nil
	}
	if cortexSafeLock {
		if e := unix.Flock(dir, unix.LOCK_EX|unix.LOCK_NB); e != nil {
			if errors.Is(e, unix.EWOULDBLOCK) {
				return errors.New("file_locked")
			}
			return errors.New("file_lock_unavailable")
		}
	}
	t.lockedDirs[key] = true
	return nil
}

func (t *cortexSafeTxn) open(root int, op *cortexWriteOp) (*cortexSafeHandle, error) {
	refused := errors.New("file_write_refused")
	parts := strings.Split(op.rel, "/")
	dir, e := unix.Openat(root, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if e != nil {
		return nil, refused
	}
	for _, part := range parts[:len(parts)-1] {
		if err := cortexExactName(dir, part); err != nil {
			unix.Close(dir)
			return nil, err
		}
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
	if err := cortexExactName(dir, name); err != nil {
		h.close()
		return nil, err
	}
	fd, e := unix.Openat(dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if errors.Is(e, unix.ENOENT) {
		if !op.create {
			h.close()
			return nil, errors.New("file_missing")
		}
		if err := t.lockDir(dir); err != nil {
			h.close()
			return nil, err
		}
		var st unix.Stat_t
		se := unix.Fstatat(dir, name, &st, unix.AT_SYMLINK_NOFOLLOW)
		if errors.Is(se, unix.ENOENT) {
			h.creating, h.perm = true, 0600
			if op.perm != 0 {
				h.perm = op.perm
			}
			return h, nil
		}
		fd, e = unix.Openat(dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	}
	if e != nil {
		h.close()
		return nil, refused
	}
	h.file = os.NewFile(uintptr(fd), "cortex-safe-target")
	info, e := h.file.Stat()
	if e != nil || !info.Mode().IsRegular() {
		h.close()
		return nil, refused
	}
	h.perm = uint32(info.Mode().Perm())
	return h, nil
}

func (h *cortexSafeHandle) close() {
	if h.file != nil {
		h.file.Close()
	}
	unix.Close(h.dir)
}

func (h *cortexSafeHandle) max() int64 {
	if h.op.max > 0 {
		return h.op.max
	}
	return cortexSafeMaxReadBytes
}

func (h *cortexSafeHandle) lockAndRead() error {
	if h.creating {
		h.op.before, h.op.existed = nil, false
		return nil
	}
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
	h.dev, h.ino = uint64(opened.Dev), opened.Ino
	data, e := io.ReadAll(io.LimitReader(io.NewSectionReader(h.file, 0, h.max()+1), h.max()+1))
	if e != nil {
		return errors.New("file_read_refused")
	}
	if int64(len(data)) > h.max() {
		return errors.New("file_too_large")
	}
	h.op.before, h.op.existed = data, true
	return nil
}

func (h *cortexSafeHandle) removeStaleTemps() {
	names, err := cortexDirNames(h.dir)
	if err != nil {
		return
	}
	prefix := "." + h.name + ".write-"
	for _, n := range names {
		if !strings.HasPrefix(n, prefix) || !strings.HasSuffix(n, ".tmp") {
			continue
		}
		if id := strings.TrimSuffix(strings.TrimPrefix(n, prefix), ".tmp"); len(id) == 16 && strings.Trim(id, "0123456789abcdef") == "" {
			unix.Unlinkat(h.dir, n, 0)
		}
	}
}

func (h *cortexSafeHandle) unchangedSinceRead() error {
	if !cortexSafeRecheck {
		return nil
	}
	var named unix.Stat_t
	e := unix.Fstatat(h.dir, h.name, &named, unix.AT_SYMLINK_NOFOLLOW)
	if h.creating {
		if !errors.Is(e, unix.ENOENT) {
			return errors.New("file_changed")
		}
		return nil
	}
	if e != nil || uint64(named.Dev) != h.dev || named.Ino != h.ino {
		return errors.New("file_changed")
	}
	now, err := io.ReadAll(io.NewSectionReader(h.file, 0, h.max()+1))
	if err != nil || !bytes.Equal(now, h.op.before) {
		return errors.New("file_changed")
	}
	return nil
}

func (h *cortexSafeHandle) write(data []byte) error {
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
	defer unix.Unlinkat(h.dir, tmp, 0)
	n, e := t.Write(data)
	if e != nil || n != len(data) || unix.Fchmod(tfd, h.perm) != nil || t.Sync() != nil {
		t.Close()
		return refused
	}
	if t.Close() != nil {
		return refused
	}
	if err := h.unchangedSinceRead(); err != nil {
		return err
	}
	if cortexSafeAfterRecheck != nil {
		cortexSafeAfterRecheck()
	}
	if h.creating {
		if e := unix.Linkat(h.dir, tmp, h.dir, h.name, 0); e != nil {
			if errors.Is(e, unix.EEXIST) {
				return errors.New("file_changed")
			}
			return refused
		}
	} else {
		if h.op.archive != "" {
			if e := unix.Linkat(h.dir, h.name, h.dir, h.op.archive, 0); e != nil && !errors.Is(e, unix.EEXIST) {
				return refused
			}
		}
		if unix.Renameat(h.dir, tmp, h.dir, h.name) != nil {
			return refused
		}
	}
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
	txn := &cortexSafeTxn{lockedDirs: map[[2]uint64]bool{}}
	handles := make([]*cortexSafeHandle, 0, len(ops))
	defer func() {
		for _, h := range handles {
			h.close()
		}
	}()
	for i, op := range ops {
		h, err := txn.open(rootFD, op)
		if err != nil {
			return err
		}
		handles = append(handles, h)
		if cortexSafeBeforeLock != nil {
			cortexSafeBeforeLock(i)
		}
		if err := h.lockAndRead(); err != nil {
			return err
		}
		h.removeStaleTemps()
	}
	if cortexSafeAfterRead != nil {
		cortexSafeAfterRead()
	}
	if err := cortexComputeOps(ops); err != nil {
		return err
	}
	for i, h := range handles {
		if h.op.existed && bytes.Equal(h.op.before, h.op.after) {
			continue
		}
		if cortexSafeBeforeRename != nil {
			cortexSafeBeforeRename(i)
		}
		if err := h.write(h.op.after); err != nil {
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
	txn := &cortexSafeTxn{lockedDirs: map[[2]uint64]bool{}}
	h, err := txn.open(dir, &cortexWriteOp{rel: cortexjournal.Path, max: cortexJournalMaxBytes})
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
