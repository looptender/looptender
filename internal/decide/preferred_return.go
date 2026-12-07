package decide

import "time"

type ReturnRoute struct {
	ID       string
	Skip     string
	LeftAt   time.Time
	ResetsAt time.Time
	Failed   int
	LastTry  time.Time
	Reserve  ReturnReserve
}

type ReturnPolicy struct {
	MinAfter        time.Duration
	RetryEvery      time.Duration
	RetryMax        time.Duration
	MinOnRoute      time.Duration
	MaxProbesPerDay int
	Early           bool
}

type ReturnInput struct {
	Now           time.Time
	OnRouteSince  time.Time
	ProbesLastDay int
	Routes        []ReturnRoute
	Policy        ReturnPolicy
}

type ReturnChoice struct {
	ID     string
	Reason string
	NextAt time.Time
	Capped bool
}

const (
	ReturnMinOnRoute = "minimum time on the current route not reached"
	ReturnCapped     = "daily switch-back probe cap reached"
	ReturnNotDue     = "no more preferred route is due a probe"
	ReturnNone       = "no more preferred route can be returned to"
)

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

func ReturnDue(p ReturnPolicy, onRouteSince time.Time, r ReturnRoute) time.Time {
	left := r.LeftAt
	if left.IsZero() {
		left = onRouteSince
	}
	if reserveClearedAfterLeft(r.Reserve, left) {
		due := left
		if r.Failed > 0 && !r.LastTry.IsZero() {
			retry := r.LastTry.Add(ReturnBackoff(p, r.Failed))
			if retry.After(due) {
				due = retry
			}
		}
		return due
	}
	due := left.Add(p.MinAfter)
	if !r.ResetsAt.IsZero() && (!p.Early || r.ResetsAt.Before(due)) {
		due = r.ResetsAt
	}
	if r.Failed > 0 && !r.LastTry.IsZero() {
		retry := r.LastTry.Add(ReturnBackoff(p, r.Failed))
		if !r.ResetsAt.IsZero() && r.ResetsAt.After(r.LastTry) && r.ResetsAt.Before(retry) {
			retry = r.ResetsAt
		}
		if retry.After(due) {
			due = retry
		}
	}
	return due
}

func ChooseReturn(in ReturnInput) ReturnChoice {
	p := in.Policy
	if p.MinOnRoute > 0 && !in.OnRouteSince.IsZero() && in.Now.Before(in.OnRouteSince.Add(p.MinOnRoute)) {
		return ReturnChoice{Reason: ReturnMinOnRoute, NextAt: in.OnRouteSince.Add(p.MinOnRoute)}
	}
	var next time.Time
	usable := false
	for _, r := range in.Routes {
		if r.Skip != "" || ReserveBlocksReturn(r.Reserve) {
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
