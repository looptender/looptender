package state

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/snapshot"
)

const LaneMovesName = "lane-moves.json"

const (
	LaneMovesVersion  = 1
	MaxLaneMoves      = 100
	MaxLanesSeen      = 200
	maxLaneMoveBytes  = 128 << 10
	maxLaneMoveTried  = 40
	LaneTriedStepsFor = 24 * time.Hour
)

var ErrLaneMoves = errors.New("lane moves unavailable")

var laneMoveModel = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/\[\]-]{0,79}$`)

type LaneMovePhase string

const (
	LaneMoveChanging   LaneMovePhase = "changing"
	LaneMoveSending    LaneMovePhase = "sending"
	LaneMoveMoved      LaneMovePhase = "moved"
	LaneMoveFailed     LaneMovePhase = "failed"
	LaneMoveNotSetBack LaneMovePhase = "not_set_back"
	LaneMoveUnknown    LaneMovePhase = "unknown"
)

type LaneMoves struct {
	Version  int                  `json:"version"`
	Seen     map[string]time.Time `json:"seen,omitempty"`
	Lanes    map[string]LaneMove  `json:"lanes,omitempty"`
	DayStart time.Time            `json:"dayStart,omitzero"`
	DayMoves int                  `json:"dayMoves,omitempty"`
}

type LaneMove struct {
	Phase      LaneMovePhase        `json:"phase,omitempty"`
	Step       string               `json:"step,omitempty"`
	From       string               `json:"from,omitempty"`
	To         string               `json:"to,omitempty"`
	On         string               `json:"on,omitempty"`
	Was        string               `json:"was,omitempty"`
	Effort     string               `json:"effort,omitempty"`
	Permission string               `json:"permission,omitempty"`
	At         time.Time            `json:"at,omitzero"`
	ResetsAt   time.Time            `json:"resetsAt,omitzero"`
	Told       bool                 `json:"told,omitempty"`
	Tried      map[string]time.Time `json:"tried,omitempty"`
	Stays      decide.LaneStay      `json:"stays,omitempty"`
	LookedAt   time.Time            `json:"lookedAt,omitzero"`
}

func (m LaneMove) Unsettled() bool {
	return m.Phase == LaneMoveChanging || m.Phase == LaneMoveSending
}

func (m LaneMove) valid() bool {
	switch m.Phase {
	case "", LaneMoveChanging, LaneMoveSending, LaneMoveMoved, LaneMoveFailed, LaneMoveNotSetBack, LaneMoveUnknown:
	default:
		return false
	}
	for _, v := range []string{m.From, m.To, m.On, m.Was} {
		if v != "" && !PlainModelName(v) {
			return false
		}
	}
	if m.Phase != "" && (m.Step == "" || m.From == "" || m.To == "" || m.At.IsZero()) {
		return false
	}
	return len(m.Tried) <= maxLaneMoveTried
}

func (m LaneMove) Reset() LaneMove {
	return LaneMove{Tried: m.Tried, LookedAt: m.LookedAt, On: m.On, Was: m.Was}
}

func PlainModelName(s string) bool { return laneMoveModel.MatchString(s) }

func LoadLaneMoves(dir string) (*LaneMoves, error) {
	path := filepath.Join(dir, LaneMovesName)
	if info, err := snapshot.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil || !info.Mode().IsRegular() || info.Size() > maxLaneMoveBytes {
		return nil, ErrLaneMoves
	}
	b, err := snapshot.ReadRecord(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || len(b) > maxLaneMoveBytes {
		return nil, ErrLaneMoves
	}
	var f LaneMoves
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&f) != nil || d.Decode(new(any)) != io.EOF || f.Version != LaneMovesVersion || len(f.Seen) > MaxLanesSeen || len(f.Lanes) > MaxLaneMoves || f.DayMoves < 0 {
		return nil, ErrLaneMoves
	}
	for k := range f.Seen {
		if !laneKeyPattern.MatchString(k) {
			return nil, ErrLaneMoves
		}
	}
	for k, m := range f.Lanes {
		if !laneKeyPattern.MatchString(k) || !m.valid() {
			return nil, ErrLaneMoves
		}
	}
	return &f, nil
}

func SaveLaneMoves(dir string, f *LaneMoves) error {
	f.Version = LaneMovesVersion
	b, err := json.Marshal(f)
	if err != nil || len(b) >= maxLaneMoveBytes {
		return ErrLaneMoves
	}
	return saveAllowance(dir, LaneMovesName, b)
}
