package control

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const (
	WaitFileName        = "wait.json"
	OwnQuestionFileName = "own-question.json"
)

const selfHoldLimit = 64 << 10

type SelfHold struct {
	Version     int        `json:"version"`
	Thread      string     `json:"thread,omitempty"`
	Generation  uint64     `json:"generation,omitempty"`
	Caller      string     `json:"caller"`
	SetAt       time.Time  `json:"setAt"`
	Note        string     `json:"note,omitempty"`
	Before      File       `json:"before"`
	After       File       `json:"after"`
	Until       string     `json:"until,omitempty"`
	UntilTime   *time.Time `json:"untilTime,omitempty"`
	ExpiresAt   *time.Time `json:"expiresAt,omitempty"`
	WithdrawnAt *time.Time `json:"withdrawnAt,omitempty"`
	Withdrawn   string     `json:"withdrawn,omitempty"`
}

var ErrSelfHoldChanged = errors.New("the control record changed after the hold was set")

func LoadSelfHold(stateDir, name string) (*SelfHold, error) {
	reader, err := snapshot.OpenRecord(filepath.Join(stateDir, name))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	b, err := io.ReadAll(io.LimitReader(reader, selfHoldLimit+1))
	var h SelfHold
	if err != nil || len(b) > selfHoldLimit || json.Unmarshal(b, &h) != nil || h.Version != 1 || h.SetAt.IsZero() || h.After.UpdatedAt.IsZero() {
		return nil, errors.New(name + " could not be read")
	}
	return &h, nil
}

func SaveSelfHold(stateDir, name string, h SelfHold) error {
	h.Version = 1
	b, err := json.MarshalIndent(h, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	if len(b) >= selfHoldLimit {
		return errors.New(name + " would be too large to read back")
	}
	return writeAtomic(filepath.Join(stateDir, name), append(b, '\n'), 0o600)
}

func RemoveSelfHold(stateDir, name string) error {
	err := snapshot.Remove(filepath.Join(stateDir, name))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (h SelfHold) Unchanged(cur File) bool {
	if !cur.UpdatedAt.Equal(h.After.UpdatedAt) {
		return false
	}
	a, err1 := json.Marshal(h.After)
	c, err2 := json.Marshal(cur)
	return err1 == nil && err2 == nil && bytes.Equal(a, c)
}

func (h SelfHold) Restore(f *File) error {
	if !h.Unchanged(*f) {
		return ErrSelfHoldChanged
	}
	owner, updated := f.Ownership, f.UpdatedAt
	*f = h.Before
	f.Ownership, f.UpdatedAt = owner, updated
	return nil
}
