package state

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const LaneSlotsName = "lane-slots.json"

const LaneSlotsVersion = 1

var ErrLaneSlots = errors.New("the record of the last free lane slots notice is unreadable or not this build's; it is left as it is and no notice is sent")

type LaneSlotsNotice struct {
	Version int       `json:"version"`
	Lanes   string    `json:"lanes"`
	At      time.Time `json:"at"`
}

func LoadLaneSlotsNotice(dir string) (*LaneSlotsNotice, error) {
	b, err := snapshot.ReadRecord(filepath.Join(dir, LaneSlotsName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	var n LaneSlotsNotice
	if err != nil || len(b) > 4<<10 || json.Unmarshal(b, &n) != nil || n.Version != LaneSlotsVersion || n.Lanes == "" || n.At.IsZero() {
		return nil, ErrLaneSlots
	}
	return &n, nil
}

func SaveLaneSlotsNotice(dir, lanes string, at time.Time) error {
	b, err := json.Marshal(LaneSlotsNotice{Version: LaneSlotsVersion, Lanes: lanes, At: at.UTC()})
	if err != nil {
		return err
	}
	return saveAllowance(dir, LaneSlotsName, b)
}
