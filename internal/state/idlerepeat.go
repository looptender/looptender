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

// IdleRepeatFileName holds, for a loop with loop.progress.idle_spacing off,
// how many idle wakes were sent, how many followed one that changed nothing
// the spacing rule watches, and how many the rule would have made wait. Like
// usage-limit.json it is its own record, not a field of state.json: a build
// that does not know it neither reads nor rewrites it, so adding it changes
// no state format. Nothing decides on it: it is what status says.
const IdleRepeatFileName = "idle-repeat.json"

const maxIdleRepeatBytes = 16 << 10

// IdleRepeatRecord is the content of IdleRepeatFileName. Days is newest last
// and at most IdleSpacedDaysKept days.
type IdleRepeatRecord struct {
	Last *IdleRepeat     `json:"last,omitempty"`
	Days []IdleRepeatDay `json:"days,omitempty"`
}

// IdleRepeat is the last idle wake of a loop with idle spacing off. Facts is
// the digest the spacing rule would have recorded at that wake; it holds no
// identifier or text. ReplayWakeAt and ReplayUnchanged are where a replay of
// the rule at its defaults stands: the last idle wake it would have let
// through, and its count of unchanged wakes after that one.
type IdleRepeat struct {
	Facts           string    `json:"facts"`
	ReplayWakeAt    time.Time `json:"replayWakeAt,omitzero"`
	ReplayUnchanged int       `json:"replayUnchanged,omitempty"`
}

// IdleRepeatDay is one UTC day. Day is YYYY-MM-DD. Wakes are the ordinary
// idle wakes the adapter accepted; Unchanged those of them sent with no
// watched fact changed since the idle wake before; WouldWait those of
// Unchanged that idle spacing at its defaults would have made wait.
type IdleRepeatDay struct {
	Day       string `json:"day"`
	Wakes     int    `json:"wakes"`
	Unchanged int    `json:"unchanged,omitempty"`
	WouldWait int    `json:"wouldWait,omitempty"`
}

// Count adds one idle wake to the day of at, with the bound and the clock
// rule of File.CountIdleSpaced: a clock that moved back counts into the
// newest day on record.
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

// LoadIdleRepeat reads the record; an empty record when there is none.
func LoadIdleRepeat(stateDir string) (*IdleRepeatRecord, error) {
	f, err := snapshot.OpenRecord(filepath.Join(stateDir, IdleRepeatFileName))
	if errors.Is(err, os.ErrNotExist) {
		return &IdleRepeatRecord{}, nil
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
	return &r, nil
}

// SaveIdleRepeat replaces the record.
func SaveIdleRepeat(stateDir string, r *IdleRepeatRecord) error {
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
