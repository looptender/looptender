package state

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"time"

	"github.com/looptender/looptender/internal/pinneddir"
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
	d, err := pinneddir.Open(dir, true)
	if err != nil {
		return ErrLoopRole
	}
	defer d.Close()
	if d.WriteFile(LoopRoleName, b) != nil {
		return ErrLoopRole
	}
	return nil
}

func LoadLoopRole(dir string) (*LoopRole, error) {
	d, err := pinneddir.Open(dir, false)
	if errors.Is(err, pinneddir.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, ErrLoopRole
	}
	defer d.Close()
	b, err := d.ReadFile(LoopRoleName, maxThreadTitleBytes)
	if errors.Is(err, pinneddir.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, ErrLoopRole
	}
	var r LoopRole
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if dec.Decode(&r) != nil || dec.Decode(new(any)) != io.EOF || r.Version != 1 || r.At.IsZero() || !validLoopRole(r) {
		return nil, ErrLoopRole
	}
	return &r, nil
}
