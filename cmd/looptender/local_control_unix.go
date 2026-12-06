//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/state"
	"golang.org/x/sys/unix"
)

func localOpenAt(dir int, name string, flags int) (*os.File, error) {
	fd, err := unix.Openat(dir, name, flags|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0600)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), name)
	i, err := f.Stat()
	if err == nil && i.Mode().IsRegular() {
		if id, ok := state.IdentityOf(i); ok && id.Nlink == 1 {
			return f, nil
		}
	}
	f.Close()
	return nil, control.ErrLocalControl
}

func localRead(f *os.File) ([]byte, error) {
	b, err := io.ReadAll(io.NewSectionReader(f, 0, control.LocalControlLimit+1))
	if err != nil || len(b) > control.LocalControlLimit {
		return nil, control.ErrLocalControl
	}
	return b, nil
}

func localEntryMatches(dir int, name string, held *os.File) bool {
	current, err := localOpenAt(dir, name, unix.O_RDONLY)
	if err != nil {
		return false
	}
	defer current.Close()
	a, err := current.Stat()
	b, e := held.Stat()
	return err == nil && e == nil && os.SameFile(a, b)
}

// Controls and locks must already exist. Every leaf open and the final rename
// are relative to the retained directory. A swapped ancestor cannot redirect
// publication. Rechecking names fences cooperating writers and detects observed
// replacements; arbitrary concurrent filesystem edits are not transactional.
func saveLocalHold(ctx context.Context, r localHoldRequest, beforePublish func()) error {
	return saveLocalHoldWith(ctx, r, beforePublish, localPublicationOps())
}

type localPublication struct {
	reopen  func(int, string, int) (*os.File, error)
	stat    func(int, *unix.Stat_t) error
	write   func(*os.File, []byte) (int, error)
	close   func(*os.File) error
	replace func(int, string, int, string) error
	syncDir func(*os.File) error
}

func localPublicationOps() localPublication {
	return localPublication{localOpenAt, unix.Fstat, (*os.File).Write, (*os.File).Close, unix.Renameat, (*os.File).Sync}
}

