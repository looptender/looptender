package lock

import (
	"errors"
	"os"
	"path/filepath"
	"sync"

	"github.com/looptender/looptender/internal/snapshot"
)

var ErrHeld = errors.New("lock held by another process")

const (
	Tick            = "tick"
	Daemon          = "daemon"
	Control         = "control"
	Service         = "service"
	Launch          = "launch"
	CursorOperation = "cursor-operation"
)

type Lock struct {
	mu         sync.Mutex
	f          *os.File
	diagnostic *DaemonLease
	directory  *os.File
}

func Acquire(stateDir string) (*Lock, error) { return AcquireNamed(stateDir, Tick) }

func AcquireNamed(stateDir, name string) (*Lock, error) {
	if name == Control {
		if err := os.MkdirAll(stateDir, 0o700); err != nil {
			return nil, err
		}
		return acquireControlIn(stateDir)
	}
	l, err := acquireNamed(stateDir, name, lockFile)
	if err == nil && name == Daemon {
		l.initializeDiagnostic(stateDir)
	}
	return l, err
}

func AcquireNamedShared(stateDir, name string) (*Lock, error) {
	return acquireNamed(stateDir, name, lockFileShared)
}

func openLock(path string, flag int, perm os.FileMode) (*os.File, error) {
	f, err := snapshot.OpenRegularFile(path, flag, perm)
	if errors.Is(err, snapshot.ErrNotRegular) {
		return nil, NotAFile(path)
	}
	return f, err
}

func NotAFile(path string) error { return notAFile{path} }

type notAFile struct{ path string }

func (e notAFile) Error() string {
	return e.path + ": this lock file is not a regular file; remove it and run this again: looptender makes a new one"
}

func (notAFile) Unwrap() error { return snapshot.ErrNotRegular }

func acquireNamed(stateDir, name string, try func(*os.File) error) (*Lock, error) {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return nil, err
	}
	f, err := openLock(filepath.Join(stateDir, name+".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := try(f); err != nil {
		f.Close()
		return nil, err
	}
	return &Lock{f: f}, nil
}

func (l *Lock) Release() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	l.diagnostic.Revoke()
	f, directory := l.f, l.directory
	l.f, l.directory = nil, nil
	l.mu.Unlock()
	if f == nil {
		return nil
	}
	err := unlockFile(f)
	cerr := f.Close()
	if directory != nil {
		_ = directory.Close()
	}
	if err != nil {
		return err
	}
	return cerr
}

func Held(dir, name string) (bool, error) {
	return HeldFile(filepath.Join(dir, name+".lock"))
}

func HeldFile(path string) (bool, error) {
	f, err := openLock(path, os.O_RDWR, 0)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	if err := lockFile(f); err != nil {
		if errors.Is(err, ErrHeld) {
			return true, nil
		}
		return false, err
	}
	return false, unlockFile(f)
}

func HoldFile(path string) (*Lock, error) {
	f, err := openLock(path, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	if err := lockFile(f); err != nil {
		f.Close()
		return nil, err
	}
	return &Lock{f: f}, nil
}

func AcquireNamedCreated(stateDir, name string, g snapshot.CreationGuard) (*Lock, error) {
	return acquireNamedCreated(stateDir, name, g, lockFile, (*os.File).Close)
}
func acquireNamedCreated(stateDir, name string, g snapshot.CreationGuard, try func(*os.File) error, closeFile func(*os.File) error) (*Lock, error) {
	if g == nil || (name != Tick && name != Control) {
		return nil, snapshot.ErrCreation
	}
	f, err := snapshot.CreateFileScoped(filepath.Join(stateDir, name+".lock"), os.O_RDWR, g)
	if err != nil {
		return nil, snapshot.ErrCreation
	}
	if g.Check(snapshot.BeforeValidate, stateDir, f.Name()) != nil {
		if closeFile(f) != nil {
			g.RetainUnknown(f.Name())
		}
		return nil, snapshot.ErrCreation
	}
	if err := try(f); err != nil {
		if closeFile(f) != nil {
			g.RetainUnknown(f.Name())
		}
		return nil, snapshot.ErrCreation
	}
	return &Lock{f: f}, nil
}

func HoldOpen(f *os.File) (*Lock, error) {
	if err := lockFile(f); err != nil {
		return nil, err
	}
	return &Lock{f: f}, nil
}
