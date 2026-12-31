package decide

import (
	"sort"
	"time"
)

type LaneFacts struct {
	Verified        bool
	Errored         bool
	Queued          int
	InputKnown      bool
	WaitingOnPerson bool
	ClassKnown      bool
	Class           ErrorClass
	Retrying        bool
	ResetsAt        time.Time
	Window          LimitWindow
	TurnModel       string
}

type LaneVerdict string

const (
	LaneRetry         LaneVerdict = "retry"
	LaneUnverified    LaneVerdict = "unverified"
	LaneNotInError    LaneVerdict = "not_in_error"
	LaneQueued        LaneVerdict = "queued"
	LaneWaitingPerson LaneVerdict = "waiting_on_person"
	LaneRateLimited   LaneVerdict = "rate_limit"
	LaneAuth          LaneVerdict = "auth"
	LaneDeclined      LaneVerdict = "declined"
	LaneRetrying      LaneVerdict = "provider_retrying"
	LaneUnknown       LaneVerdict = "unknown"
)

func LaneVerdictFor(f LaneFacts) LaneVerdict {
	switch {
	case !f.Verified:
		return LaneUnverified
	case !f.Errored:
		return LaneNotInError
	case f.Queued > 0:
		return LaneQueued
	case !f.InputKnown || f.WaitingOnPerson:
		return LaneWaitingPerson
	case !f.ClassKnown:
		return LaneUnknown
	case f.Class == ErrRateLimit:
		return LaneRateLimited
	case f.Class == ErrAuth:
		return LaneAuth
	case f.Class == ErrRestricted:
		return LaneDeclined
	case f.Retrying:
		return LaneRetrying
	}
	switch f.Class {
	case ErrNetwork, ErrOverloaded, ErrUnknown, ErrNone, "", ErrRefused:
		return LaneRetry
	}
	return LaneUnknown
}

type Lane struct {
	Hash        string
	SeenWorking bool
	Attempts    int
	LastAt      time.Time
	LookedAt    time.Time
	GivenUp     bool
	NoOps       int
	DayRetries  int
	Deferred    bool
}

type LaneLimits struct {
	MaxPerCheck int
	MaxAttempts int
	Backoff     time.Duration
	EpisodeLeft int
	MaxNoOps    int
	MaxPerDay   int
}

type LanePlan struct {
	Try     []string
	GiveUp  []string
	Waiting int
}

func PlanLanes(lanes []Lane, now time.Time, lim LaneLimits) LanePlan {
	sorted := append([]Lane{}, lanes...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].Deferred != sorted[j].Deferred {
			return sorted[i].Deferred
		}
		return sorted[i].Hash < sorted[j].Hash
	})
	var p LanePlan
	for _, l := range sorted {
		if !l.SeenWorking || l.GivenUp {
			continue
		}
		spaced := l.Attempts == 0 || now.Sub(l.LastAt) >= lim.Backoff
		looked := !l.LookedAt.IsZero() && now.Sub(l.LookedAt) < lim.Backoff
		switch {
		case lim.MaxNoOps > 0 && l.NoOps >= lim.MaxNoOps:
			p.GiveUp = append(p.GiveUp, l.Hash)
		case l.Attempts >= lim.MaxAttempts || (lim.MaxPerDay > 0 && l.DayRetries >= lim.MaxPerDay):
			if spaced {
				p.GiveUp = append(p.GiveUp, l.Hash)
			}
		case !spaced || looked:
			p.Waiting++
		case lim.EpisodeLeft <= 0:
			p.GiveUp = append(p.GiveUp, l.Hash)
		case len(p.Try) >= lim.MaxPerCheck || len(p.Try) >= lim.EpisodeLeft:
			p.Waiting++
		default:
			p.Try = append(p.Try, l.Hash)
		}
	}
	return p
}

func LanesAllowed(a Action, session State, inWindow, sessionWaitingOnPerson bool) bool {
	if !inWindow || sessionWaitingOnPerson {
		return false
	}
	if session != Idle && session != Active && session != Error {
		return false
	}
	switch a {
	case None, Wake, Nudge, Reprompt:
		return true
	}
	return false
}
