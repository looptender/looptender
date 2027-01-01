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

const LimitPassedReason = "the limit this route waited for has reset; trying it again before any other route"

func LimitWaitedOut(o Observation, lastSendAt, now time.Time) bool {
	return o.State == Error && o.ErrorClass == ErrRateLimit && !o.ResetsAt.IsZero() && !o.ResetsAt.After(now) && lastSendAt.Before(o.ResetsAt)
}

func ResetFromCheck(r ReturnRoute, onRouteSince, checkedAt, resetsAt time.Time) time.Time {
	left := r.LeftAt
	if left.IsZero() {
		left = onRouteSince
	}
	if checkedAt.Before(r.LastTry) || checkedAt.Before(left) || !resetsAt.After(checkedAt) {
		return r.ResetsAt
	}
	return resetsAt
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
	if r.Skip != "" || ReserveBlocksReturn(r.Reserve) || r.ResetsAt.After(now) {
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

const StepLaterReason = "no other step of the list can take over yet; the next one is checked again later"

const StepTryReason = "no other step of the list can take over yet; trying the current one again"

type StepWait struct {
	Target string    `json:"target"`
	Since  time.Time `json:"since"`
	Tries  int       `json:"tries,omitempty"`
	LastAt time.Time `json:"lastAt,omitzero"`
}

func (w StepWait) last() time.Time {
	if w.LastAt.After(w.Since) {
		return w.LastAt
	}
	return w.Since
}

func (w StepWait) NextTry(p ReturnPolicy) time.Time {
	return w.last().Add(ReturnBackoff(p, w.Tries+1))
}

func (w StepWait) TryDue(p ReturnPolicy, resetsAt, now time.Time) bool {
	return StepRecheckDue(p, StepChecks{LastAt: w.last(), ResetsAt: resetsAt, Failed: w.Tries + 1}, now)
}

func LimitWaitOver(o Observation) bool {
	switch o.State {
	case Idle:
		return !o.IdleUsageLimit
	case Error:
		return o.ErrorClass != ErrRateLimit
	}
	return false
}

const StepRestingReason = "left at a limit a short time ago"

const LimitLeaveMemory = 24 * time.Hour

type LimitLeave struct {
	At       time.Time `json:"at"`
	ResetsAt time.Time `json:"resetsAt,omitzero"`
	Times    int       `json:"times"`
	Route    string    `json:"route,omitempty"`
}

func (l LimitLeave) Again(at, resetsAt time.Time, route string) LimitLeave {
	next := LimitLeave{At: at, ResetsAt: resetsAt, Times: 1, Route: route}
	if l.Route == route && !l.At.IsZero() && at.Sub(l.At) < LimitLeaveMemory {
		next.Times += l.Times
	}
	return next
}

func StepRested(p ReturnPolicy, l LimitLeave, now time.Time) bool {
	return l.At.IsZero() || StepRecheckDue(p, StepChecks{LastAt: l.At, ResetsAt: l.ResetsAt, Failed: max(l.Times, 1)}, now)
}
