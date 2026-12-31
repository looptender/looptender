//go:build unix

package control

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
	"time"

	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
)

func UpdateHoldIn(root *os.Root, maxBytes int64, validate func([]byte) error, fn func(*File) error) (File, error) {
	return whileLockIsReplaced(func() (File, error) { return updateHoldOnce(root, maxBytes, validate, fn) })
}

func updateHoldOnce(root *os.Root, maxBytes int64, validate func([]byte) error, fn func(*File) error) (File, error) {
	l, err := lock.AcquireControl(root)
	if err != nil {
		return File{}, err
	}
	defer l.Release()
	var f File
	raw, err := readIn(root, FileName, maxBytes)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return File{}, err
	default:
		if validate != nil {
			if err := validate(raw); err != nil {
				return File{}, err
			}
		}
		if err := decodeLegacyControl(raw, &f); err != nil {
			return File{}, fmt.Errorf("%s: %w", FileName, err)
		}
	}
	before := f
	if err := fn(&f); err != nil {
		return f, err
	}
	if !before.Supervising() && f.Supervising() {
		return before, errors.New("only a hold can be saved this way")
	}
	now := time.Now().UTC()
	if spans := before.nextProgressHolds(now, func(through time.Time) []progressHold {
		raw, err := readIn(root, progressHoldsName, maxProgressHoldBytes)
		if err != nil {
			return nil
		}
		return parseProgressHolds(raw, through)
	}); spans != nil {
		_ = writeIn(root, progressHoldsName, spans, nil)
	}
	f, raw, err = encodeControl(f, now)
	if err != nil {
		return f, err
	}
	inPlace := func() error {
		if !l.InPlaceIn(root) {
			return errLockReplaced
		}
		return nil
	}
	if err := writeIn(root, FileName, raw, inPlace); err != nil {
		return f, err
	}
	return f, inPlace()
}

func readIn(root *os.Root, name string, maxBytes int64) ([]byte, error) {
	at, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if at.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%s must not be a symlink; use the original state directory", name)
	}
	if !at.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", name)
	}
	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(at, info) {
		return nil, fmt.Errorf("%s changed while it was opened", name)
	}
	if maxBytes <= 0 {
		return io.ReadAll(file)
	}
	raw, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err == nil && int64(len(raw)) > maxBytes {
		err = fmt.Errorf("%s is too large", name)
	}
	return raw, err
}

func writeIn(root *os.Root, name string, data []byte, when func() error) error {
	var suffix [8]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return err
	}
	staged := "." + name + "-" + hex.EncodeToString(suffix[:])
	file, err := root.OpenFile(staged, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer root.Remove(staged)
	err = snapshot.Write(file, data)
	if err == nil {
		err = file.Chmod(0o600)
	}
	if err == nil {
		err = snapshot.Sync(file)
	}
	if closed := file.Close(); err == nil {
		err = closed
	}
	if err != nil {
		return err
	}
	if when != nil {
		if err := when(); err != nil {
			return err
		}
	}
	return root.Rename(staged, name)
}

func parseProgressHolds(raw []byte, through time.Time) []progressHold {
	var spans []progressHold
	if json.Unmarshal(raw, &spans) != nil {
		return nil
	}
	return usableProgressHolds(spans, through)
}
