package snapshot

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"
)

var ErrShortWrite = errors.New("short write")

var (
	faultMu sync.Mutex
	fault   func(path string) (keep int, err error)
)

func InjectWriteFaults(f func(path string) (keep int, err error)) {
	if !testing.Testing() {
		panic("snapshot: InjectWriteFaults called outside a test binary")
	}
	faultMu.Lock()
	fault = f
	faultMu.Unlock()
}

var ENOSPC error = syscall.ENOSPC

func Write(f *os.File, data []byte) error {
	faultMu.Lock()
	inject := fault
	faultMu.Unlock()
	if inject != nil {
		if keep, err := inject(f.Name()); err != nil {
			if keep > len(data) {
				keep = len(data)
			}
			if keep > 0 {
				_, _ = f.Write(data[:keep])
			}
			return err
		}
	}
	n, err := f.Write(data)
	if err == nil && n < len(data) {
		err = ErrShortWrite
	}
	return err
}

func WriteFileAtomic(path string, data []byte, perm os.FileMode, sync bool) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := Write(tmp, data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return err
	}
	if sync {
		if err := Sync(tmp); err != nil {
			tmp.Close()
			return err
		}
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return ReplaceAtomic(name, path)
}

func AppendLine(path string, line []byte, perm os.FileMode) error {
	return appendLine(path, func(bool) []byte { return line }, perm, false)
}

func AppendLineSync(path string, line []byte, perm os.FileMode) error {
	return appendLine(path, func(bool) []byte { return line }, perm, true)
}

func AppendLineNoting(path string, line func(locked bool) []byte, perm os.FileMode) error {
	return appendLine(path, line, perm, false)
}

var AppendLockWait = 3 * time.Second

var AppendLockSkip = time.Minute

var (
	unobtainableMu sync.Mutex
	unobtainable   = map[string]time.Time{}
)

func appendLine(path string, build func(locked bool) []byte, perm os.FileMode, sync bool) error {
	f, err := OpenRegularFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	defer f.Close()
	l, err := OpenRegular(path)
	if err != nil {
		return err
	}
	defer l.Close()
	wait := AppendLockWait
	unobtainableMu.Lock()
	if until, ok := unobtainable[path]; ok && time.Now().Before(until) {
		wait = 0
	}
	unobtainableMu.Unlock()
	locked := false
	for deadline := time.Now().Add(wait); ; time.Sleep(20 * time.Millisecond) {
		ok, err := tryLockAppend(l)
		if err != nil {
			return err
		}
		if ok {
			locked = true
			break
		}
		if !time.Now().Before(deadline) {
			break
		}
	}
	unobtainableMu.Lock()
	if locked {
		delete(unobtainable, path)
	} else if wait > 0 {
		unobtainable[path] = time.Now().Add(AppendLockSkip)
	}
	unobtainableMu.Unlock()
	if locked {
		defer unlockAppend(l)
	}
	line := build(locked)
	info, err := f.Stat()
	if err != nil {
		return err
	}
	end := info.Size()
	if end > 0 {
		if r, err := OpenRegular(path); err == nil {
			last := make([]byte, 1)
			if _, err := r.ReadAt(last, end-1); err == nil && last[0] != '\n' {
				line = append([]byte{'\n'}, line...)
			}
			r.Close()
		}
	}
	if len(line) == 0 || line[len(line)-1] != '\n' {
		line = append(line, '\n')
	}
	if err := Write(f, line); err != nil {
		if now, serr := f.Stat(); locked && serr == nil && now.Size() > end {
			if w, oerr := OpenRegularFile(path, os.O_WRONLY, 0); oerr == nil {
				_ = w.Truncate(end)
				w.Close()
			}
		}
		return err
	}
	if sync {
		return Sync(f)
	}
	return nil
}

func HoldAppendLockForTest(path string) (release func(), err error) {
	if !testing.Testing() {
		panic("snapshot: HoldAppendLockForTest called outside a test binary")
	}
	l, err := OpenRegular(path)
	if err != nil {
		return nil, err
	}
	ok, err := tryLockAppend(l)
	if err != nil || !ok {
		l.Close()
		if err == nil {
			err = errors.New("lock held")
		}
		return nil, err
	}
	return func() { unlockAppend(l); l.Close() }, nil
}
