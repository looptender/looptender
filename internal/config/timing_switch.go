package config

import (
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/looptender/looptender/internal/userdir"
)

// The owner's timing switch turns usage-aware timing off, or back on, for
// every loop on this device at once. It is one small file of its own,
// timing-switch.json in the tool's directory under the user configuration
// directory, beside the standard route list. A build from before it neither
// reads nor writes it, and no other record's format changes.
//
// The switch sits above each loop's own loop.timing.enabled and never edits
// it: with the switch off, a loop's own setting is kept as written and takes
// effect again when the switch is turned back on. Each check reads it when it
// loads the configuration, so a change applies from the next check, and
// timing acts only at a turn boundary, so it never moves a loop in the middle
// of a turn.
const TimingSwitchFileName = "timing-switch.json"

// timingSwitchLimit bounds the file; a larger one is unreadable.
const timingSwitchLimit = 64 << 10

// TimingSwitchHistoryLimit is how many changes the file keeps, newest last.
const TimingSwitchHistoryLimit = 20

// TimingSwitchPath is where the switch is kept. Tests replace it.
var TimingSwitchPath = func() (string, error) { return userdir.Config(TimingSwitchFileName) }

// ErrTimingSwitchUnreadable is a switch file that exists and cannot be read.
var ErrTimingSwitchUnreadable = errors.New(TimingSwitchFileName + " could not be read")

// TimingSwitch is the owner's switch: off or on, who changed it last and
// when, and the recent changes.
type TimingSwitch struct {
	Version int                  `json:"version"`
	Off     bool                 `json:"off"`
	By      string               `json:"by,omitempty"`
	At      time.Time            `json:"at,omitempty"`
	History []TimingSwitchChange `json:"history,omitempty"`
}

// TimingSwitchChange is one change of the switch: from what to what, by
// whom and how, and when. From, Caller and Via are absent from a change
// recorded before they were kept.
type TimingSwitchChange struct {
	Off  bool      `json:"off"`
	From string    `json:"from,omitempty"` // on, off or unreadable
	By   string    `json:"by"`
	At   time.Time `json:"at"`
	// Caller is the kind of caller (TimingCallerKinds); Via is how the
	// change was made: command or panel.
	Caller string `json:"caller,omitempty"`
	Via    string `json:"via,omitempty"`
}

// TimingChanger is who makes a timing change and how: By is the words kept
// beside the switch ("person", "thread thr_…"), Caller its kind and Via the
// command or the panel.
type TimingChanger struct {
	By, Caller, Via string
}

// TimingCallerKinds are the kinds of caller a timing change records: a
// person at an ordinary terminal or a panel a person opened, a BB thread, a
// supervised session, or a panel session not shown to be a person's.
var TimingCallerKinds = []string{"person", "bb_thread", "supervised_session", "unverified_session"}

func (w TimingChanger) valid() bool {
	return w.By != "" && slices.Contains(TimingCallerKinds, w.Caller) && (w.Via == "command" || w.Via == "panel")
}

// OwnerTiming is the switch as a loaded configuration saw it. It is not read
// from or written to the loop's configuration file.
type OwnerTiming struct {
	Off bool
	// Unreadable: the switch file exists and could not be read. Timing then
	// acts as if the switch were off, the cautious side, and status says so.
	Unreadable bool
}

// TimingActive reports whether timing acts for the loop now: its own setting
// is on and the owner's switch is not off (or unreadable). Validation checks a
// loop's own setting (TimingOn) whatever the switch says.
func (l Loop) TimingActive() bool {
	return l.TimingOn() && !l.OwnerTiming.Off && !l.OwnerTiming.Unreadable
}

// TimingOwnerOff reports whether the loop's own timing is on and the owner's
// switch keeps it from acting.
func (l Loop) TimingOwnerOff() bool { return l.TimingOn() && !l.TimingActive() }

// LoadTimingSwitch reads the switch at path. No file is the switch on, with
// no error.
func LoadTimingSwitch(path string) (TimingSwitch, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return TimingSwitch{Version: 1}, nil
	}
	if err != nil {
		return TimingSwitch{}, ErrTimingSwitchUnreadable
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, timingSwitchLimit+1))
	var s TimingSwitch
	if err != nil || len(b) > timingSwitchLimit || json.Unmarshal(b, &s) != nil || s.Version != 1 {
		return TimingSwitch{}, ErrTimingSwitchUnreadable
	}
	return s, nil
}

// SetTimingSwitch records a change of the switch at path, by whom and when,
// and returns the switch as saved. An unreadable file can always be replaced
// with off, so a person can always get to off; on never replaces it.
func SetTimingSwitch(path string, off bool, who TimingChanger, at time.Time) (TimingSwitch, error) {
	if !who.valid() || at.IsZero() {
		return TimingSwitch{}, errors.New("a timing switch change needs who made it, how and when")
	}
	from := "on"
	s, err := LoadTimingSwitch(path)
	if err != nil {
		if !off {
			return TimingSwitch{}, err
		}
		s, from = TimingSwitch{Version: 1}, "unreadable"
	} else if s.Off {
		from = "off"
	}
	at = at.UTC()
	s.Version, s.Off, s.By, s.At = 1, off, who.By, at
	s.History = append(s.History, TimingSwitchChange{Off: off, From: from, By: who.By, At: at, Caller: who.Caller, Via: who.Via})
	if n := len(s.History); n > TimingSwitchHistoryLimit {
		s.History = append([]TimingSwitchChange(nil), s.History[n-TimingSwitchHistoryLimit:]...)
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return TimingSwitch{}, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return TimingSwitch{}, err
	}
	if err := writeFileAtomic(path, append(b, '\n')); err != nil {
		return TimingSwitch{}, err
	}
	return s, nil
}

// ownerTiming reads the switch for a loaded configuration. A location that
// cannot be found is the switch on: no command could have turned it off.
func ownerTiming() OwnerTiming {
	path, err := TimingSwitchPath()
	if err != nil || path == "" {
		return OwnerTiming{}
	}
	s, err := LoadTimingSwitch(path)
	if err != nil {
		return OwnerTiming{Unreadable: true}
	}
	return OwnerTiming{Off: s.Off}
}

func writeFileAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Chmod(0o600)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(name, path)
	}
	if err != nil {
		os.Remove(name)
	}
	return err
}

// ValidTimingReserve checks a reserve: a share from 0 up to, not including, 1.
func ValidTimingReserve(v float64) error {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v >= 1 {
		return errors.New("must be at least 0 and below 1 (for example 0.15 for 15%)")
	}
	return nil
}
