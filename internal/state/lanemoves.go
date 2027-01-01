package state

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"maps"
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
	LaneMoveReturned   LaneMovePhase = "returned"
	LaneMoveTheirs     LaneMovePhase = "theirs"
	LaneMoveContinued  LaneMovePhase = "continued"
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

type LaneBack struct {
	Model    string    `json:"model"`
	Effort   string    `json:"effort"`
	Step     string    `json:"step"`
	At       time.Time `json:"at"`
	ResetsAt time.Time `json:"resetsAt,omitzero"`
}

func (b LaneBack) valid() bool {
	return PlainModelName(b.Model) && b.Effort != "" && b.Step != "" && !b.At.IsZero()
}

type LaneReturn struct {
	Open     bool            `json:"open,omitempty"`
	Model    string          `json:"model,omitempty"`
	Effort   string          `json:"effort,omitempty"`
	Before   LaneOptions     `json:"before,omitzero"`
	Asked    string          `json:"asked,omitempty"`
	Updating bool            `json:"updating,omitempty"`
	Undoing  bool            `json:"undoing,omitempty"`
	Tries    int             `json:"tries,omitempty"`
	Stays    decide.LaneStay `json:"stays,omitempty"`
	LookedAt time.Time       `json:"lookedAt,omitzero"`
	At       time.Time       `json:"at,omitzero"`
	From     string          `json:"from,omitempty"`
	To       string          `json:"to,omitempty"`
	Told     bool            `json:"told,omitempty"`
	GoesOn   bool            `json:"goesOn,omitempty"`
	DayStart time.Time       `json:"dayStart,omitzero"`
	InDay    int             `json:"inDay,omitempty"`
}

func (r LaneReturn) Today(now time.Time) int {
	if now.Sub(r.DayStart) >= LaneTriedStepsFor {
		return 0
	}
	return r.InDay
}

func (r LaneReturn) Kept() LaneReturn { return LaneReturn{DayStart: r.DayStart, InDay: r.InDay} }

func (r LaneReturn) Counted(resetsAt, now time.Time) LaneReturn {
	if resetsAt.IsZero() {
		if r.Today(now) == 0 {
			r.DayStart, r.InDay = now, 0
		}
		r.InDay++
	}
	return r
}

func (r LaneReturn) valid() bool {
	if r.Stays != "" && !r.Stays.Known() || r.Tries < 0 || r.InDay < 0 || (r.InDay > 0) == r.DayStart.IsZero() {
		return false
	}
	if r.At.IsZero() != (r.From == "") || r.At.IsZero() != (r.To == "") || (r.Told || r.GoesOn) && r.At.IsZero() || !r.At.IsZero() && (!PlainModelName(r.From) || !PlainModelName(r.To)) {
		return false
	}
	if !r.Open {
		return r.Model == "" && r.Effort == "" && r.Asked == "" && !r.Updating && !r.Undoing && r.Before == (LaneOptions{})
	}
	return PlainModelName(r.Model) && r.Effort != "" && r.Tries > 0 && PlainModelName(r.Before.Model) && r.Before.Effort != "" && (r.Asked == "" || !decide.EffortRaised(r.Effort, r.Asked))
}

type LaneMove struct {
	Phase      LaneMovePhase        `json:"phase,omitempty"`
	Turn       decide.FailedTurn    `json:"turn,omitzero"`
	Seq        int64                `json:"seq,omitempty"`
	Step       string               `json:"step,omitempty"`
	Up         bool                 `json:"up,omitempty"`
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
	Released   bool                 `json:"released,omitempty"`
	Releases   int                  `json:"releases,omitempty"`
	Back       []LaneBack           `json:"back,omitempty"`
	Return     LaneReturn           `json:"return,omitzero"`
}

func (m LaneMove) Here() bool { return m.Phase != "" && m.From == m.To }

func (m LaneMove) Landed(phase LaneMovePhase, now time.Time) LaneMove {
	switch {
	case m.Here():
		if phase == LaneMoveMoved {
			phase = LaneMoveContinued
		}
		m.Phase, m.Return = phase, m.Return.Counted(m.ResetsAt, now)
		return m
	case m.Up:
		m.Return.Model, m.Return.Before.Model = m.To, m.From
		if m = m.CameBack(m.Shown, now); m.Phase == LaneMoveReturned {
			m.Return.GoesOn = true
			if phase == LaneMoveUnknown {
				m.Phase = phase
			}
		}
		return m
	}
	m.Phase, m.On, m.Was = phase, m.To, m.From
	m.Back = append(slices.Clone(m.Back), LaneBack{Model: m.From, Effort: m.Effort, Step: m.Step, At: m.At, ResetsAt: m.ResetsAt})
	return m
}

func (m LaneMove) MayReturn(now time.Time) bool {
	switch m.Phase {
	case LaneMoveMoved, LaneMoveReturned, LaneMoveFailed, LaneMoveContinued:
	case LaneMoveUnknown:
		if m.ShownToPerson(now) {
			return false
		}
	default:
		return false
	}
	return len(m.Back) > 0 && !m.Return.Open
}

