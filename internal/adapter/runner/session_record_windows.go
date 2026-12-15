//go:build windows

package runner

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/looptender/looptender/internal/snapshot"
)

func readRecordPinned(root string, below []string, name string, limit int64) ([]byte, bool, error) {
	dir := root
	for _, part := range below {
		dir = filepath.Join(dir, part)
		info, err := os.Lstat(dir)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, false, nil
		}
		if err != nil || !info.IsDir() || info.Mode()&fs.ModeSymlink != 0 {
			return nil, false, errors.New("not a plain folder")
		}
	}
	p := filepath.Join(dir, name)
	info, err := snapshot.LstatRecord(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, false, errors.New("not a bounded regular file")
	}
	f, err := snapshot.OpenRecord(p)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(b)) > limit {
		return nil, false, errors.New("over its limit")
	}
	return b, true, nil
}
