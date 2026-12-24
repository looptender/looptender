package config

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/looptender/looptender/internal/lock"
	records "github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/userdir"
)

const ClaudeVersionsFileName = "claude-versions.json"

const ClaudeCheckRevision = 1

const (
	claudeVersionsLimit = 1 << 20
	claudeVersionsLock  = "claude-versions"
	claudeVersionsWait  = 10 * time.Second
)

var ClaudeVersionsPath = func() (string, error) { return userdir.Config(ClaudeVersionsFileName) }

var (
	ErrClaudeVersionsUnreadable = errors.New(ClaudeVersionsFileName + " could not be read")
	ErrLaterCheckFailed         = errors.New("a later check of the same program failed")
)

var (
	claudeVersionForm = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)
	sha256Form        = regexp.MustCompile(`^[0-9a-f]{64}$`)
	claudeCaseForm    = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
)

type ClaudeVersion struct {
	Version    string    `json:"claudeVersion"`
	SHA256     string    `json:"sha256"`
	At         time.Time `json:"checkedAt"`
	Looptender string    `json:"looptenderVersion"`
	Revision   int       `json:"checkRevision"`
	Passed     bool      `json:"passed"`
	FailedCase string    `json:"failedCase,omitempty"`
}

type ClaudeVersions struct {
	Version  int             `json:"version"`
	Programs []ClaudeVersion `json:"programs"`
}

func (v ClaudeVersion) valid() bool {
	return claudeVersionForm.MatchString(v.Version) && sha256Form.MatchString(v.SHA256) && !v.At.IsZero() && v.Revision > 0 &&
		(v.Passed && v.FailedCase == "" || !v.Passed && claudeCaseForm.MatchString(v.FailedCase))
}

func (v ClaudeVersion) Counts() bool { return v.Passed && v.Revision == ClaudeCheckRevision }

func (v ClaudeVersions) Find(sha string) (ClaudeVersion, bool) {
	for _, p := range v.Programs {
		if p.SHA256 == sha {
			return p, true
		}
	}
	return ClaudeVersion{}, false
}

func (v ClaudeVersions) valid() bool {
	seen := map[string]bool{}
	for _, p := range v.Programs {
		if !p.valid() || seen[p.SHA256] {
			return false
		}
		seen[p.SHA256] = true
	}
	return v.Version == 1
}

func LoadClaudeVersions(path string) (ClaudeVersions, error) {
	info, err := records.LstatRecord(path)
	if errors.Is(err, os.ErrNotExist) {
		return ClaudeVersions{Version: 1}, nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return ClaudeVersions{}, ErrClaudeVersionsUnreadable
	}
	f, err := records.OpenRecord(path)
	if err != nil {
		return ClaudeVersions{}, ErrClaudeVersionsUnreadable
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, claudeVersionsLimit+1))
	var v ClaudeVersions
	if err != nil || len(b) > claudeVersionsLimit || json.Unmarshal(b, &v) != nil || !v.valid() {
		return ClaudeVersions{}, ErrClaudeVersionsUnreadable
	}
	return v, nil
}

func RecordClaudeVersion(path string, checked ClaudeVersion) error {
	if !checked.valid() {
		return errors.New("the check's result is incomplete")
	}
	return changeClaudeVersions(path, func(v *ClaudeVersions) error {
		kept := v.Programs[:0:0]
		for _, p := range v.Programs {
			if p.SHA256 != checked.SHA256 {
				kept = append(kept, p)
			} else if checked.Passed && !p.Passed && p.At.After(checked.At) {
				return ErrLaterCheckFailed
			}
		}
		v.Programs = append(kept, checked)
		return nil
	})
}

func RemoveClaudeVersion(path, version string) (removed, failures int, err error) {
	err = changeClaudeVersions(path, func(v *ClaudeVersions) error {
		kept := v.Programs[:0:0]
		for _, p := range v.Programs {
			switch {
			case p.Version != version:
			case p.Passed:
				removed++
				continue
			default:
				failures++
			}
			kept = append(kept, p)
		}
		v.Programs = kept
		return nil
	})
	return removed, failures, err
}

func changeClaudeVersions(path string, change func(*ClaudeVersions) error) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	var guard *lock.Lock
	var err error
	for until := time.Now().Add(claudeVersionsWait); ; time.Sleep(20 * time.Millisecond) {
		if guard, err = lock.AcquireNamed(filepath.Dir(path), claudeVersionsLock); !errors.Is(err, lock.ErrHeld) || time.Now().After(until) {
			break
		}
	}
	if err != nil {
		return err
	}
	defer guard.Release()
	v, err := LoadClaudeVersions(path)
	if err != nil {
		return err
	}
	if err := change(&v); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if len(b) >= claudeVersionsLimit {
		return errors.New(ClaudeVersionsFileName + " is full")
	}
	return records.WriteFileAtomic(path, append(b, '\n'), 0o600, true)
}
