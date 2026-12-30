package state

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const LaneIdleName = "lane-idle.json"

const LaneIdleVersion = 1

const maxLaneIdleBytes = 4 << 10

var ErrLaneIdle = errors.New("the record of how long no lane has been working (lane-idle.json) is unreadable or not this build's; it is left as it is and no wake says that no lane is working")

type LaneIdle struct {
	Version   int       `json:"version"`
	Identity  string    `json:"identity"`
	Since     time.Time `json:"since"`
	CheckedAt time.Time `json:"checkedAt"`
}

type LaneIdleCheck struct {
	Identity   string
	Now        time.Time
	StaleAfter time.Duration
	Working    int
	LaneChange time.Time
}

func (r *LaneIdle) After(c LaneIdleCheck) *LaneIdle {
	if c.Working > 0 {
		return nil
	}
	next := &LaneIdle{Version: LaneIdleVersion, Identity: c.Identity, Since: c.Now, CheckedAt: c.Now}
	if r != nil && r.Identity == c.Identity && !c.Now.Before(r.CheckedAt) && c.Now.Sub(r.CheckedAt) <= c.StaleAfter && !c.LaneChange.After(r.Since) {
		next.Since = r.Since
	}
	return next
}

func (r *LaneIdle) NoneFor() time.Duration {
	if r == nil {
		return 0
	}
	return r.CheckedAt.Sub(r.Since)
}

func LoadLaneIdle(dir string) (*LaneIdle, error) {
	b, err := snapshot.ReadRecord(filepath.Join(dir, LaneIdleName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	var r LaneIdle
	if err != nil || len(b) > maxLaneIdleBytes || json.Unmarshal(b, &r) != nil || r.Version != LaneIdleVersion ||
		r.Identity == "" || r.Since.IsZero() || r.CheckedAt.Before(r.Since) {
		return nil, ErrLaneIdle
	}
	return &r, nil
}

func SaveLaneIdle(dir string, r *LaneIdle) error {
	if r == nil {
		if err := snapshot.Remove(filepath.Join(dir, LaneIdleName)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return saveAllowance(dir, LaneIdleName, b)
}
