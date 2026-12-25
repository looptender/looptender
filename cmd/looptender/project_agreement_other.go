//go:build !unix

package main

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
)

type agreementPathFolder struct {
	path  string
	base  string
	info  os.FileInfo
	limit int
}

func agreementPlainFolder(info os.FileInfo) bool {
	return info.IsDir() && info.Mode()&fs.ModeSymlink == 0 && info.Mode()&fs.ModeIrregular == 0
}

func agreementNoCheckoutIn(dir string) error {
	_, err := os.Lstat(filepath.Join(dir, ".git"))
	if err == nil {
		return errAgreementCheckout
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

func agreementWalk(path string, create bool) (os.FileInfo, error) {
	volume := filepath.VolumeName(path)
	return pinnedWalk(volume+string(filepath.Separator), path, create)
}

func pinnedWalk(base, path string, create bool) (os.FileInfo, error) {
	rel, err := pinnedRelative(base, path)
	if err != nil {
		return nil, err
	}
	dir := base
	info, err := snapshot.Stat(dir)
	if err != nil {
		return nil, err
	}
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if part == "" {
			continue
		}
		if err := agreementNoCheckoutIn(dir); err != nil {
			return nil, err
		}
		dir = filepath.Join(dir, part)
		info, err = snapshot.Lstat(dir)
		if errors.Is(err, fs.ErrNotExist) && create {
			if merr := os.Mkdir(dir, 0o700); merr != nil && !errors.Is(merr, fs.ErrExist) {
				return nil, merr
			}
			info, err = snapshot.Lstat(dir)
		}
		if err != nil {
			return nil, err
		}
		if !agreementPlainFolder(info) {
			return nil, errAgreementLinkedFolder
		}
	}
	if err := agreementNoCheckoutIn(dir); err != nil {
		return nil, err
	}
	return info, nil
}

func openAgreementFolder(path string, create bool) (agreementFolder, error) {
	return openPinnedFolder(filepath.VolumeName(path)+string(filepath.Separator), path, create, agreementReadLimit)
}

func openPinnedFolder(base, path string, create bool, limit int) (agreementFolder, error) {
	info, err := pinnedWalk(base, path, create)
	if err != nil {
		return nil, err
	}
	return &agreementPathFolder{path: path, base: base, info: info, limit: limit}, nil
}

func (f *agreementPathFolder) mkdir(name string) error {
	if err := f.same(); err != nil {
		return err
	}
	if err := os.Mkdir(filepath.Join(f.path, name), 0o700); err != nil {
		return err
	}
	return f.same()
}

func (f *agreementPathFolder) close() {}

func (f *agreementPathFolder) same() error {
	now, err := pinnedWalk(f.base, f.path, false)
	if err != nil {
		return err
	}
	if !os.SameFile(f.info, now) {
		return errors.New("the folder changed while it was in use")
	}
	return nil
}

func (f *agreementPathFolder) regular(name string) (os.FileInfo, error) {
	info, err := snapshot.Lstat(filepath.Join(f.path, name))
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errAgreementNotRegular
	}
	return info, nil
}

func (f *agreementPathFolder) usable(name string) error {
	if err := f.same(); err != nil {
		return err
	}
	if _, err := f.regular(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func (f *agreementPathFolder) read(name string) ([]byte, error) {
	if err := f.same(); err != nil {
		return nil, err
	}
	before, err := f.regular(name)
	if err != nil {
		return nil, err
	}
	file, err := os.Open(filepath.Join(f.path, name))
	if err != nil {
		return nil, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(before, opened) {
		return nil, errAgreementNotRegular
	}
	data, err := io.ReadAll(io.LimitReader(file, int64(f.limit)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > f.limit {
		return nil, errAgreementTooLarge
	}
	return data, f.same()
}

func (f *agreementPathFolder) temp(name string, data []byte) (string, error) {
	tmp := filepath.Join(f.path, "."+name+"-"+agreementTempSuffix())
	file, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	_, werr := file.Write(data)
	serr := file.Sync()
	cerr := file.Close()
	if err := errors.Join(werr, serr, cerr); err != nil {
		os.Remove(tmp)
		return "", err
	}
	if err := f.same(); err != nil {
		os.Remove(tmp)
		return "", err
	}
	return tmp, nil
}

func (f *agreementPathFolder) replace(name string, data []byte) error {
	if err := f.same(); err != nil {
		return err
	}
	if _, err := f.regular(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	tmp, err := f.temp(name, data)
	if err != nil {
		return err
	}
	if err := snapshot.ReplaceAtomic(tmp, filepath.Join(f.path, name)); err != nil {
		os.Remove(tmp)
		return err
	}
	return f.same()
}

func (f *agreementPathFolder) publish(name string, data []byte) (bool, error) {
	tmp, err := f.temp(name, data)
	if err != nil {
		return false, err
	}
	defer os.Remove(tmp)
	err = os.Link(tmp, filepath.Join(f.path, name))
	if errors.Is(err, fs.ErrExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, f.same()
}

func (f *agreementPathFolder) lock(name string) (func(), error) {
	if err := f.same(); err != nil {
		return nil, err
	}
	if _, err := f.regular(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	l, err := lock.AcquireNamed(f.path, strings.TrimSuffix(name, ".lock"))
	if errors.Is(err, lock.ErrHeld) {
		return nil, errAgreementBusy
	}
	if err != nil {
		return nil, err
	}
	return func() { _ = l.Release() }, nil
}
