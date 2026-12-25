package snapshot

import (
	"errors"
	"os"
	"path/filepath"
)

func Missing(path string, err error) bool {
	for errors.Is(err, os.ErrNotExist) {
		parent := filepath.Dir(path)
		if parent == path {
			return false
		}
		var info os.FileInfo
		if info, err = os.Stat(parent); err == nil {
			return info.IsDir()
		}
		path = parent
	}
	return false
}
