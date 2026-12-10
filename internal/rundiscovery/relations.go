package rundiscovery

import (
	"regexp"
	"strings"
	"time"
)

var (
	registrationID = regexp.MustCompile(`^loop_[0-9a-f]{32}$`)
	token          = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:@-]{0,127}$`)
)

type RoutineRef struct {
	Source     string
	Routine    string
	Invocation string
}

func (r RoutineRef) valid() bool {
	return token.MatchString(r.Source) && token.MatchString(r.Routine) && (r.Invocation == "" || token.MatchString(r.Invocation))
}

func (r RoutineRef) validOrZero() bool { return r == (RoutineRef{}) || r.valid() }

type SessionRef struct {
	Provider string
	ID       string
}

func (r SessionRef) valid() bool { return token.MatchString(r.Provider) && token.MatchString(r.ID) }

type LinkKind string

const (
	SessionLink    LinkKind = "session"
	GoalLink       LinkKind = "goal"
	InvocationLink LinkKind = "invocation"
)

type Link struct {
	RunID      string
	Kind       LinkKind
	Session    SessionRef
	Goal       GoalRef
	Routine    RoutineRef
	AttemptID  string
	RecordedAt time.Time
}

func (l Link) Valid() bool {
	if !runID.MatchString(l.RunID) || l.RecordedAt.IsZero() {
		return false
	}
	var want Link
	want.RunID, want.Kind, want.RecordedAt = l.RunID, l.Kind, l.RecordedAt
	switch l.Kind {
	case SessionLink:
		if !l.Session.valid() || (l.AttemptID != "" && !attemptID.MatchString(l.AttemptID)) {
			return false
		}
		want.Session, want.AttemptID = l.Session, l.AttemptID
	case GoalLink:
		if l.Goal.ID == "" || !l.Goal.valid() {
			return false
		}
		want.Goal = l.Goal
	case InvocationLink:
		if !l.Routine.valid() {
			return false
		}
		want.Routine = l.Routine
	default:
		return false
	}
	return l == want
}

func Relate(s State, l Link) (Link, error) {
	if !s.Valid() || s.LoopID == "" || s.Current.ID == "" || l.RunID != s.Current.ID || !l.Valid() {
		return Link{}, ErrInvalid
	}
	if l.Kind == InvocationLink && s.Completed {
		return Link{}, ErrInvalid
	}
	return l, nil
}

func Sessions(run string, links []Link) []SessionRef {
	var out []SessionRef
	seen := map[SessionRef]bool{}
	for _, l := range links {
		if l.Kind != SessionLink || l.RunID != run || !l.Valid() || seen[l.Session] {
			continue
		}
		seen[l.Session] = true
		out = append(out, l.Session)
	}
	return out
}

type Registration struct {
	LoopID         string
	RegistrationID string
	RecordedAt     time.Time
}

func Register(s State, registration string, at time.Time) (Registration, error) {
	if !s.Valid() || s.LoopID == "" || !registrationID.MatchString(registration) || at.IsZero() {
		return Registration{}, ErrInvalid
	}
	return Registration{LoopID: s.LoopID, RegistrationID: registration, RecordedAt: at}, nil
}

func ParseRoutine(s string) (RoutineRef, error) {
	parts := strings.Split(s, "/")
	if len(parts) != 2 && len(parts) != 3 {
		return RoutineRef{}, ErrInvalid
	}
	r := RoutineRef{Source: parts[0], Routine: parts[1]}
	if len(parts) == 3 {
		if parts[2] == "" {
			return RoutineRef{}, ErrInvalid
		}
		r.Invocation = parts[2]
	}
	if !r.valid() {
		return RoutineRef{}, ErrInvalid
	}
	return r, nil
}
