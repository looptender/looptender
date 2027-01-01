package away

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	Version      = 1
	VersionLoops = 2

	Quiet     = "quiet"
	Routine   = "routine"
	Extended  = "extended"
	Unleashed = "unleashed"

	ByPerson = "person"
	ByAgent  = "agent"

	CheckSession  = "session"
	CheckPresence = "presence"
	CheckTelegram = "telegram"

	TelegramDefault = 12 * time.Hour
	TelegramMax     = 24 * time.Hour

	EndPerson     = "person"
	EndTime       = "end_time"
	EndCeiling    = "ceiling"
	EndStop       = "stop"
	EndAgent      = "agent_lowered"
	EndUnreadable = "unreadable"
	EndUnseen     = "unseen"

	NoticeAccepted  = "accepted"
	NoticeNone      = "none_accepted"
	NoticeNoChannel = "no_channel"

	ScopeProject = "project"
	ScopeLoop    = "loop"

	DefaultCeiling = 24 * time.Hour
	MinFor         = 5 * time.Minute
	Skew           = 5 * time.Minute
	MaxScopes      = 32
	MaxChanges     = 16
	MaxLoops       = 128
)

var Levels = []string{Quiet, Routine, Extended, Unleashed}

var Available = []string{Quiet, Routine, Extended}

const DefaultLevel = Routine

var (
	ErrLevel     = errors.New("that level is not available")
	ErrScope     = errors.New("the scope must be project:<name> or loop:<name>")
	ErrUntil     = errors.New("the end must be in the future")
	ErrTooLong   = errors.New("the end is past the level's ceiling")
	ErrNotPerson = errors.New("only a person may start or extend away mode")
	ErrNotLower  = errors.New("that level is not lower than the current one")
	ErrNotAway   = errors.New("there is no away state to lower")
	ErrProject   = errors.New("a project scope needs the identity of its repository")
)

