package snapshot

import (
	"errors"
	"fmt"
	"io"
	"os"
)

var (
	ErrNotRegular = errors.New("not a regular file; put a regular file back at this path")
	ErrTooLarge   = errors.New("too large to be read; put the right file back at this path")
)

const MaxRecordBytes = 64 << 20

func OpenRegular(path string) (*os.File, error) { return openRegularAfter(path, func() {}) }

func openRegularAfter(path string, looked func()) (*os.File, error) {
	if refusedBeforeOpening(path) {
		return nil, notRegular(path)
	}
	looked()
	f, err := openWithoutWaiting(path)
	if err != nil {
		if info, statErr := os.Stat(path); statErr == nil && !info.Mode().IsRegular() {
			return nil, notRegular(path)
		}
		return nil, err
	}
	return checkedRegular(f, path)
}

func OpenRegularFile(path string, flag int, perm os.FileMode) (*os.File, error) {
	if refusedBeforeOpening(path) {
		return nil, notRegular(path)
	}
	f, err := openFileWithoutWaiting(path, flag, perm)
	if err != nil {
		if info, statErr := os.Stat(path); statErr == nil && !info.Mode().IsRegular() {
			return nil, notRegular(path)
		}
		return nil, err
	}
	return checkedRegular(f, path)
}

func WriteRegular(path string, data []byte, perm os.FileMode) error {
	f, err := OpenRegularFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if closed := f.Close(); err == nil {
		err = closed
	}
	return err
}

func checkedRegular(f *os.File, path string) (*os.File, error) {
	info, err := f.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = notRegular(path)
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func notRegular(path string) error { return fmt.Errorf("%s: %w", path, ErrNotRegular) }

func ReadRegular(path string, limit int64) ([]byte, error) {
	f, err := OpenRegular(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ReadWithin(f, path, limit)
}

func ReadWithin(f *os.File, path string, limit int64) ([]byte, error) {
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	var raw []byte
	if info.Size() <= limit {
		raw, err = io.ReadAll(io.LimitReader(f, limit+1))
	}
	if err == nil && (info.Size() > limit || int64(len(raw)) > limit) {
		return nil, fmt.Errorf("%s: %w (over %d bytes)", path, ErrTooLarge, limit)
	}
	return raw, err
}
