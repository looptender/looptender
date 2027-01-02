package notes

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
)

const (
	ProgressFile     = ".looptender/note-progress.json"
	maxProgressBytes = 16 << 10
)

var ErrProgressInvalid = errors.New("the progress file is not a regular file of the expected shape")

type progressRecord struct {
	Version int   `json:"version"`
	Done    []int `json:"done"`
}

func ReadProgress(projectDir string, steps int) ([]int, error) {
	path := filepath.Join(projectDir, filepath.FromSlash(ProgressFile))
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxProgressBytes {
		return nil, ErrProgressInvalid
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxProgressBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxProgressBytes {
		return nil, ErrProgressInvalid
	}
	var record progressRecord
	if err := json.Unmarshal(raw, &record); err != nil || record.Version != 1 {
		return nil, ErrProgressInvalid
	}
	seen := map[int]bool{}
	done := []int{}
	for _, number := range record.Done {
		if number < 1 || number > steps {
			return nil, ErrProgressInvalid
		}
		if !seen[number] {
			seen[number] = true
			done = append(done, number)
		}
	}
	sort.Ints(done)
	return done, nil
}
