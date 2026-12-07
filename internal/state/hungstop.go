package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const HungStopFileName = "hung-stop.json"

const (
	hungStopVersion  = 1
	maxHungStopBytes = 4 << 10
)

type HungStopRecord struct {
	Version int       `json:"version"`
	Turn    string    `json:"turn"`
	At      time.Time `json:"at"`
}

func LoadHungStop(stateDir string) (*HungStopRecord, error) {
	r, err := snapshot.OpenRecord(filepath.Join(stateDir, HungStopFileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(r, maxHungStopBytes+1))
	r.Close()
	if err != nil {
		return nil, err
	}
	if len(b) > maxHungStopBytes {
		return nil, fmt.Errorf("%s: too large", HungStopFileName)
	}
	var h HungStopRecord
	if err := json.Unmarshal(b, &h); err != nil {
		return nil, fmt.Errorf("%s: not readable", HungStopFileName)
	}
	if h.Version != hungStopVersion || h.Turn == "" {
		return nil, fmt.Errorf("%s: not this build's record", HungStopFileName)
	}
	return &h, nil
}

func SaveHungStop(stateDir, turn string, at time.Time) error {
	b, err := json.Marshal(HungStopRecord{Version: hungStopVersion, Turn: turn, At: at.UTC()})
	if err != nil {
		return err
	}
	path := filepath.Join(stateDir, HungStopFileName)
	tmp, err := os.CreateTemp(stateDir, "."+HungStopFileName+"-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		os.Remove(name)
		return err
	}
	return nil
}
