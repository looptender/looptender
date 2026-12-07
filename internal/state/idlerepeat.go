package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const IdleRepeatFileName = "idle-repeat.json"

const maxIdleRepeatBytes = 16 << 10

const IdleRepeatVersion = 1

const maxIdleRepeatFacts = 128

type IdleRepeatRecord struct {
	Version int             `json:"version"`
	Last    *IdleRepeat     `json:"last,omitempty"`
	Days    []IdleRepeatDay `json:"days,omitempty"`
}

type IdleRepeat struct {
	Facts           string    `json:"facts"`
	ReplayWakeAt    time.Time `json:"replayWakeAt,omitzero"`
	ReplayUnchanged int       `json:"replayUnchanged,omitempty"`
}

type IdleRepeatDay struct {
	Day       string `json:"day"`
	Wakes     int    `json:"wakes"`
	Unchanged int    `json:"unchanged,omitempty"`
	WouldWait int    `json:"wouldWait,omitempty"`
}

func (r *IdleRepeatRecord) Count(unchanged, wouldWait bool, at time.Time) {
	day := at.UTC().Format(time.DateOnly)
	n := len(r.Days)
	if n == 0 || r.Days[n-1].Day < day {
		r.Days = append(r.Days, IdleRepeatDay{Day: day})
		n++
	}
	last := &r.Days[n-1]
	last.Wakes++
	if unchanged {
		last.Unchanged++
		if wouldWait {
			last.WouldWait++
		}
	}
	if n > IdleSpacedDaysKept {
		r.Days = slices.Clone(r.Days[n-IdleSpacedDaysKept:])
	}
}

func (r *IdleRepeatRecord) valid() error {
	if r.Version != IdleRepeatVersion {
		return errors.New("version not supported by this build")
	}
	if len(r.Days) > IdleSpacedDaysKept {
		return errors.New("too many days")
	}
	prev := ""
	for _, d := range r.Days {
		if t, err := time.Parse(time.DateOnly, d.Day); err != nil || t.Format(time.DateOnly) != d.Day {
			return errors.New("a day is not a date")
		}
		if d.Day <= prev {
			return errors.New("days are not in order")
		}
		prev = d.Day
		if d.WouldWait < 0 || d.WouldWait > d.Unchanged || d.Unchanged > d.Wakes {
			return errors.New("counts are inconsistent")
		}
	}
	if l := r.Last; l != nil && (l.ReplayUnchanged < 0 || len(l.Facts) > maxIdleRepeatFacts) {
		return errors.New("last wake is malformed")
	}
	return nil
}

func LoadIdleRepeat(stateDir string) (*IdleRepeatRecord, error) {
	f, err := snapshot.OpenRecord(filepath.Join(stateDir, IdleRepeatFileName))
	if errors.Is(err, os.ErrNotExist) {
		return &IdleRepeatRecord{Version: IdleRepeatVersion}, nil
	}
	if err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(f, maxIdleRepeatBytes+1))
	f.Close()
	if err != nil {
		return nil, err
	}
	if len(b) > maxIdleRepeatBytes {
		return nil, fmt.Errorf("%s: too large", IdleRepeatFileName)
	}
	var r IdleRepeatRecord
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("%s: %w", IdleRepeatFileName, err)
	}
	if err := r.valid(); err != nil {
		return nil, fmt.Errorf("%s: %w", IdleRepeatFileName, err)
	}
	return &r, nil
}

func SaveIdleRepeat(stateDir string, r *IdleRepeatRecord) error {
	r.Version = IdleRepeatVersion
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(stateDir, "."+IdleRepeatFileName+"-*")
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
	return snapshot.Replace(name, filepath.Join(stateDir, IdleRepeatFileName))
}
