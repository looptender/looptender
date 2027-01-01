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

	snapfile "github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/userdir"
)

const TimingSwitchFileName = "timing-switch.json"

const timingSwitchLimit = 64 << 10

const TimingSwitchHistoryLimit = 20

var TimingSwitchPath = func() (string, error) { return userdir.Config(TimingSwitchFileName) }

var ErrTimingSwitchUnreadable = errors.New(TimingSwitchFileName + " could not be read")

type TimingSwitch struct {
	Version int                  `json:"version"`
	Off     bool                 `json:"off"`
	By      string               `json:"by,omitempty"`
	At      time.Time            `json:"at,omitempty"`
	History []TimingSwitchChange `json:"history,omitempty"`
}

type TimingSwitchChange struct {
	Off    bool      `json:"off"`
	From   string    `json:"from,omitempty"`
	By     string    `json:"by"`
	At     time.Time `json:"at"`
	Caller string    `json:"caller,omitempty"`
	Via    string    `json:"via,omitempty"`
}

type TimingChanger struct {
	By, Caller, Via string
}

var TimingCallerKinds = []string{"person", "bb_thread", "supervised_session", "unverified_session"}

func (w TimingChanger) valid() bool {
	return w.By != "" && slices.Contains(TimingCallerKinds, w.Caller) && (w.Via == "command" || w.Via == "panel")
}

type OwnerTiming struct {
	Off        bool
	Unreadable bool
}

func (l Loop) TimingActive() bool {
	return l.TimingOn() && !l.OwnerTiming.Off && !l.OwnerTiming.Unreadable
}

func (l Loop) TimingOwnerOff() bool { return l.TimingOn() && !l.TimingActive() }

func LoadTimingSwitch(path string) (TimingSwitch, error) {
	f, err := snapfile.OpenRegular(path)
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

func ValidTimingReserve(v float64) error {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v >= 1 {
		return errors.New("must be at least 0 and below 1 (for example 0.15 for 15%)")
	}
	return nil
}