func (m LaneMove) CameBack(shown LaneOptions, now time.Time) LaneMove {
	at := slices.IndexFunc(m.Back, func(b LaneBack) bool { return b.Model == m.Return.Model })
	if at < 0 {
		return m.LeftToPerson(decide.LaneStayPersonChose)
	}
	to, r := m.Back[at], m.Return.Kept()
	m.Tried = maps.Clone(m.Tried)
	for _, b := range m.Back[at:] {
		delete(m.Tried, b.Step)
	}
	r.At, r.From, r.To = now, m.Return.Before.Model, to.Model
	r = r.Counted(to.ResetsAt, now)
	m.Back, m.On, m.Was = slices.Clone(m.Back[:at]), "", ""
	if at > 0 {
		m.On, m.Was = to.Model, m.Back[at-1].Model
	} else {
		m.Back = nil
	}
	m.Phase, m.Shown, m.Return = LaneMoveReturned, shown, r
	m.Told, m.WorkedAt, m.Released = false, time.Time{}, false
	return m
}

func (m LaneMove) LeftToPerson(why decide.LaneStay) LaneMove {
	m.Phase, m.On, m.Was, m.Back = LaneMoveTheirs, "", "", nil
	m.Told, m.WorkedAt, m.Released = false, time.Time{}, false
	r := m.Return.Kept()
	r.Stays, r.LookedAt = why, m.Return.LookedAt
	m.Return = r
	return m
}

func (m LaneMove) Ended() bool {
	return m.Phase == LaneMoveMoved || m.Phase == LaneMoveReturned || m.Phase == LaneMoveTheirs || m.Phase == LaneMoveContinued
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
	if !m.Return.valid() || m.Releases < 0 || len(m.Back) > maxLaneMoveTried || slices.ContainsFunc(m.Back, func(b LaneBack) bool { return !b.valid() }) {
		return false
	}
	if n := len(m.Back); n > 0 && (m.On == "" || m.Back[n-1].Model != m.Was) {
		return false
	}
	if r := m.Return; r.Open && (m.Unsettled() || m.Phase == LaneMoveNotSetBack || !slices.ContainsFunc(m.Back, func(b LaneBack) bool { return b.Model == r.Model && b.Effort == r.Effort })) {
		return false
	}
	switch m.Phase {
	case "":
		return m.Return == (LaneReturn{}) && m.Back == nil && !m.Released && m.Releases == 0 && m.Step == "" && m.From == "" && m.To == "" && m.At.IsZero() && m.Seq == 0 && m.Left == "" && m.Turn == (decide.FailedTurn{}) && !m.Up && !m.Told && m.Shown == (LaneOptions{}) && !m.Updating
	case LaneMoveChanging, LaneMoveUndoing, LaneMoveSending, LaneMoveMoved, LaneMoveFailed, LaneMoveNotSetBack, LaneMoveUnknown, LaneMoveReturned, LaneMoveTheirs, LaneMoveContinued:
	default:
		return false
	}
	if !m.landedFits() {
		return false
	}
	if !m.shownModelFits() || m.Shown.Effort == "" || m.Updating && m.Phase != LaneMoveChanging && m.Phase != LaneMoveUndoing {
		return false
	}
	return m.Step != "" && m.From != "" && m.To != "" && !m.At.IsZero() && m.Seq > 0 && m.Turn.Known() && m.Provider != "" && m.Effort != "" && m.Ceiling != "" &&
		(m.Up || !decide.EffortRaised(m.Effort, m.Ceiling)) && (m.Asked == "" || !decide.EffortRaised(m.Ceiling, m.Asked)) && (!m.Told || m.Phase == LaneMoveMoved || m.Phase == LaneMoveContinued)
}

func (m LaneMove) landedFits() bool {
	if m.Up && m.Here() || m.Phase == LaneMoveMoved && (m.Up || m.Here()) || m.Phase == LaneMoveContinued && !m.Here() {
		return false
	}
	switch m.Phase {
	case LaneMoveMoved, LaneMoveUnknown, LaneMoveContinued:
		if m.Up || m.Here() {
			return m.On == "" || m.On == m.To
		}
		return m.On == m.To && m.Was == m.From
	}
	return true
}

func (m LaneMove) shownModelFits() bool {
	switch {
	case m.Return.Open:
		return m.Shown.Model == m.Return.Model || m.Shown.Model == m.Return.Before.Model
	case m.Phase == LaneMoveReturned || m.Phase == LaneMoveTheirs:
		return PlainModelName(m.Shown.Model)
	}
	return m.Shown.Model == m.From || m.Shown.Model == m.To
}

func (m LaneMove) CanTry() bool { return len(m.Tried) < maxLaneMoveTried }

func (f *LaneMoves) Unsettled() bool {
	if f != nil {
		for _, m := range f.Lanes {
			if m.Unsettled() || m.Return.Open {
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
