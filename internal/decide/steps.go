package decide

import "time"

type StepChecks struct {
	LastAt   time.Time
	ResetsAt time.Time
	Failed   int
	Declined bool
}

func LimitNeedsAStep(o Observation, now time.Time, waitIfResetWithin time.Duration, refusalStreak int) bool {
	if o.State != Error || o.ErrorClass != ErrRateLimit || refusalStreak > 0 {
		return false
	}
	return !o.ResetsAt.After(now) || o.ResetsAt.Sub(now) > waitIfResetWithin
}

func StepRecheckDue(p ReturnPolicy, c StepChecks, now time.Time) bool {
	switch {
	case c.Declined:
		return false
	case c.LastAt.IsZero() || c.Failed == 0:
		return true
	case c.ResetsAt.After(c.LastAt) && !now.Before(c.ResetsAt):
		return true
	}
	return !now.Before(c.LastAt.Add(ReturnBackoff(p, c.Failed)))
}

func FirstStepDue(p ReturnPolicy, onRouteSince time.Time, r ReturnRoute, now time.Time) bool {
	if r.Skip != "" || ReserveBlocksReturn(r.Reserve) {
		return false
	}
	left := r.LeftAt
	if left.IsZero() {
		left = onRouteSince
	}
	checks := StepChecks{LastAt: left, ResetsAt: r.ResetsAt, Failed: 1}
	if r.LastTry.After(left) {
		checks.LastAt, checks.Failed = r.LastTry, max(r.Failed, 1)
	}
	return StepRecheckDue(p, checks, now)
}

const StepRestingReason = "left at a limit a short time ago, and its check cannot see limits"

func CheckSeesLimits(kind string) bool {
	return kind == "claude" || kind == "codex" || kind == "antigravity"
}

func StepRested(p ReturnPolicy, r ReturnRoute, now time.Time) bool {
	return r.LeftAt.IsZero() || StepRecheckDue(p, StepChecks{LastAt: r.LeftAt, ResetsAt: r.ResetsAt, Failed: 1}, now)
}
