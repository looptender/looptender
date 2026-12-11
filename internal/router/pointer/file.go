package pointer

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
)

var ErrFile = errors.New("the settings file or its directory cannot be trusted with a pointer")

func read(path string) (b []byte, mode os.FileMode, exists bool, err error) {
	dir, err := os.Stat(filepath.Dir(path))
	if err != nil || !dir.IsDir() || dir.Mode().Perm()&0o022 != 0 {
		return nil, 0, false, ErrFile
	}
	st, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, 0o600, false, nil
	}
	if err != nil || !st.Mode().IsRegular() {
		return nil, 0, false, ErrFile
	}
	b, err = os.ReadFile(path)
	if err != nil {
		return nil, 0, false, err
	}
	return b, st.Mode().Perm(), true, nil
}

func write(path string, b []byte, mode os.FileMode) error {
	return writeChecked(path, b, mode, nil)
}

func writeChecked(path string, b []byte, mode os.FileMode, unchanged func() bool) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".looptender-pointer-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, err = tmp.Write(b)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(name, mode)
	}
	if err == nil && unchanged != nil && !unchanged() {
		err = ErrChanged
	}
	if err == nil {
		err = os.Rename(name, path)
	}
	if err != nil {
		os.Remove(name)
	}
	return err
}

func createExclusive(path string, b []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".looptender-pointer-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	_, err = tmp.Write(b)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(name, mode)
	}
	if err == nil {
		if lerr := os.Link(name, path); lerr != nil {
			if os.IsExist(lerr) {
				return ErrChanged
			}
			return lerr
		}
	}
	return err
}

func PointFile(path string, p Pointer) (Record, error) {
	b, _, exists, err := read(path)
	if err != nil {
		return Record{}, err
	}
	out, rec, err := Point(b, p)
	if err != nil {
		return Record{}, err
	}
	if !exists {
		err = createExclusive(path, out, 0o600)
	} else {
		err = writeChecked(path, out, 0o600, func() bool {
			now, _, still, rerr := read(path)
			return rerr == nil && still && bytes.Equal(now, b)
		})
	}
	if err != nil {
		return Record{}, err
	}
	return rec, nil
}

func UnpointFile(path string, rec Record, clients *Clients, client string) (Record, error) {
	b, mode, exists, err := read(path)
	if err != nil {
		return rec, err
	}
	if !exists {
		return rec, ErrChanged
	}
	out, next, err := Unpoint(b, rec)
	if err != nil {
		return rec, err
	}
	if err := clients.Rotate(client); err != nil {
		return rec, err
	}
	if err := write(path, out, mode); err != nil {
		return rec, err
	}
	return next, nil
}

func RemoveFile(path string, rec Record, originalMode os.FileMode) error {
	b, mode, exists, err := read(path)
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}
	restored := digest(b) == rec.Written
	out, absent, err := Remove(b, rec)
	if err != nil {
		return err
	}
	if absent {
		return os.Remove(path)
	}
	if restored && originalMode != 0 {
		mode = originalMode
	}
	return write(path, out, mode)
}

func Mode(path string) os.FileMode {
	st, err := os.Lstat(path)
	if err != nil {
		return 0
	}
	return st.Mode().Perm()
}
