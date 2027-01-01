package sessionpipe

import (
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
)

func SavedReset(target config.Sessionpipe, dir string, now time.Time) (resetsAt time.Time, passed bool) {
	if target.LimitsFile == "" {
		return time.Time{}, false
	}
	a := New(target, dir)
	a.CheckAt(now)
	s := a.loadLimits()
	if resetsAt, _ = s.spent(now); !resetsAt.IsZero() {
		return resetsAt, false
	}
	return time.Time{}, s.resetPassed(now)
}

func (s limitsState) resetPassed(now time.Time) bool {
	passed := false
	for _, w := range s.Windows {
		switch {
		case w.UsedPercent < 100:
		case w.ResetsAt.IsZero() || w.ResetsAt.After(now):
			return false
		case w.ResetsAt.After(s.ErrorAt):
			passed = true
		}
	}
	return passed
}

func (s limitsState) endedAtLimit() time.Time {
	if s.ErrorClass != string(decide.ErrRateLimit) {
		return time.Time{}
	}
	return s.ErrorAt
}

func (r askRecord) usedLimit() time.Time {
	if r.Outcome == "refused" {
		return time.Time{}
	}
	return r.LimitAt
}

func LimitReset(target config.Sessionpipe, dir string, now time.Time) decide.ObservedReset {
	if target.LimitsFile == "" {
		return decide.ObservedResetNone
	}
	a := New(target, dir)
	a.CheckAt(now)
	s := a.loadLimits()
	limit := s.endedAtLimit()
	if limit.IsZero() || !s.resetPassed(now) {
		return decide.ObservedResetNone
	}
	mu := askLock(dir)
	mu.Lock()
	defer mu.Unlock()
	r, err := a.readAsk()
	if err != nil {
		return decide.ObservedResetUnreadable
	}
	if r.usedLimit().Equal(limit) {
		return decide.ObservedResetUsed
	}
	return decide.ObservedResetDue
}
