package turncheck

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

const (
	StatusOK         = "ok"
	StatusUnrecorded = "unrecorded_commitment"
)

var maxEntriesChecked = 50000

var (
	errStopWalk  = errors.New("stop walk")
	ErrWalkLimit = errors.New("the memory directory has too many entries to check")
)

type Result struct {
	Status       string   `json:"status"`
	Phrases      []string `json:"phrases"`
	CheckedPaths []string `json:"checkedPaths"`
	ChangedPath  string   `json:"changedPath,omitempty"`
}

func Check(text string, turnStart time.Time, memoryPaths []string) (Result, error) {
	r := Result{Status: StatusOK, Phrases: Commitments(text), CheckedPaths: memoryPaths}
	if r.Phrases == nil {
		r.Phrases = []string{}
	}
	if r.CheckedPaths == nil {
		r.CheckedPaths = []string{}
	}
	if len(r.Phrases) == 0 {
		return r, nil
	}
	changed, err := ChangedSince(memoryPaths, turnStart)
	if err != nil {
		return r, err
	}
	if changed != "" {
		r.ChangedPath = changed
		return r, nil
	}
	r.Status = StatusUnrecorded
	return r, nil
}

func ChangedSince(paths []string, since time.Time) (string, error) {
	seen := 0
	for _, root := range paths {
		info, err := os.Lstat(root)
		if err != nil {
			continue
		}
		if !info.IsDir() {
			if !info.ModTime().Before(since) {
				return root, nil
			}
			continue
		}
		changed := ""
		limited := false
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			seen++
			if seen > maxEntriesChecked {
				limited = true
				return errStopWalk
			}
			fi, err := d.Info()
			if err != nil {
				return nil
			}
			if !fi.ModTime().Before(since) {
				changed = p
				return errStopWalk
			}
			return nil
		})
		if changed != "" {
			return changed, nil
		}
		if limited {
			return "", ErrWalkLimit
		}
	}
	return "", nil
}
