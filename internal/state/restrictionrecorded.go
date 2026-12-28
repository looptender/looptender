package state

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const RestrictionRecordedName = "restriction-recorded.json"

type RestrictionRecorded struct {
	Version int       `json:"version"`
	Target  string    `json:"target"`
	Turn    string    `json:"turn,omitempty"`
	At      time.Time `json:"at"`
}

func (r *RestrictionRecorded) SameTurn(target, turn string, lastSendAt time.Time) bool {
	switch {
	case r == nil || r.Target != target:
		return false
	case r.Turn != "" && turn != "":
		return r.Turn == turn
	}
	return lastSendAt.Before(r.At)
}

func LoadRestrictionRecorded(dir string) *RestrictionRecorded {
	b, err := snapshot.ReadRecord(filepath.Join(dir, RestrictionRecordedName))
	var r RestrictionRecorded
	if err != nil || json.Unmarshal(b, &r) != nil || r.Version != 1 || r.Target == "" || r.At.IsZero() {
		return nil
	}
	return &r
}

func SaveRestrictionRecorded(dir string, r *RestrictionRecorded) error {
	if r == nil {
		if err := snapshot.Remove(filepath.Join(dir, RestrictionRecordedName)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	r.Version, r.At = 1, r.At.UTC()
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return saveAllowance(dir, RestrictionRecordedName, b)
}
