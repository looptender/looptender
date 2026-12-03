// Package lock gives one process at a time ownership of a named lock in a
// loop's state directory. The operating system releases the lock when the
// holder exits, so a crashed process never leaves a stale lock and nothing
// ever has to steal one by age.
package lock

import (
	"errors"
	"os"
	"path/filepath"
	"sync"

	"github.com/looptender/looptender/internal/snapshot"
)

// ErrHeld means another process holds the lock.
var ErrHeld = errors.New("lock held by another process")

// Names of the locks keepgoing uses.
//
// A new lock file under the per-user directories or a loop's state
// directory must also be added to migrateLockNames in
// cmd/looptender/migrate.go, or keepgoing migrate neither looks at it nor
// holds it while the directories move.
const (
	Tick    = "tick"
	Daemon  = "daemon"
	Control = "control"
	Service = "service"
	// Launch is held by start --background from a BB thread around its
	// clean-up of earlier launches, the launch and its acknowledgement.
	Launch = "launch"
	// CursorOperation serializes the concrete cursor adapter's sampling,
	// session admission and launch-version publication, not the wrapper.
	CursorOperation = "cursor-operation"
)

// Lock is a held lock.
type Lock struct {
	mu         sync.Mutex
	f          *os.File
	diagnostic *DaemonLease
	directory  *os.File
}

// Acquire takes the tick lock without waiting.
func Acquire(stateDir string) (*Lock, error) { return AcquireNamed(stateDir, Tick) }

// AcquireNamed takes the named lock without waiting.
func AcquireNamed(stateDir, name string) (*Lock, error) {
	l, err := acquireNamed(stateDir, name, lockFile)
	if err == nil && name == Daemon {
		l.initializeDiagnostic(stateDir)
	}
	return l, err
}

// AcquireNamedShared takes a shared observation lock without waiting. Other
// shared readers may overlap; existing exclusive holders and contenders keep
// their exclusion semantics. A shared guard fences generation changes; it does
// not serialize writers. Generic mutation is prohibited. The runner's narrowly
// documented same-generation idempotent session restoration is the sole
// exception: concurrent publishers must derive identical bytes and publish
// atomically. This does not authorize SaveSession or other runner mutations.
func AcquireNamedShared(stateDir, name string) (*Lock, error) {
	return acquireNamed(stateDir, name, lockFileShared)
}

func acquireNamed(stateDir, name string, try func(*os.File) error) (*Lock, error) {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(stateDir, name+".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := try(f); err != nil {
		f.Close()
		return nil, err
	}
	return &Lock{f: f}, nil
}

// Release drops the lock.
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

// Held reports whether a process holds the named lock in dir right now. It
// creates nothing: a directory or lock file that does not exist is not
// held. It takes the lock for an instant to find out, so a check that
// starts at that instant may skip; use it only where that is acceptable.
// An error means it could not tell.
func Held(dir, name string) (bool, error) {
	return HeldFile(filepath.Join(dir, name+".lock"))
}

// HeldFile is Held for a lock file given by its path.
func HeldFile(path string) (bool, error) {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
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

// HoldFile takes the lock in an existing lock file without waiting and
// without creating anything. It returns ErrHeld when another holder has it,
// and an error satisfying os.ErrNotExist when there is no such file.
func HoldFile(path string) (*Lock, error) {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	if err := lockFile(f); err != nil {
		f.Close()
		return nil, err
	}
	return &Lock{f: f}, nil
}

// AcquireNamedCreated is only for a recorded, newly created setup directory.
// It never creates parents or opens an appeared lock. Ordinary APIs are unchanged.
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
