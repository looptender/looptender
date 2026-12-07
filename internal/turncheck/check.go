package turncheck

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

const (
	StatusOK          = "ok"
	StatusUnrecorded  = "unrecorded_commitment"
	maxEntriesChecked = 50000
)

var errStopWalk = errors.New("stop walk")

type Result struct {
	Status       string   `json:"status"`
	Phrases      []string `json:"phrases"`
	CheckedPaths []string `json:"checkedPaths"`
	ChangedPath  string   `json:"changedPath,omitempty"`
}

func Check(text string, turnStart time.Time, memoryPaths []string) Result {
	r := Result{Status: StatusOK, Phrases: Commitments(text), CheckedPaths: memoryPaths}
	if r.Phrases == nil {
		r.Phrases = []string{}
	}
	if r.CheckedPaths == nil {
		r.CheckedPaths = []string{}
	}
	if len(r.Phrases) == 0 {
		return r
	}
	if changed := ChangedSince(memoryPaths, turnStart); changed != "" {
		r.ChangedPath = changed
		return r
	}
	r.Status = StatusUnrecorded
	return r
}

func ChangedSince(paths []string, since time.Time) string {
	seen := 0
	for _, root := range paths {
		info, err := os.Lstat(root)
		if err != nil {
			continue
		}
		if !info.IsDir() {
			if !info.ModTime().Before(since) {
				return root
			}
			continue
		}
		changed := ""
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			seen++
			if seen > maxEntriesChecked {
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
			return changed
		}
	}
	return ""
}
