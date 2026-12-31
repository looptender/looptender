package nativelane

import (
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/adapter/runner"
)

const (
	ScopePending = "pending"
	ScopeRetry   = "retry"
	ScopeSpent   = "spent"
)

type ClaudeScope struct {
	Lane     Lane
	Families []string
	Until    time.Time
	Current  func() bool
}

func (s *ClaudeScope) Apply(l Lane, now time.Time) Lane {
	if s == nil || l.Limit == nil || s.Lane.Limit == nil || l.Limit.Final || l.Limit.Scope == "" || l.Limit.Scope != s.Lane.Limit.Scope ||
		l.ID != s.Lane.ID || l.SessionID != s.Lane.SessionID || l.MoveLogin != s.Lane.MoveLogin || l.MoveSettings != s.Lane.MoveSettings ||
		!l.Limit.Turn.Equal(s.Lane.Limit.Turn) || l.Limit.Model != s.Lane.Limit.Model ||
		!s.Until.After(now) || s.Current == nil || !s.Current() || !validFamilies(s.Families, l.Limit.Model) ||
		!slices.ContainsFunc(s.Families, func(f string) bool { return strings.Contains(strings.ToLower(l.Limit.Model), f) }) {
		return l
	}
	limit := *l.Limit
	limit.AllModels = false
	limit.Scope = ""
	limit.Families = s.Families
	l.Limit = &limit
	return l
}

func (l Lane) CanReadClaudeScope(dir string) bool {
	if l.Limit == nil || l.Limit.Final || l.Limit.Scope != ScopePending && l.Limit.Scope != ScopeRetry || RecordStatus(dir, l.ID).Reason != WritePending {
		return false
	}
	turn := runner.Dir(TurnDir(dir, l.ID))
	st, err := turn.Status()
	if err != nil || !st.Record.StartedAt.Equal(l.Limit.Turn) || turn.ResetPending() {
		return false
	}
	session, err := turn.InspectSession()
	keys, ok := runner.LimitedTurnWindows(st, l.Adapter, l.SessionID)
	return err == nil && session == l.SessionID && ok && len(keys) == 0
}

func ClaimClaudeScope(dir string, lanes []Lane) error {
	return update(dir, func(f *File) (bool, error) {
		for i, l := range lanes {
			idx := slices.IndexFunc(f.Lanes, func(stored Lane) bool { return stored.ID == l.ID })
			if idx < 0 || !reflect.DeepEqual(l, f.Lanes[idx]) || !l.CanReadClaudeScope(dir) {
				return false, ErrMoveHeld
			}
			limit := *l.Limit
			if limit.Scope == ScopePending {
				limit.Scope = ScopeRetry
			} else {
				limit.Scope = ScopeSpent
			}
			f.Lanes[idx].Limit = &limit
			lanes[i] = f.Lanes[idx]
		}
		return len(lanes) > 0, nil
	})
}
