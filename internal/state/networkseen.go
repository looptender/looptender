package state

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const NetworkSeenName = "network-seen.json"

type networkSeenRecord struct {
	Version int       `json:"version"`
	DownAt  time.Time `json:"downAt"`
}

func NetworkSeenDownAt(dir string) time.Time {
	b, err := snapshot.ReadRecord(filepath.Join(dir, NetworkSeenName))
	var r networkSeenRecord
	if err != nil || json.Unmarshal(b, &r) != nil || r.Version != 1 {
		return time.Time{}
	}
	return r.DownAt
}

func NoteNetworkSeenDown(dir string, at time.Time) error {
	b, err := json.Marshal(networkSeenRecord{Version: 1, DownAt: at.UTC()})
	if err != nil {
		return err
	}
	return saveAllowance(dir, NetworkSeenName, b)
}

func ForgetNetworkSeenDown(dir string) error {
	if err := snapshot.Remove(filepath.Join(dir, NetworkSeenName)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
