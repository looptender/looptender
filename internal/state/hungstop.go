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

// HungStopFileName records the one stop of a hung turn the opt-in
// progress.stop_hung_turn made. It is its own record, not a field of
// state.json or sends.json: a build that does not know it neither reads nor
// rewrites it, so adding it changes no state format. It is saved before the
// stop is asked for, so a stop whose outcome was never recorded is not made
// again.
const HungStopFileName = "hung-stop.json"

const (
	hungStopVersion  = 1
	maxHungStopBytes = 4 << 10
)

// HungStopRecord names the turn that was stopped and when. Only the latest
// is kept: a turn is never stopped twice, and another turn has another ID.
type HungStopRecord struct {
	Version int       `json:"version"`
	Turn    string    `json:"turn"`
	At      time.Time `json:"at"`
}

// LoadHungStop reads the record; nil, nil when there is none. A record that
// cannot be read, is too large or has another version is an error, which a
// caller takes as a stop that may have been made.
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

// SaveHungStop replaces the record with one for turn, written whole to a
// temporary file and renamed over the old one.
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
