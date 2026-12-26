package owneronly

import (
	"os"
	"time"
)

const (
	removeTries = 40
	removePause = 50 * time.Millisecond
)

func Folder(pattern string) (string, error) {
	dir, err := os.MkdirTemp("", pattern)
	if err != nil {
		return "", err
	}
	if err := restrict(dir); err != nil {
		Remove(dir)
		return "", err
	}
	return dir, nil
}

func Remove(dir string) {
	for try := 0; os.RemoveAll(dir) != nil && try < removeTries; try++ {
		time.Sleep(removePause)
	}
}
