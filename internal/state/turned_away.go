package state

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const TurnedAwayName = "turned-away.json"

type turnedAway struct {
	At time.Time `json:"at"`
}

func NoteTurnedAway(stateDir string, at time.Time) error {
	b, err := json.Marshal(turnedAway{At: at.UTC()})
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(stateDir, ".turned-away-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := snapshot.Write(tmp, append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return snapshot.Replace(name, filepath.Join(stateDir, TurnedAwayName))
}

func TurnedAwayAt(stateDir string) time.Time {
	b, err := snapshot.ReadFile(filepath.Join(stateDir, TurnedAwayName))
	if err != nil {
		return time.Time{}
	}
	var r turnedAway
	if json.Unmarshal(b, &r) != nil {
		return time.Time{}
	}
	return r.At
}
