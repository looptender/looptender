package reply

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
)

const (
	maxFileBytes = 1 << 20
	settlingRoom = 4 << 10
)

func Append(f File, r Reply) (File, error) {
	f.Replies = append(f.Replies, r)
	b, err := json.Marshal(f)
	if err != nil {
		return File{}, err
	}
	if len(f.Replies) > maxRecords || len(b) > maxFileBytes-settlingRoom {
		return File{}, ErrRecordFull
	}
	return f, nil
}

func Load(dir string) (File, error) {
	b, err := snapshot.ReadRecord(filepath.Join(dir, FileName))
	if errors.Is(err, os.ErrNotExist) {
		return File{Version: Version}, nil
	}
	var f File
	if err != nil || len(b) > maxFileBytes || json.Unmarshal(b, &f) != nil || !f.Valid() {
		return File{}, ErrUnreadable
	}
	return f, nil
}

func Signature(dir string) string {
	info, err := snapshot.LstatRecord(filepath.Join(dir, FileName))
	if err != nil {
		return ""
	}
	return fmt.Sprintf("|replies:%d:%d", info.ModTime().UnixNano(), info.Size())
}

func Update(dir string, fn func(*File) (bool, error)) (File, error) {
	l, err := lock.AcquireNamed(dir, lock.Control)
	if err != nil {
		return File{}, err
	}
	defer l.Release()
	f, err := Load(dir)
	if err != nil {
		return File{}, err
	}
	changed, err := fn(&f)
	if err != nil || !changed {
		return f, err
	}
	return f, save(dir, f)
}

func save(dir string, f File) error {
	f.Version = Version
	if f.Replies == nil {
		f.Replies = []Reply{}
	}
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+FileName+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err = snapshot.Write(tmp, append(b, '\n')); err == nil {
		err = snapshot.Sync(tmp)
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return snapshot.Replace(tmp.Name(), filepath.Join(dir, FileName))
}
