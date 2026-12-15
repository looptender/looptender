//go:build !unix

package pinneddir

import (
	"errors"
	"io"
	"os"
	"path/filepath"
)

type Dir struct{ root *os.Root }

func Open(path string, create bool) (*Dir, error) {
	if _, err := components(path); err != nil {
		return nil, err
	}
	clean := filepath.Clean(path)
	if create {
		if err := os.MkdirAll(clean, 0o700); err != nil {
			return nil, ErrUnavailable
		}
	}
	real, err := filepath.EvalSymlinks(clean)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotExist
	}
	if err != nil || real != clean {
		return nil, ErrUnavailable
	}
	before, err := os.Lstat(clean)
	if err != nil || !before.IsDir() {
		return nil, ErrUnavailable
	}
	root, err := os.OpenRoot(clean)
	if err != nil {
		return nil, ErrUnavailable
	}
	if after, err := root.Stat("."); err != nil || !os.SameFile(before, after) {
		root.Close()
		return nil, ErrUnavailable
	}
	return &Dir{root: root}, nil
}

func (d *Dir) Close() error { return d.root.Close() }

func (d *Dir) ReadFile(name string, max int64) ([]byte, error) {
	if !validName(name) {
		return nil, ErrUnavailable
	}
	info, err := d.root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotExist
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > max {
		return nil, ErrUnavailable
	}
	f, err := d.root.Open(name)
	if err != nil {
		return nil, ErrUnavailable
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return nil, ErrUnavailable
	}
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil || int64(len(b)) > max {
		return nil, ErrUnavailable
	}
	return b, nil
}

func (d *Dir) WriteFile(name string, data []byte) error {
	if !validName(name) {
		return ErrUnavailable
	}
	if info, err := d.root.Lstat(name); err == nil && !info.Mode().IsRegular() {
		return ErrUnavailable
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return ErrUnavailable
	}
	tmp, err := tempName(name)
	if err != nil {
		return ErrUnavailable
	}
	f, err := d.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return ErrUnavailable
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = d.root.Rename(tmp, name)
	}
	if err != nil {
		_ = d.root.Remove(tmp)
		return ErrUnavailable
	}
	return nil
}
