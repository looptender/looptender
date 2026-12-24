package control

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const SuccessorThreadFileName = "successor-thread.json"

const successorThreadFileLimit = 4 << 10

var successorThreadID = regexp.MustCompile(`^thr_[A-Za-z0-9_-]{1,128}$`)

type SuccessorThread struct {
	Version    int       `json:"version"`
	Thread     string    `json:"thread"`
	By         string    `json:"by"`
	DeclaredAt time.Time `json:"declaredAt"`
}

var ErrSuccessorThreadUnreadable = errors.New("successor-thread.json could not be read")

func LoadSuccessorThread(stateDir string) (*SuccessorThread, error) {
	reader, err := snapshot.OpenRecord(filepath.Join(stateDir, SuccessorThreadFileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, ErrSuccessorThreadUnreadable
	}
	defer reader.Close()
	b, err := io.ReadAll(io.LimitReader(reader, successorThreadFileLimit+1))
	var s SuccessorThread
	if err != nil || len(b) > successorThreadFileLimit || json.Unmarshal(b, &s) != nil || s.Version != 1 || !successorThreadID.MatchString(s.Thread) || s.By == "" || s.DeclaredAt.IsZero() {
		return nil, ErrSuccessorThreadUnreadable
	}
	return &s, nil
}

func SaveSuccessorThread(stateDir string, s SuccessorThread) error {
	if !successorThreadID.MatchString(s.Thread) {
		return errors.New("a successor thread must be a BB thread ID")
	}
	s.Version = 1
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	return writeAtomic(filepath.Join(stateDir, SuccessorThreadFileName), append(b, '\n'), 0o600)
}

func ClearSuccessorThread(stateDir string) error {
	err := snapshot.Remove(filepath.Join(stateDir, SuccessorThreadFileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
