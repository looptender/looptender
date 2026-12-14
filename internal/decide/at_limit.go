package decide

import (
	"slices"
	"time"
)

type LimitRoute struct {
	ID        string
	Provider  string
	Model     string
	NewThread bool
	Disabled  bool
}

type LimitFacts struct {
	Control           Control
	List              string
	ListUnreadable    bool
	FailoverOn        []string
	WaitIfResetWithin time.Duration
	Provider          string
	Routes            []LimitRoute
	SameGroup         int
	Healthy           []string
	Meets             bool
	Skipped           int
	SwitchAt          float64
	Reserve           float64
	Reading           bool
	NewThreadsUsed    int
	NewThreadsMax     int
	NewThreadPending  bool
	Router            bool
}

type AtLimitKind string

const (
	AtLimitNext    AtLimitKind = "next"
	AtLimitWaits   AtLimitKind = "waits"
	AtLimitHolds   AtLimitKind = "holds"
	AtLimitHeld    AtLimitKind = "held"
	AtLimitStopped AtLimitKind = "stopped"
)

const (
	AtLimitWhyHandoffOff     = "handoff_off"
	AtLimitWhyNoList         = "no_list"
	AtLimitWhyListEmpty      = "list_empty"
	AtLimitWhyListUnread     = "list_unreadable"
	AtLimitWhyAllOff         = "all_off"
	AtLimitWhyNotHere        = "not_usable_here"
	AtLimitWhySameGroup      = "same_group"
	AtLimitWhyNoneReady      = "none_ready"
	AtLimitWhyTooFewReady    = "too_few_ready"
	AtLimitWhyNewThreadCap   = "new_thread_cap"
	AtLimitWhyNewThreadOpen  = "new_thread_pending"
	AtLimitWhyCompleted      = "completed"
	AtLimitWhyDisabled       = "disabled"
	AtLimitEarlySwitchAt     = "switch_at"
	AtLimitEarlyReserve      = "reserve"
	atLimitPercent           = 100
	atLimitHypotheticalReset = 24 * time.Hour
	atLimitReadingAge        = time.Hour
)

type AtLimit struct {
	Kind            AtLimitKind
	Why             string
	Route           LimitRoute
	OtherProvider   bool
	NewConversation bool
	Early           string
	EarlyAt         int
	Router          bool
}

func NextAtLimit(f LimitFacts) AtLimit {
	at := Decide(limitInput(f))
	if at.Action != Handoff {
		switch c := f.Control; {
		case c.Stop:
			return AtLimit{Kind: AtLimitStopped}
		case !c.Enabled:
			return AtLimit{Kind: AtLimitStopped, Why: AtLimitWhyDisabled}
		case c.Paused, c.AwaitingUser:
			return AtLimit{Kind: AtLimitHeld}
		case c.Completed:
			return AtLimit{Kind: AtLimitStopped, Why: AtLimitWhyCompleted}
		}
	}
	out := AtLimit{Kind: AtLimitWaits, Router: f.Router}
	early, earlyAt := earlyMove(f)
	if at.Action != Handoff && early == "" {
		out.Why = waitWhy(f)
		return out
	}
	next, why := gatedRoute(f)
	if why != "" {
		out.Kind, out.Why = AtLimitHolds, why
		return out
	}
	out.Kind, out.Route, out.Early, out.EarlyAt = AtLimitNext, next, early, earlyAt
	out.OtherProvider = f.Provider != "" && next.Provider != "" && next.Provider != f.Provider
	out.NewConversation = next.NewThread
	if at.Action != Handoff {
		out.Why = waitWhy(f)
	}
	return out
}

func limitInput(f LimitFacts) Input {
	return Input{
		Control:      f.Control,
		InWindow:     true,
		MaxReprompts: 1,
		Obs:          Observation{State: Error, ErrorClass: ErrRateLimit},
		Failover: Failover{
			Eligible:          slices.Contains(f.FailoverOn, string(ErrRateLimit)),
			Available:         f.Meets && len(f.Healthy) > 0,
			ResetIn:           max(atLimitHypotheticalReset, f.WaitIfResetWithin+time.Hour),
			WaitIfResetWithin: f.WaitIfResetWithin,
		},
	}
}

func earlyMove(f LimitFacts) (string, int) {
	if !f.Reading {
		return "", 0
	}
	idle := limitInput(f)
	idle.Obs = Observation{State: Idle}
	why, at := "", 0
	if f.SwitchAt > 0 && f.SwitchAt < 1 {
		in := idle
		in.QuotaSwitch = QuotaSwitch{Threshold: f.SwitchAt, ReadingAvailable: true, HighestUsed: f.SwitchAt, MaxAge: atLimitReadingAge}
		if d := Decide(in); d.Action == Handoff && d.QuotaSwitch {
			why, at = AtLimitEarlySwitchAt, percentBelow(f.SwitchAt)
		}
	}
	if f.Reserve > 0 && f.Reserve < 1 {
		in := idle
		in.PersonalReserve = PersonalReserve{Reserve: f.Reserve, ReadingAvailable: true, HighestUsed: 1 - f.Reserve, MaxAge: atLimitReadingAge}
		if d := Decide(in); d.Action == Handoff {
			if r := percentBelow(1 - f.Reserve); why == "" || r < at {
				why, at = AtLimitEarlyReserve, r
			}
		}
	}
	return why, at
}

func percentBelow(fraction float64) int {
	return max(1, min(atLimitPercent-1, int(fraction*atLimitPercent+1e-9)))
}

func gatedRoute(f LimitFacts) (LimitRoute, string) {
	if f.NewThreadPending {
		return LimitRoute{}, AtLimitWhyNewThreadOpen
	}
	capped := false
	for _, id := range f.Healthy {
		for _, r := range f.Routes {
			if r.ID != id || r.Disabled {
				continue
			}
			if r.NewThread && NewThreadGate(f.NewThreadsUsed, f.NewThreadsMax, 0, 0, false) == NewThreadCapped {
				capped = true
				continue
			}
			return r, ""
		}
	}
	if capped {
		return LimitRoute{}, AtLimitWhyNewThreadCap
	}
	return LimitRoute{}, AtLimitWhyNoneReady
}

func waitWhy(f LimitFacts) string {
	if why := noRouteWhy(f); why != "" {
		return why
	}
	if !slices.Contains(f.FailoverOn, string(ErrRateLimit)) {
		return AtLimitWhyHandoffOff
	}
	if len(f.Healthy) > 0 {
		return AtLimitWhyTooFewReady
	}
	return AtLimitWhyNoneReady
}

func noRouteWhy(f LimitFacts) string {
	switch {
	case f.ListUnreadable:
		return AtLimitWhyListUnread
	case f.List == "" || f.List == "none":
		return AtLimitWhyNoList
	}
	on := 0
	for _, r := range f.Routes {
		if !r.Disabled {
			on++
		}
	}
	switch {
	case on > 0:
		return ""
	case len(f.Routes) > 0:
		return AtLimitWhyAllOff
	case f.SameGroup > 0:
		return AtLimitWhySameGroup
	case f.Skipped > 0:
		return AtLimitWhyNotHere
	}
	return AtLimitWhyListEmpty
}
