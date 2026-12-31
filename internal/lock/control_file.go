package lock

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const (
	controlFile       = Control + ".lock"
	controlAsideInfix = ".not-a-file-"
	controlTries      = 200
	controlRetryDelay = time.Millisecond
)

var ErrControlNotAFile = fmt.Errorf("%s cannot be moved aside: %w", controlFile, snapshot.ErrNotRegular)

var renameControlAside = (*os.Root).Rename

func FailControlAsideForTest(err error) (restore func()) {
	if !testing.Testing() {
		panic("lock: FailControlAsideForTest called outside a test binary")
	}
	before := renameControlAside
	renameControlAside = func(*os.Root, string, string) error { return err }
	return func() { renameControlAside = before }
}

func AcquireControl(root *os.Root) (*Lock, error) {
	failed := func(err error) error {
		var at *fs.PathError
		if errors.As(err, &at) {
			err = at.Err
		}
		return &fs.PathError{Op: "open", Path: filepath.Join(root.Name(), controlFile), Err: err}
	}
	for range controlTries {
		at, err := root.Lstat(controlFile)
		flags := os.O_RDWR | controlOpenFlags
		switch {
		case errors.Is(err, fs.ErrNotExist):
			flags |= os.O_CREATE | os.O_EXCL
		case err != nil:
			return nil, failed(err)
		case !at.Mode().IsRegular():
			if err := setControlAside(root); err != nil {
				return nil, err
			}
			continue
		}
		f, err := root.OpenFile(controlFile, flags, 0o600)
		if err != nil {
			if errors.Is(err, fs.ErrExist) || errors.Is(err, fs.ErrNotExist) || controlIsNotAFile(root) {
				time.Sleep(controlRetryDelay)
				continue
			}
			return nil, failed(err)
		}
		if !controlIs(root, f) {
			f.Close()
			time.Sleep(controlRetryDelay)
			continue
		}
		err = lockFile(f)
		if current := controlIs(root, f); err == nil && current {
			return &Lock{f: f}, nil
		} else if err != nil && current {
			f.Close()
			return nil, err
		}
		f.Close()
		time.Sleep(controlRetryDelay)
	}
	return nil, failed(errors.New("it keeps being replaced"))
}

func (l *Lock) InPlace(stateDir string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.f != nil && isControlFile(l.f, func() (os.FileInfo, error) { return snapshot.Lstat(filepath.Join(stateDir, controlFile)) })
}

func (l *Lock) InPlaceIn(root *os.Root) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.f != nil && controlIs(root, l.f)
}

func ControlUsable(stateDir string) error {
	at, err := os.Lstat(filepath.Join(stateDir, controlFile))
	if err != nil || at.Mode().IsRegular() {
		return nil
	}
	l, err := acquireControlIn(stateDir)
	if errors.Is(err, ErrHeld) {
		return nil
	}
	if err != nil {
		return err
	}
	return l.Release()
}

func acquireControlIn(stateDir string) (*Lock, error) {
	root, err := os.OpenRoot(stateDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return AcquireControl(root)
}

func controlIsNotAFile(root *os.Root) bool {
	at, err := root.Lstat(controlFile)
	return err == nil && !at.Mode().IsRegular()
}

func controlIs(root *os.Root, f *os.File) bool {
	return isControlFile(f, func() (os.FileInfo, error) { return root.Lstat(controlFile) })
}

func isControlFile(f *os.File, inPlace func() (os.FileInfo, error)) bool {
	at, err := inPlace()
	if err != nil || !at.Mode().IsRegular() {
		return false
	}
	info, err := f.Stat()
	return err == nil && os.SameFile(at, info)
}

func setControlAside(root *os.Root) error {
	release, err := oneControlMover(root)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrControlNotAFile, err)
	}
	defer release()
	at, err := root.Lstat(controlFile)
	if errors.Is(err, fs.ErrNotExist) || err == nil && at.Mode().IsRegular() {
		return nil
	}
	if err != nil {
		return err
	}
	var suffix [4]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return err
	}
	aside := controlFile + controlAsideInfix + time.Now().UTC().Format("20060102T150405Z") + "-" + hex.EncodeToString(suffix[:])
	if err := renameControlAside(root, controlFile, aside); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w (%s): %w", ErrControlNotAFile, filepath.Join(root.Name(), controlFile), err)
	}
	return nil
}
