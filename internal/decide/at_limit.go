package decide

import "slices"

type LimitRoute struct {
	ID       string
	Provider string
	Model    string
	Enter    string
	Disabled bool
}

type LimitFacts struct {
	Stopped        bool
	Held           bool
	List           string
	ListUnreadable bool
	FailoverOn     []string
	Provider       string
	Routes         []LimitRoute
	Healthy        []string
	Meets          bool
	Skipped        int
	SwitchAt       float64
	Reserve        int
	Router         bool
}

type AtLimitKind string

const (
	AtLimitNext    AtLimitKind = "next"
	AtLimitWaits   AtLimitKind = "waits"
	AtLimitHeld    AtLimitKind = "held"
	AtLimitStopped AtLimitKind = "stopped"
)

const (
	AtLimitWhyHandoffOff    = "handoff_off"
	AtLimitWhyNoList        = "no_list"
	AtLimitWhyListEmpty     = "list_empty"
	AtLimitWhyListUnread    = "list_unreadable"
	AtLimitWhyAllOff        = "all_off"
	AtLimitWhyNotHere       = "not_usable_here"
	AtLimitWhyNoneReady     = "none_ready"
	AtLimitWhyTooFewReady   = "too_few_ready"
	AtLimitEarlySwitchAt    = "switch_at"
	AtLimitEarlyReserve     = "reserve"
	enterNewConversation    = "new_conversation"
	atLimitPercent          = 100
	atLimitSwitchAtFraction = 1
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
	switch {
	case f.Stopped:
		return AtLimit{Kind: AtLimitStopped}
	case f.Held:
		return AtLimit{Kind: AtLimitHeld}
	}
	out := AtLimit{Kind: AtLimitWaits, Router: f.Router}
	handoff := slices.Contains(f.FailoverOn, string(ErrRateLimit))
	next, why := readyRoute(f)
	early, at := "", 0
	if why == "" {
		early, at = earlyMove(f)
	}
	switch {
	case why != "":
		out.Why = why
		if !handoff && (why == AtLimitWhyNoneReady || why == AtLimitWhyTooFewReady) {
			out.Why = AtLimitWhyHandoffOff
		}
	case !handoff && early == "":
		out.Why = AtLimitWhyHandoffOff
	default:
		out.Kind, out.Route, out.Early, out.EarlyAt = AtLimitNext, next, early, at
		out.OtherProvider = f.Provider != "" && next.Provider != "" && next.Provider != f.Provider
		out.NewConversation = next.Enter == enterNewConversation
		if !handoff {
			out.Why = AtLimitWhyHandoffOff
		}
	}
	return out
}

func readyRoute(f LimitFacts) (LimitRoute, string) {
	if why := noRouteWhy(f); why != "" {
		return LimitRoute{}, why
	}
	if !f.Meets || len(f.Healthy) == 0 {
		if len(f.Healthy) > 0 {
			return LimitRoute{}, AtLimitWhyTooFewReady
		}
		return LimitRoute{}, AtLimitWhyNoneReady
	}
	for _, r := range f.Routes {
		if r.ID == f.Healthy[0] && !r.Disabled {
			return r, ""
		}
	}
	return LimitRoute{}, AtLimitWhyNoneReady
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
	case f.Skipped > 0:
		return AtLimitWhyNotHere
	}
	return AtLimitWhyListEmpty
}

func earlyMove(f LimitFacts) (string, int) {
	at, why := 0, ""
	if f.SwitchAt > 0 && f.SwitchAt < atLimitSwitchAtFraction {
		at, why = int(f.SwitchAt*atLimitPercent+0.5), AtLimitEarlySwitchAt
	}
	if f.Reserve > 0 && f.Reserve < atLimitPercent {
		if r := atLimitPercent - f.Reserve; why == "" || r < at {
			at, why = r, AtLimitEarlyReserve
		}
	}
	return why, at
}
