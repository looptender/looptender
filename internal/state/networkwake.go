package state

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const NetworkWakeName = "network-wake.json"

type networkWakeRecord struct {
	Version    int       `json:"version"`
	SetAsideAt time.Time `json:"setAsideAt"`
}

func NetworkCheckSetAsideForWakes(dir string) bool {
	b, err := snapshot.ReadRecord(filepath.Join(dir, NetworkWakeName))
	var r networkWakeRecord
	return err == nil && json.Unmarshal(b, &r) == nil && r.Version == 1 && !r.SetAsideAt.IsZero()
}

func SetNetworkCheckAsideForWakes(dir string, at time.Time) error {
	b, err := json.Marshal(networkWakeRecord{Version: 1, SetAsideAt: at})
	if err != nil {
		return err
	}
	return saveAllowance(dir, NetworkWakeName, b)
}

func BelieveNetworkCheckForWakes(dir string) error {
	if err := snapshot.Remove(filepath.Join(dir, NetworkWakeName)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
