package decide

import "time"

// Return to the most preferred available route (P3).
//
// A loop that a handoff moved down its route list returns to the highest
// route above it that is available now: the primary, or a fallback that
// comes before the current one. ChooseReturn only decides which route, if
// any, the check should spend one exact probe on. The supervisor probes it
// and moves only on a pass, only between turns and only with no lane
// working; those gates stay in Decide.

// ReturnRoute is one route above the loop's current one. Routes are passed
// most preferred first.
type ReturnRoute struct {
	ID string
	// Skip says why the route cannot be returned to, such as disabled or a
	// route that would start a new conversation. Empty when it can.
	Skip string
	// LeftAt is when a handoff moved the loop off this route; zero when the
	// loop was never on it in this episode, in which case the time the loop
	// arrived on its current route stands in.
	LeftAt time.Time
	// ResetsAt is the reset the provider reported when the loop left the
	// route; zero when none was reported.
	ResetsAt time.Time
	// Failed counts this route's failed return probes since the loop left
	// it; LastTry is the latest return probe or brief of this route.
	Failed  int
	LastTry time.Time
}

// ReturnPolicy is the configured switch-back timing.
type ReturnPolicy struct {
	// MinAfter: the earliest probe after leaving a route that reported no
	// reset time.
	MinAfter time.Duration
	// RetryEvery is the wait after the first failed probe of a route; each
	// further failure doubles it, up to RetryMax.
	RetryEvery time.Duration
	RetryMax   time.Duration
	// MinOnRoute: no return until the loop has been on its current route
	// this long.
	MinOnRoute time.Duration
	// MaxProbesPerDay caps return probes over any 24 hours, across routes.
	// 0 means no cap.
	MaxProbesPerDay int
	// Early probes a route before its reported reset, from MinAfter on, so
	// a limit lifted early is noticed.
	Early bool
}

// ReturnInput is everything ChooseReturn reads.
type ReturnInput struct {
	Now time.Time
	// OnRouteSince is when the loop arrived on its current route.
	OnRouteSince time.Time
	// ProbesLastDay counts return probes in the 24 hours before Now.
	ProbesLastDay int
	Routes        []ReturnRoute
	Policy        ReturnPolicy
}

// ReturnChoice is the route to probe now, or why there is none.
type ReturnChoice struct {
	ID     string // "" when nothing is probed on this check
	Reason string
	// NextAt is the earliest a probe could become due, when one is known.
	NextAt time.Time
	Capped bool // the daily probe cap stopped it
}

// Reasons for no return probe on this check.
const (
	ReturnMinOnRoute = "minimum time on the current route not reached"
	ReturnCapped     = "daily switch-back probe cap reached"
	ReturnNotDue     = "no more preferred route is due a probe"
	ReturnNone       = "no more preferred route can be returned to"
)

// ReturnBackoff is the wait after a route's failed-th failed probe:
// RetryEvery, doubling with each further failure, never above RetryMax.
func ReturnBackoff(p ReturnPolicy, failed int) time.Duration {
	if failed <= 0 {
		return 0
	}
	d := p.RetryEvery
	for i := 1; i < failed; i++ {
		if p.RetryMax > 0 && d >= p.RetryMax {
			break
		}
		d *= 2
	}
	if p.RetryMax > 0 && d > p.RetryMax {
		d = p.RetryMax
	}
	return d
}

// ReturnDue is the earliest a return probe of r may run.
func ReturnDue(p ReturnPolicy, onRouteSince time.Time, r ReturnRoute) time.Time {
	left := r.LeftAt
	if left.IsZero() {
		left = onRouteSince
	}
	due := left.Add(p.MinAfter)
	if !r.ResetsAt.IsZero() && (!p.Early || r.ResetsAt.Before(due)) {
		// Without Early a reported reset is the answer, as before P3.
		due = r.ResetsAt
	}
	if r.Failed > 0 && !r.LastTry.IsZero() {
		retry := r.LastTry.Add(ReturnBackoff(p, r.Failed))
		// A reported reset that passes after the last failed probe is new
		// evidence: it is probed then, whatever the backoff has grown to.
		if !r.ResetsAt.IsZero() && r.ResetsAt.After(r.LastTry) && r.ResetsAt.Before(retry) {
			retry = r.ResetsAt
		}
		if retry.After(due) {
			due = retry
		}
	}
	return due
}

// ChooseReturn picks at most one route to probe on this check: the most
// preferred route that can be returned to and is due. A more preferred
// route that is not yet due does not block a less preferred one that is.
func ChooseReturn(in ReturnInput) ReturnChoice {
	p := in.Policy
	if p.MinOnRoute > 0 && !in.OnRouteSince.IsZero() && in.Now.Before(in.OnRouteSince.Add(p.MinOnRoute)) {
		return ReturnChoice{Reason: ReturnMinOnRoute, NextAt: in.OnRouteSince.Add(p.MinOnRoute)}
	}
	var next time.Time
	usable := false
	for _, r := range in.Routes {
		if r.Skip != "" {
			continue
		}
		usable = true
		due := ReturnDue(p, in.OnRouteSince, r)
		if !in.Now.Before(due) {
			if p.MaxProbesPerDay > 0 && in.ProbesLastDay >= p.MaxProbesPerDay {
				return ReturnChoice{Reason: ReturnCapped, Capped: true}
			}
			return ReturnChoice{ID: r.ID, Reason: "route " + r.ID + " is due a probe"}
		}
		if next.IsZero() || due.Before(next) {
			next = due
		}
	}
	if !usable {
		return ReturnChoice{Reason: ReturnNone}
	}
	return ReturnChoice{Reason: ReturnNotDue, NextAt: next}
}
