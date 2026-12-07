package control

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const SuccessionFileName = "continued-from.json"

const successionFileLimit = 8 << 10

type LoopRef struct {
	Loop       string    `json:"loop"`
	Config     string    `json:"config,omitempty"`
	StateDir   string    `json:"stateDir,omitempty"`
	Thread     string    `json:"thread,omitempty"`
	RegistryID string    `json:"registryId,omitempty"`
	At         time.Time `json:"at"`
}

type Succession struct {
	Version         int                 `json:"version"`
	From            LoopRef             `json:"from"`
	Source          string              `json:"source"`
	By              string              `json:"by"`
	DeclaredAt      time.Time           `json:"declaredAt"`
	FromOwner       string              `json:"fromOwner,omitempty"`
	FromGeneration  uint64              `json:"fromGeneration,omitempty"`
	FromHeld        bool                `json:"fromHeld,omitempty"`
	FromControlAt   time.Time           `json:"fromControlAt"`
	FromIncidentSeq uint64              `json:"fromIncidentSeq,omitempty"`
	ArchivedAt      *time.Time          `json:"archivedAt,omitempty"`
	CancelledAt     *time.Time          `json:"cancelledAt,omitempty"`
	Cancelled       string              `json:"cancelled,omitempty"`
	Waiting         string              `json:"waiting,omitempty"`
	Override        *SuccessionOverride `json:"override,omitempty"`
}

var ErrSuccessionUnreadable = errors.New("continued-from.json could not be read")

func LoadSuccession(stateDir string) (*Succession, error) {
	reader, err := snapshot.OpenRecord(filepath.Join(stateDir, SuccessionFileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, ErrSuccessionUnreadable
	}
	defer reader.Close()
	b, err := io.ReadAll(io.LimitReader(reader, successionFileLimit+1))
	var s Succession
	if err != nil || len(b) > successionFileLimit || json.Unmarshal(b, &s) != nil || s.Version != 1 || s.From.Loop == "" || s.From.StateDir == "" || s.DeclaredAt.IsZero() {
		return nil, ErrSuccessionUnreadable
	}
	return &s, nil
}

func SaveSuccession(stateDir string, s Succession) error {
	s.Version = 1
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	return writeAtomic(filepath.Join(stateDir, SuccessionFileName), append(b, '\n'), 0o600)
}

const SucceededByFileName = "succeeded-by.json"

type SucceededBy struct {
	Version    int       `json:"version"`
	StateDir   string    `json:"stateDir"`
	Loop       string    `json:"loop"`
	DeclaredAt time.Time `json:"declaredAt"`
}

func SaveSucceededBy(stateDir string, m SucceededBy) error {
	m.Version = 1
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	return writeAtomic(filepath.Join(stateDir, SucceededByFileName), append(b, '\n'), 0o600)
}

func LoadSucceededBy(stateDir string) *SucceededBy {
	reader, err := snapshot.OpenRecord(filepath.Join(stateDir, SucceededByFileName))
	if err != nil {
		return nil
	}
	defer reader.Close()
	b, err := io.ReadAll(io.LimitReader(reader, successionFileLimit+1))
	var m SucceededBy
	if err != nil || len(b) > successionFileLimit || json.Unmarshal(b, &m) != nil || m.Version != 1 || m.StateDir == "" {
		return nil
	}
	return &m
}
