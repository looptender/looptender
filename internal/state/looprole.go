package state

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

const LoopRoleName = "loop-role.json"

const (
	RoleCoordinator = "coordinator"
	RoleTask        = "task"
)

var ErrLoopRole = errors.New("loop role record unavailable")

type LoopRole struct {
	Version int       `json:"version"`
	Role    string    `json:"role"`
	Project string    `json:"project,omitempty"`
	Number  int       `json:"number,omitempty"`
	At      time.Time `json:"at"`
}

func validLoopRole(r LoopRole) bool {
	if r.Role != RoleCoordinator && r.Role != RoleTask {
		return false
	}
	if r.Project != CleanDisplayName(r.Project) || r.Number < 0 || r.Number > 999 {
		return false
	}
	return (r.Project == "") == (r.Number == 0)
}

func SaveLoopRole(dir string, r LoopRole, now time.Time) error {
	r.Version, r.At = 1, now.UTC()
	if !validLoopRole(r) {
		return ErrLoopRole
	}
	b, err := json.Marshal(r)
	if err != nil {
		return ErrLoopRole
	}
	return saveAllowance(dir, LoopRoleName, b)
}

func LoadLoopRole(dir string) (*LoopRole, error) {
	path := filepath.Join(dir, LoopRoleName)
	if info, err := snapshot.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil || !info.Mode().IsRegular() || info.Size() > maxThreadTitleBytes {
		return nil, ErrLoopRole
	}
	b, err := snapshot.ReadFile(path)
	if err != nil || len(b) > maxThreadTitleBytes {
		return nil, ErrLoopRole
	}
	var r LoopRole
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&r) != nil || d.Decode(new(any)) != io.EOF || r.Version != 1 || r.At.IsZero() || !validLoopRole(r) {
		return nil, ErrLoopRole
	}
	return &r, nil
}
