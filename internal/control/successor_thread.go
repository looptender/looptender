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

// SuccessorThreadFileName is a loop's declaration of the BB thread its work
// was handed to: successor-thread.json in the loop's state directory. It says
// where the work went and nothing more: it moves, resumes, archives and
// creates nothing, and grants the named thread no authority over the loop.
// Like continued-from.json it is a file of its own, so a build from before it
// neither reads nor rewrites it, and no other record's format changes.
const SuccessorThreadFileName = "successor-thread.json"

const successorThreadFileLimit = 4 << 10

// successorThreadID is a BB thread ID, as BB_THREAD_ID and BB loops use.
var successorThreadID = regexp.MustCompile(`^thr_[A-Za-z0-9_-]{1,128}$`)

// SuccessorThread is the declaration. By is "person", or the BB thread that
// declared it.
type SuccessorThread struct {
	Version    int       `json:"version"`
	Thread     string    `json:"thread"`
	By         string    `json:"by"`
	DeclaredAt time.Time `json:"declaredAt"`
}

// ErrSuccessorThreadUnreadable is a declaration that exists and cannot be read.
var ErrSuccessorThreadUnreadable = errors.New("successor-thread.json could not be read")

// LoadSuccessorThread reads the declaration: nil with no error when there is none.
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

// SaveSuccessorThread replaces the declaration.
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

// ClearSuccessorThread removes the declaration; none is not an error.
func ClearSuccessorThread(stateDir string) error {
	err := os.Remove(filepath.Join(stateDir, SuccessorThreadFileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
