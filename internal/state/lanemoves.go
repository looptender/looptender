package state

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/snapshot"
)

const LaneMovesName = "lane-moves.json"

const (
	LaneMovesVersion  = 1
	MaxLaneMoves      = 100
	MaxLanesSeen      = 200
	maxLoginLimits    = 8
	maxLaneMoveBytes  = 128 << 10
	maxLaneMoveTried  = 40
	LaneTriedStepsFor = 24 * time.Hour
	LaneShownFor      = 24 * time.Hour
)

var ErrLaneMoves = errors.New("lane moves unavailable")

var laneMoveModel = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/\[\]-]{0,79}$`)

type LaneMovePhase string

const (
	LaneMoveChanging   LaneMovePhase = "changing"
	LaneMoveUndoing    LaneMovePhase = "undoing"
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
	Logins   []LoginLimit         `json:"logins,omitempty"`
	Works    LoginWorks           `json:"works,omitzero"`
}

type LoginLimit struct {
	Provider string             `json:"provider"`
	Window   decide.LimitWindow `json:"window"`
	ResetsAt time.Time          `json:"resetsAt,omitzero"`
	SeenAt   time.Time          `json:"seenAt"`
	Lane     string             `json:"lane"`
}

type LoginWorks struct {
	Provider string    `json:"provider,omitempty"`
	At       time.Time `json:"at,omitzero"`
}

func (l LoginLimit) Until(retry time.Duration) time.Time {
	if l.ResetsAt.IsZero() {
		return l.SeenAt.Add(retry)
	}
	return l.ResetsAt
}

func (l LoginLimit) valid() bool {
	return l.Provider != "" && l.Window.AllModels() && !l.SeenAt.IsZero() && laneKeyPattern.MatchString(l.Lane)
}

func (f *LaneMoves) LoginLimits(provider string, now time.Time, retry time.Duration) []LoginLimit {
	var out []LoginLimit
	if f != nil {
		for _, l := range f.Logins {
			if l.Provider == provider && l.Until(retry).After(now) {
				out = append(out, l)
			}
		}
	}
	return out
}

func (f *LaneMoves) NoteLoginLimit(l LoginLimit) {
	if f.Works.Provider == l.Provider && l.SeenAt.Before(f.Works.At) {
		return
	}
	at := slices.IndexFunc(f.Logins, func(o LoginLimit) bool { return o.Provider == l.Provider && o.Window == l.Window })
	switch {
	case at < 0:
		f.Logins = append(f.Logins, l)
	case l.SeenAt.After(f.Logins[at].SeenAt):
		f.Logins[at] = l
	}
	slices.SortStableFunc(f.Logins, func(a, b LoginLimit) int { return b.SeenAt.Compare(a.SeenAt) })
	f.Logins = f.Logins[:min(len(f.Logins), maxLoginLimits)]
}

func (f *LaneMoves) NoteLoginWorks(provider string, at time.Time) {
	if provider == "" || at.IsZero() || f.Works.Provider == provider && !at.After(f.Works.At) {
		return
	}
	f.Works = LoginWorks{Provider: provider, At: at}
	f.Logins = slices.DeleteFunc(f.Logins, func(l LoginLimit) bool { return l.Provider == provider && l.SeenAt.Before(at) })
}

func (f *LaneMoves) EndLoginLimits(now time.Time, retry time.Duration) {
	f.Logins = slices.DeleteFunc(f.Logins, func(l LoginLimit) bool { return !l.Until(retry).After(now) })
}

type LaneOptions struct {
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
}

type LaneMove struct {
	Phase      LaneMovePhase        `json:"phase,omitempty"`
	Turn       decide.FailedTurn    `json:"turn,omitzero"`
	Seq        int64                `json:"seq,omitempty"`
	Step       string               `json:"step,omitempty"`
	From       string               `json:"from,omitempty"`
	To         string               `json:"to,omitempty"`
	On         string               `json:"on,omitempty"`
	Was        string               `json:"was,omitempty"`
	Provider   string               `json:"provider,omitempty"`
	Effort     string               `json:"effort,omitempty"`
	Ceiling    string               `json:"ceiling,omitempty"`
	Asked      string               `json:"asked,omitempty"`
	Permission string               `json:"permission,omitempty"`
	Shown      LaneOptions          `json:"shown,omitzero"`
	Updating   bool                 `json:"updating,omitempty"`
	Undos      int                  `json:"undos,omitempty"`
	Left       string               `json:"left,omitempty"`
	At         time.Time            `json:"at,omitzero"`
	ResetsAt   time.Time            `json:"resetsAt,omitzero"`
	Told       bool                 `json:"told,omitempty"`
	Tried      map[string]time.Time `json:"tried,omitempty"`
	Stays      decide.LaneStay      `json:"stays,omitempty"`
	LookedAt   time.Time            `json:"lookedAt,omitzero"`
	WorkedAt   time.Time            `json:"workedAt,omitzero"`
	GoneAt     time.Time            `json:"goneAt,omitzero"`
}

func (m LaneMove) Unsettled() bool {
	return m.Phase == LaneMoveChanging || m.Phase == LaneMoveUndoing || m.Phase == LaneMoveSending
}

func (m LaneMove) ForPerson() bool {
	return m.Phase == LaneMoveSending || m.Phase == LaneMoveUnknown || m.Phase == LaneMoveNotSetBack
}

func (m LaneMove) ShownToPerson(now time.Time) bool {
	return m.ForPerson() && (m.WorkedAt.IsZero() || now.Sub(m.WorkedAt) < LaneShownFor) && (m.GoneAt.IsZero() || now.Sub(m.GoneAt) < LaneShownFor)
}

func (m LaneMove) valid() bool {
	for _, v := range []string{m.From, m.To, m.On, m.Was, m.Left} {
		if v != "" && !PlainModelName(v) {
			return false
		}
	}
	if m.Stays != "" && !m.Stays.Known() || (m.On == "") != (m.Was == "") || len(m.Tried) > maxLaneMoveTried || m.Undos < 0 || !m.ResetsAt.IsZero() && m.Phase == "" {
		return false
	}
	if !m.WorkedAt.IsZero() && !m.ForPerson() {
		return false
	}
	for step, at := range m.Tried {
		if step == "" || at.IsZero() {
			return false
		}
	}
	switch m.Phase {
	case "":
		return m.Step == "" && m.From == "" && m.To == "" && m.At.IsZero() && m.Seq == 0 && m.Left == "" && m.Turn == (decide.FailedTurn{}) && !m.Told && m.Shown == (LaneOptions{}) && !m.Updating
	case LaneMoveChanging, LaneMoveUndoing, LaneMoveSending, LaneMoveMoved, LaneMoveFailed, LaneMoveNotSetBack, LaneMoveUnknown:
	default:
		return false
	}
	if (m.Phase == LaneMoveMoved || m.Phase == LaneMoveUnknown) && (m.On != m.To || m.Was != m.From) {
		return false
	}
	if m.Shown.Model != m.From && m.Shown.Model != m.To || m.Shown.Effort == "" || m.Updating && m.Phase != LaneMoveChanging && m.Phase != LaneMoveUndoing {
		return false
	}
	return m.Step != "" && m.From != "" && m.To != "" && !m.At.IsZero() && m.Seq > 0 && m.Turn.Known() && m.Provider != "" && m.Effort != "" && m.Ceiling != "" &&
		!decide.EffortRaised(m.Effort, m.Ceiling) && (m.Asked == "" || !decide.EffortRaised(m.Ceiling, m.Asked)) && (!m.Told || m.Phase == LaneMoveMoved)
}

func (m LaneMove) CanTry() bool { return len(m.Tried) < maxLaneMoveTried }

func (f *LaneMoves) Unsettled() bool {
	if f != nil {
		for _, m := range f.Lanes {
			if m.Unsettled() {
				return true
			}
		}
	}
	return false
}

func (f *LaneMoves) ForPerson() bool {
	if f != nil {
		for _, m := range f.Lanes {
			if m.ForPerson() {
				return true
			}
		}
	}
	return false
}

func (f *LaneMoves) valid() bool {
	if f.Version != LaneMovesVersion || len(f.Seen) > MaxLanesSeen || len(f.Lanes) > MaxLaneMoves || f.DayMoves < 0 || (f.DayMoves > 0) == f.DayStart.IsZero() {
		return false
	}
	for k, at := range f.Seen {
		if !laneKeyPattern.MatchString(k) || at.IsZero() {
			return false
		}
	}
	if len(f.Logins) > maxLoginLimits || slices.ContainsFunc(f.Logins, func(l LoginLimit) bool { return !l.valid() }) || (f.Works.Provider == "") != f.Works.At.IsZero() {
		return false
	}
	inDay := 0
	for k, m := range f.Lanes {
		if !laneKeyPattern.MatchString(k) || !m.valid() {
			return false
		}
		if m.Phase != "" && !f.DayStart.IsZero() && !m.At.Before(f.DayStart) {
			inDay++
		}
	}
	return inDay <= f.DayMoves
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
	if d.Decode(&f) != nil || d.Decode(new(any)) != io.EOF || !f.valid() {
		return nil, ErrLaneMoves
	}
	return &f, nil
}

func SaveLaneMoves(dir string, f *LaneMoves) error {
	f.Version = LaneMovesVersion
	if !f.valid() {
		return ErrLaneMoves
	}
	b, err := json.Marshal(f)
	if err != nil || len(b) >= maxLaneMoveBytes {
		return ErrLaneMoves
	}
	return saveAllowance(dir, LaneMovesName, b)
}
