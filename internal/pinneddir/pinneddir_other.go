//go:build !unix

package pinneddir

import (
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/looptender/looptender/internal/snapshot"
)

const ChecksCheckouts = false

type Dir struct{ root *os.Root }

func plainDir(info os.FileInfo) bool {
	return info.IsDir() && info.Mode()&(os.ModeSymlink|os.ModeIrregular|os.ModeDevice) == 0
}

func Open(path string, create bool) (*Dir, error) {
	parts, err := components(path)
	if err != nil {
		return nil, err
	}
	clean := filepath.Clean(path)
	walk := filepath.VolumeName(clean) + string(filepath.Separator)
	for i, c := range parts {
		walk = filepath.Join(walk, c)
		info, err := os.Lstat(walk)
		if errors.Is(err, os.ErrNotExist) && create && i == len(parts)-1 {
			if err := os.Mkdir(walk, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
				return nil, ErrUnavailable
			}
			info, err = os.Lstat(walk)
		}
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNotExist
		}
		if err != nil || !plainDir(info) {
			return nil, ErrUnavailable
		}
	}
	real, err := filepath.EvalSymlinks(clean)
	if err != nil || real != clean {
		return nil, ErrUnavailable
	}
	before, err := snapshot.Lstat(clean)
	if err != nil || !plainDir(before) {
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

func (d *Dir) OpenLock(name string) (*os.File, error) {
	if !validName(name) {
		return nil, ErrUnavailable
	}
	before, err := d.root.Lstat(name)
	if err == nil && !before.Mode().IsRegular() {
		return nil, ErrUnavailable
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, ErrUnavailable
	}
	f, err := d.root.OpenFile(name, os.O_RDWR|os.O_CREATE, 0o600)
	for tries := 0; errors.Is(err, os.ErrNotExist) && tries < 20; tries++ {
		f, err = d.root.OpenFile(name, os.O_RDWR|os.O_CREATE, 0o600)
	}
	if err != nil {
		return nil, ErrUnavailable
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || (before != nil && !os.SameFile(before, info)) {
		f.Close()
		return nil, ErrUnavailable
	}
	return f, nil
}

func (d *Dir) Remove(name string) error {
	if !validName(name) {
		return ErrUnavailable
	}
	info, err := d.root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return ErrUnavailable
	}
	if err := d.root.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
		return ErrUnavailable
	}
	return nil
}

func (d *Dir) InsideCheckout() (bool, error) { return false, ErrUnavailable }