var scopeName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._ -]{0,127}$`)

var idPattern = regexp.MustCompile(`^aw-[0-9a-f]{4,16}$`)

var keyPattern = regexp.MustCompile(`^[0-9a-f]{16}$`)

var loopIDPattern = regexp.MustCompile(`^loop_[0-9a-f]{32}$`)

type Project struct {
	Name string `json:"name"`
	Key  string `json:"key"`
}

type By struct {
	Kind   string `json:"kind"`
	Device string `json:"device,omitempty"`
	Check  string `json:"check,omitempty"`
}

type Record struct {
	Version    int       `json:"version"`
	ID         string    `json:"id"`
	Scope      []string  `json:"scope"`
	Projects   []Project `json:"projects,omitempty"`
	Level      string    `json:"level"`
	Extras     []string  `json:"extras,omitempty"`
	Since      time.Time `json:"since"`
	Until      time.Time `json:"until,omitzero"`
	Ceiling    time.Time `json:"ceiling"`
	By         By        `json:"by"`
	ChangedAt  time.Time `json:"changedAt"`
	EndedAt    time.Time `json:"endedAt,omitzero"`
	EndedBy    string    `json:"endedBy,omitempty"`
	Notice     string    `json:"notice,omitempty"`
	Digest     *Digest   `json:"digest,omitempty"`
	Forwards   *Forwards `json:"forwards,omitempty"`
	Generation int64     `json:"generation"`
	TelegramAt time.Time `json:"telegramAt,omitzero"`

	Changes []LevelChange `json:"changes,omitempty"`

	Loops []LoopAtStart `json:"loops,omitempty"`
}

type LoopAtStart struct {
	ID      string `json:"id"`
	Covered bool   `json:"covered"`
}

type LevelChange struct {
	At   time.Time `json:"at"`
	From string    `json:"from"`
	To   string    `json:"to"`
	By   string    `json:"by"`

	FromExtras []string `json:"fromExtras,omitempty"`
	ToExtras   []string `json:"toExtras,omitempty"`
}

func (r Record) validChanges() bool {
	if len(r.Changes) > MaxChanges {
		return false
	}
	for i, c := range r.Changes {
		if c.At.IsZero() || (c.From == c.To && slices.Equal(c.FromExtras, c.ToExtras)) || !validExtras(c.From, c.FromExtras) || !validExtras(c.To, c.ToExtras) || !slices.Contains(Levels, c.From) || !slices.Contains(Levels, c.To) || (c.By != ByPerson && c.By != ByAgent) {
			return false
		}
		if i > 0 && (r.Changes[i-1].To != c.From || !slices.Equal(r.Changes[i-1].ToExtras, c.FromExtras)) {
			return false
		}
	}
	if len(r.Changes) == 0 {
		return true
	}
	last := r.Changes[len(r.Changes)-1]
	return last.To == r.Level && slices.Equal(last.ToExtras, r.Extras)
}

func changed(cur Record, level string, extras []string, by string, at time.Time) []LevelChange {
	if cur.Level == level && slices.Equal(cur.Extras, extras) {
		return cur.Changes
	}
	all := append(slices.Clone(cur.Changes), LevelChange{At: at, From: cur.Level, To: level, By: by, FromExtras: slices.Clone(cur.Extras), ToExtras: slices.Clone(extras)})
	return all[max(0, len(all)-MaxChanges):]
}

func MaxFor(level string) time.Duration {
	switch level {
	case Quiet, Routine:
		return 72 * time.Hour
	case Extended:
		return 24 * time.Hour
	case Unleashed:
		return 8 * time.Hour
	}
	return 0
}

func ValidID(id string) bool { return idPattern.MatchString(id) }

func NewID() (string, error) {
	b := make([]byte, 2)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "aw-" + hex.EncodeToString(b), nil
}

func ParseScope(s string) (kind, name string, err error) {
	kind, name, ok := strings.Cut(strings.TrimSpace(s), ":")
	if !ok || (kind != ScopeProject && kind != ScopeLoop) || !scopeName.MatchString(name) {
		return "", "", ErrScope
	}
	return kind, name, nil
}

func validEnd(s string) bool {
	return slices.Contains([]string{EndPerson, EndTime, EndCeiling, EndStop, EndAgent, EndUnreadable, EndUnseen}, s)
}

func (r Record) Valid() bool {
	if r.Version != r.format() || !r.validLoops() || !ValidID(r.ID) || !slices.Contains(Levels, r.Level) || r.Since.IsZero() || r.Ceiling.IsZero() || r.ChangedAt.IsZero() || r.Generation <= 0 {
		return false
	}
	if r.By.Kind != ByPerson || (r.By.Check != CheckSession && r.By.Check != CheckPresence && r.By.Check != CheckTelegram) {
		return false
	}
	if !r.TelegramAt.IsZero() && r.TelegramAt.Before(r.Since) {
		return false
	}
	if r.By.Check == CheckTelegram {
		most := TelegramMax
		if r.Until.IsZero() {
			most = TelegramDefault
		}
		if !slices.Contains([]string{Quiet, Routine}, r.Level) || r.Ceiling.Sub(r.Since) > most+Skew {
			return false
		}
	}
	if !validExtras(r.Level, r.Extras) || (r.Level == Extended && r.By.Check != CheckPresence) {
		return false
	}
	if len(r.Scope) == 0 || len(r.Scope) > MaxScopes {
		return false
	}
	if r.Notice != "" && r.Notice != NoticeAccepted && r.Notice != NoticeNone && r.Notice != NoticeNoChannel {
		return false
	}
	if !r.validChanges() {
		return false
	}
	if r.Digest != nil && !r.Digest.valid(r.Since) {
		return false
	}
	if r.Forwards != nil && !r.Forwards.valid(r.Since) {
		return false
	}
	projects := 0
	for _, s := range r.Scope {
		kind, name, err := ParseScope(s)
		if err != nil {
			return false
		}
		if kind == ScopeProject {
			projects++
			if p, ok := r.project(name); !ok || !keyPattern.MatchString(p.Key) {
				return false
			}
		}
	}
	if len(r.Projects) != projects {
		return false
	}
	if !r.Ceiling.After(r.Since) || r.Ceiling.Sub(r.Since) > MaxFor(r.Level)+Skew {
		return false
	}
	if !r.Until.IsZero() && r.Until.After(r.Ceiling) {
		return false
	}
	return r.EndedAt.IsZero() == (r.EndedBy == "") && (r.EndedBy == "" || validEnd(r.EndedBy))
}

func (r Record) Active() bool { return r.EndedAt.IsZero() }

func (r Record) Lapse(now time.Time) (string, time.Time, bool) {
	if !r.Active() {
		return "", time.Time{}, false
	}
	if r.Since.After(now.Add(Skew)) || r.ChangedAt.After(now.Add(Skew)) {
		return EndUnreadable, now, true
	}
	if !r.Until.IsZero() && !now.Before(r.Until) {
		return EndTime, r.Until, true
	}
	if !now.Before(r.Ceiling) {
		return EndCeiling, r.Ceiling, true
	}
	return "", time.Time{}, false
}

func (r Record) End() time.Time {
	if !r.Until.IsZero() {
		return r.Until
	}
	return r.Ceiling
}

func (r Record) project(name string) (Project, bool) {
	for _, p := range r.Projects {
		if strings.EqualFold(p.Name, name) {
			return p, true
		}
	}
	return Project{}, false
}

func (r Record) ScopesProject() bool {
	return slices.ContainsFunc(r.Scope, func(s string) bool {
		kind, _, err := ParseScope(s)
		return err == nil && kind == ScopeProject
	})
}

func (r Record) InScope(projectKey, loop string) bool {
	for _, s := range r.Scope {
		kind, name, err := ParseScope(s)
		if err != nil {
			continue
		}
		if kind == ScopeLoop && name == loop {
			return true
		}
		if kind == ScopeProject && projectKey != "" {
			if p, ok := r.project(name); ok && p.Key == projectKey {
				return true
			}
		}
	}
	return false
}

func (r Record) format() int {
	if len(r.Loops) > 0 {
		return VersionLoops
	}
	return Version
}

func (r Record) validLoops() bool {
	if len(r.Loops) > MaxLoops || (len(r.Loops) > 0 && !r.ScopesProject()) {
		return false
	}
	seen := map[string]bool{}
	for _, l := range r.Loops {
		if !loopIDPattern.MatchString(l.ID) || seen[l.ID] {
			return false
		}
		seen[l.ID] = true
	}
	return true
}

func (r Record) AtStart(id string) (covered, listed bool) {
	for _, l := range r.Loops {
		if l.ID == id {
			return l.Covered, true
		}
	}
	return false, false
}

func (r Record) ReportsUncertain(id, loop string) bool {
	if r.InScope("", loop) {
		return true
	}
	covered, listed := r.AtStart(id)
	return r.ScopesProject() && (covered || !listed)
}

func (r Record) sameScope(o Record) bool {
	return slices.Equal(r.Scope, o.Scope) && slices.Equal(r.Projects, o.Projects)
}

func (r Record) listLoops(kept []LoopAtStart, readable []ReadableLoop) []LoopAtStart {
	if !r.ScopesProject() {
		return nil
	}
	out := slices.Clone(kept)
	for _, l := range readable {
		if !loopIDPattern.MatchString(l.ID) || !keyPattern.MatchString(l.ProjectKey) || slices.ContainsFunc(out, func(o LoopAtStart) bool { return o.ID == l.ID }) {
			continue
		}
		if len(out) == MaxLoops {
			return nil
		}
		out = append(out, LoopAtStart{ID: l.ID, Covered: r.InScope(l.ProjectKey, l.Name)})
	}
	return out
}

type ReadableLoop struct {
	ID         string
	Name       string
	ProjectKey string
}

type Start struct {
	Level    string
	Extras   []string
	Scope    []string
	Projects []Project
	Until    time.Time
	For      time.Duration
	By       By
	ID       string
	Digest   string
	Loops    []ReadableLoop
}

func (r Record) Standing(now time.Time) bool {
	_, _, lapsed := r.Lapse(now)
	return r.Active() && !lapsed
}

func StartLevel(cur *Record, level string, now time.Time) string {
	switch {
	case level != "":
		return level
	case cur != nil && cur.Standing(now):
		return cur.Level
	}
	return DefaultLevel
}

func Lower(cur *Record, level, by string, now time.Time) (Record, error) {
	if cur == nil || !cur.Standing(now) {
		return Record{}, ErrNotAway
	}
	if !slices.Contains(Available, level) {
		return Record{}, fmt.Errorf("%w: %q (available now: %s)", ErrLevel, level, strings.Join(Available, ", "))
	}
	if slices.Index(Levels, level) >= slices.Index(Levels, cur.Level) {
		return Record{}, fmt.Errorf("%w: it is at %s", ErrNotLower, cur.Level)
	}
	next := *cur
	next.Changes = changed(*cur, level, nil, by, now)
	next.Level, next.Extras, next.ChangedAt, next.Generation = level, nil, now, cur.Generation+1
	return next, nil
}

func Begin(cur *Record, s Start, now time.Time) (Record, bool, error) {
	if s.By.Kind != ByPerson {
		return Record{}, false, ErrNotPerson
	}
	s.Level = StartLevel(cur, s.Level, now)
	if !slices.Contains(Available, s.Level) {
		return Record{}, false, fmt.Errorf("%w: %q (available now: %s)", ErrLevel, s.Level, strings.Join(Available, ", "))
	}
	extras, err := ParseExtras(StartExtras(cur, s.Level, s.Extras, now))
	switch {
	case err != nil:
		return Record{}, false, err
	case s.Level != Extended && len(extras) > 0:
		return Record{}, false, ErrExtraLevel
	case s.Level == Extended && len(extras) == 0:
		return Record{}, false, ErrNoExtra
	case s.Level == Extended && s.By.Check != CheckPresence:
		return Record{}, false, ErrPresence
	}
	if len(s.Scope) == 0 || len(s.Scope) > MaxScopes {
		return Record{}, false, ErrScope
	}
	every := s.Digest
	if every == "" {
		every = DefaultDigest
	}
	if !slices.Contains(DigestCadences, every) {
		return Record{}, false, ErrDigest
	}
	scope := make([]string, 0, len(s.Scope))
	for _, raw := range s.Scope {
		kind, name, err := ParseScope(raw)
		if err != nil {
			return Record{}, false, err
		}
		if v := kind + ":" + name; !slices.Contains(scope, v) {
			scope = append(scope, v)
		}
	}
	slices.Sort(scope)
	var projects []Project
	for _, v := range scope {
		kind, name, _ := ParseScope(v)
		if kind != ScopeProject {
			continue
		}
		p, ok := Record{Projects: s.Projects}.project(name)
		if !ok || !keyPattern.MatchString(p.Key) {
			return Record{}, false, fmt.Errorf("%w: %s", ErrProject, name)
		}
		projects = append(projects, Project{Name: name, Key: p.Key})
	}
	limit := MaxFor(s.Level)
	span, open := limit, DefaultCeiling
	fromTelegram := s.By.Check == CheckTelegram
	if fromTelegram {
		if !slices.Contains([]string{Quiet, Routine}, s.Level) {
			return Record{}, false, ErrPresence
		}
		limit, open = min(limit, TelegramMax), TelegramDefault
		span = limit
		if s.For <= 0 && s.Until.IsZero() {
			span = TelegramDefault
		}
	}
	until := s.Until
	if s.For > 0 {
		until = now.Add(s.For)
	}
	if !until.IsZero() {
		if !until.After(now.Add(MinFor - time.Second)) {
			return Record{}, false, ErrUntil
		}
		if until.Sub(now) > limit {
			return Record{}, false, fmt.Errorf("%w: at most %s at %s", ErrTooLong, limit, s.Level)
		}
	}
	next := Record{Version: Version, ID: s.ID, Scope: scope, Projects: projects, Level: s.Level, Extras: extras, Since: now, Until: until, By: s.By, ChangedAt: now, Digest: &Digest{Every: every}, Generation: 1}
	extending := cur != nil && cur.Active()
	var kept []LoopAtStart
	if extending {
		if _, _, lapsed := cur.Lapse(now); !lapsed {
			next.ID, next.Since, next.Generation, next.TelegramAt = cur.ID, cur.Since, cur.Generation+1, cur.TelegramAt
			if fromTelegram {
				next.By = cur.By
				if cur.By.Check != CheckTelegram {
					span = MaxFor(s.Level)
				}
			}
			next.Changes = changed(*cur, next.Level, next.Extras, ByPerson, now)
			if next.sameScope(*cur) {
				kept = cur.Loops
			}
			if cur.Forwards != nil {
				f := *cur.Forwards
				next.Forwards = &f
			}
			if cur.Digest != nil {
				next.Digest.Sent, next.Digest.LastAt, next.Digest.Held = cur.Digest.Sent, cur.Digest.LastAt, cur.Digest.Held
				if s.Digest == "" {
					next.Digest.Every = cur.Digest.Every
				}
			}
		} else {
			extending = false
		}
	}
	if !extending && cur != nil && cur.Digest != nil && cur.EndedBy != EndPerson {
		next.Digest.Held = cur.Digest.Held
	}
	if !extending && !ValidID(next.ID) {
		return Record{}, false, errors.New("a new away state needs an id")
	}
	next.Loops = next.listLoops(kept, s.Loops)
	next.Version = next.format()
	next.Ceiling = now.Add(min(open, limit))
	if !next.Until.IsZero() {
		next.Ceiling = next.Until
	}
	if next.Ceiling.Sub(next.Since) > span {
		next.Ceiling = next.Since.Add(span)
		if fromTelegram && !next.Until.IsZero() {
			next.Until = next.Ceiling
		}
		if !next.Until.IsZero() && next.Until.After(next.Ceiling) {
			return Record{}, false, fmt.Errorf("%w: this absence began at %s, and %s is the most at %s", ErrTooLong, next.Since.Local().Format("15:04"), span, s.Level)
		}
	}
	if fromTelegram && extending && next.End().Before(cur.End()) {
		next.Until, next.Ceiling = cur.Until, cur.Ceiling
	}
	if !next.Ceiling.After(now) {
		return Record{}, false, fmt.Errorf("%w: this absence began at %s, and %s is the most at %s; run looptender back first", ErrTooLong, next.Since.Local().Format("2006-01-02 15:04"), span, s.Level)
	}
	if fromTelegram {
		next.TelegramAt = now
	}
	return next, extending, nil
}

func Finish(cur Record, endedBy string, at time.Time) (Record, bool) {
	if !cur.Active() || !validEnd(endedBy) {
		return cur, false
	}
	next := cur
	next.EndedAt, next.EndedBy, next.ChangedAt, next.Generation = at, endedBy, at, cur.Generation+1
	if next.EndedAt.Before(next.Since) {
		next.EndedAt = next.Since
	}
	return next, true
}