// Inspect the entry without opening another descriptor: cleanup can still run
// when reopening the staging file failed because the descriptor table was full.
func removeLocalStage(dir int, name string, owned *unix.Stat_t) error {
	var entry unix.Stat_t
	err := unix.Fstatat(dir, name, &entry, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err != nil || owned == nil || entry.Dev != owned.Dev || entry.Ino != owned.Ino || entry.Nlink != 1 {
		return errLocalStageCleanup
	}
	if err := unix.Unlinkat(dir, name, 0); err != nil {
		return errors.Join(errLocalStageCleanup, err)
	}
	return nil
}

func saveLocalHoldWith(ctx context.Context, r localHoldRequest, beforePublish func(), ops localPublication) (result error) {
	if !state.CleanPath(r.runtime) || (r.next == nil && (!control.ValidLocalIncarnation(r.incarnation) || (r.gate != "paused" && r.gate != "stop"))) || (r.next != nil && r.snapshot == nil) {
		return control.ErrLocalControl
	}
	canonical, err := filepath.EvalSymlinks(r.runtime)
	if err != nil || canonical != r.runtime {
		return control.ErrLocalControl
	}
	fd, err := unix.Open(canonical, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	dir := os.NewFile(uintptr(fd), canonical)
	defer dir.Close()
	original, err := localOpenAt(fd, control.FileName, unix.O_RDONLY)
	if err != nil {
		return err
	}
	defer original.Close()
	if r.file != nil {
		info, err := original.Stat()
		if err != nil || !os.SameFile(info, r.file) {
			return control.ErrLocalControl
		}
	}
	raw, err := localRead(original)
	if err != nil {
		return err
	}
	if r.snapshot != nil && !bytes.Equal(r.snapshot, raw) {
		return control.ErrLocalControl
	}
	var record *control.LocalControl
	if r.next == nil {
		record, err = control.DecodeLocalControl(raw)
		if err != nil || record.Owner.Incarnation != r.incarnation || record.Owner.Coordinator.Runtime != canonical {
			return control.ErrLocalControl
		}
	}
	lk, err := localOpenAt(fd, "control.lock", unix.O_RDWR)
	if err != nil {
		return err
	}
	defer lk.Close()
	if err := unix.Flock(int(lk.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		if errors.Is(err, unix.EWOULDBLOCK) {
			return lock.ErrHeld
		}
		return err
	}
	directoryMatches := func() bool {
		resolved, pathErr := filepath.EvalSymlinks(canonical)
		current, statErr := os.Lstat(canonical)
		held, heldErr := dir.Stat()
		return pathErr == nil && resolved == canonical && statErr == nil && heldErr == nil && os.SameFile(current, held)
	}
	verify := func() bool {
		if ctx.Err() != nil || !directoryMatches() {
			return false
		}
		if !localEntryMatches(fd, "control.lock", lk) || !localEntryMatches(fd, control.FileName, original) {
			return false
		}
		current, e := localRead(original)
		return e == nil && bytes.Equal(current, raw) && (r.check == nil || record == nil || r.check(record.Owner)) && (r.recheck == nil || r.recheck())
	}
	if !verify() {
		return control.ErrLocalControl
	}
	var next []byte
	if r.next != nil {
		next, err = r.next(raw)
	} else {
		next, err = record.Restrict(r.gate, time.Now())
	}
	if err != nil {
		return err
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return err
	}
	name := ".local-control-" + hex.EncodeToString(random[:])
	stageFD, err := unix.Openat(fd, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return err
	}
	tmp := os.NewFile(uintptr(stageFD), name)
	var staged *os.File
	var owned *unix.Stat_t
	// Install cleanup before the first Stat or reopen. Keep the creating
	// descriptor, or its verified reader, alive until cleanup finishes.
	writerClosed := false
	defer func() {
		if err := removeLocalStage(fd, name, owned); err != nil {
			result = errors.Join(result, err)
		}
		if staged != nil {
			staged.Close()
		}
		if !writerClosed {
			tmp.Close()
		}
	}()
	var identity unix.Stat_t
	if err := ops.stat(stageFD, &identity); err != nil {
		return err
	}
	owned = &identity
	if identity.Mode&unix.S_IFMT != unix.S_IFREG || identity.Nlink != 1 {
		return control.ErrLocalControl
	}
	staged, err = ops.reopen(fd, name, unix.O_RDONLY)
	if err != nil {
		return err
	}
	var reader unix.Stat_t
	if err := ops.stat(int(staged.Fd()), &reader); err != nil {
		return err
	}
	if reader.Dev != identity.Dev || reader.Ino != identity.Ino {
		return control.ErrLocalControl
	}
	n, writeErr := ops.write(tmp, next)
	if n != len(next) && writeErr == nil {
		writeErr = io.ErrShortWrite
	}
	syncErr := tmp.Sync()
	closeErr := ops.close(tmp)
	writerClosed = true
	if err := errors.Join(writeErr, syncErr, closeErr); err != nil {
		return err
	}
	if beforePublish != nil {
		beforePublish()
	}
	sameContent := func() bool {
		data, err := localRead(staged)
		return err == nil && bytes.Equal(data, next)
	}
	if !localEntryMatches(fd, name, staged) || !sameContent() || !verify() {
		return control.ErrLocalControl
	}
	if err := ops.replace(fd, name, fd, control.FileName); err != nil {
		return err
	}
	if err := ops.syncDir(dir); err != nil {
		return err
	}
	// Confirm publication in the requested directory, including the held lock.
	if !directoryMatches() || !localEntryMatches(fd, "control.lock", lk) || !localEntryMatches(fd, control.FileName, staged) || !sameContent() {
		return control.ErrLocalControl
	}
	return nil
}
