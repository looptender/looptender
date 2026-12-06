package config

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"
)

// A loop's timing reserve lives in its configuration file, which keeps no
// history. Each change made through looptender timing set or the panel is
// also recorded in a small file of its own in the loop's state directory,
// timing-reserve-changes.json: from what share to what, who (a kind of
// caller), how and when. A build from before it neither reads nor writes it,
// and no other record's format changes; the timeline journal is untouched.
// A hand edit of the configuration file is not recorded.
const TimingReserveChangesName = "timing-reserve-changes.json"

// TimingReserveHistoryLimit is how many changes the file keeps, newest last.
const TimingReserveHistoryLimit = 20

// TimingReserveChange is one recorded change of a loop's reserve.
type TimingReserveChange struct {
	From   float64   `json:"from"`
	To     float64   `json:"to"`
	By     string    `json:"by"`
	Caller string    `json:"caller"`
	Via    string    `json:"via"`
	At     time.Time `json:"at"`
}

// TimingReserveChanges is the file.
type TimingReserveChanges struct {
	Version int                   `json:"version"`
	Changes []TimingReserveChange `json:"changes"`
}

// ErrTimingReserveChangesUnreadable is a record that exists and cannot be read.
var ErrTimingReserveChangesUnreadable = errors.New(TimingReserveChangesName + " could not be read")

// LoadTimingReserveChanges reads the loop's record. No file is no changes.
func LoadTimingReserveChanges(stateDir string) (TimingReserveChanges, error) {
	f, err := os.Open(filepath.Join(stateDir, TimingReserveChangesName))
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

// RecordTimingReserveChange appends a change to the loop's record, keeping
// the newest TimingReserveHistoryLimit. An unreadable record is replaced, so
// one bad file never stops a change from being recorded; the caller holds
// the loop's check lock.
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
