package config

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	snapfile "github.com/looptender/looptender/internal/snapshot"
)

const TimingReserveChangesName = "timing-reserve-changes.json"

const TimingReserveHistoryLimit = 20

type TimingReserveChange struct {
	From   float64   `json:"from"`
	To     float64   `json:"to"`
	By     string    `json:"by"`
	Caller string    `json:"caller"`
	Via    string    `json:"via"`
	At     time.Time `json:"at"`
}

type TimingReserveChanges struct {
	Version int                   `json:"version"`
	Changes []TimingReserveChange `json:"changes"`
}

var ErrTimingReserveChangesUnreadable = errors.New(TimingReserveChangesName + " could not be read")

func LoadTimingReserveChanges(stateDir string) (TimingReserveChanges, error) {
	f, err := snapfile.OpenRegular(filepath.Join(stateDir, TimingReserveChangesName))
	if errors.Is(err, os.ErrNotExist) {
		return TimingReserveChanges{Version: 1}, nil
	}
	if err != nil {
		return TimingReserveChanges{}, ErrTimingReserveChangesUnreadable
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, timingSwitchLimit+1))
	var r TimingReserveChanges
	if err != nil || len(b) > timingSwitchLimit || json.Unmarshal(b, &r) != nil || r.Version != 1 || len(r.Changes) > TimingReserveHistoryLimit {
		return TimingReserveChanges{}, ErrTimingReserveChangesUnreadable
	}
	return r, nil
}

func RecordTimingReserveChange(stateDir string, from, to float64, who TimingChanger, at time.Time) error {
	if !who.valid() || at.IsZero() || ValidTimingReserve(from) != nil || ValidTimingReserve(to) != nil {
		return errors.New("a timing reserve change needs valid shares, who made it, how and when")
	}
	r, err := LoadTimingReserveChanges(stateDir)
	if err != nil {
		r = TimingReserveChanges{Version: 1}
	}
	r.Changes = append(r.Changes, TimingReserveChange{From: from, To: to, By: who.By, Caller: who.Caller, Via: who.Via, At: at.UTC()})
	if n := len(r.Changes); n > TimingReserveHistoryLimit {
		r.Changes = append([]TimingReserveChange(nil), r.Changes[n-TimingReserveHistoryLimit:]...)
	}
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(stateDir, TimingReserveChangesName), append(b, '\n'))
}
