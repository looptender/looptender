package main

import (
	"strconv"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/accountuse"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/supervise"
)

type studioAtLimit struct {
	Kind            string `json:"kind"`
	Why             string `json:"why,omitempty"`
	Route           string `json:"route,omitempty"`
	RouteID         string `json:"routeId,omitempty"`
	Provider        string `json:"provider,omitempty"`
	ProviderName    string `json:"providerName,omitempty"`
	OtherProvider   bool   `json:"otherProvider,omitempty"`
	NewConversation bool   `json:"newConversation,omitempty"`
	Early           string `json:"early,omitempty"`
	EarlyAt         int    `json:"earlyAt,omitempty"`
	Router          bool   `json:"router,omitempty"`
	Text            string `json:"text"`
	Detail          string `json:"detail"`
}

func atLimitFactsOf(cfg *config.Config, reg *health.Registry, controls *clientControls, now time.Time) *decide.LimitFacts {
	if cfg == nil {
		return nil
	}
	l := cfg.Loop
	f := &decide.LimitFacts{List: "none", ListUnreadable: cfg.RouteList.Unreadable, FailoverOn: append([]string(nil), l.Errors.FailoverOn...), Skipped: len(cfg.RouteList.Skipped)}
	if cfg.RouteList.Source != "" {
		f.List = cfg.RouteList.Source
	}
	if controls != nil {
		f.Stopped = controls.Stop || controls.Completed || !controls.Enabled
		f.Held = controls.Paused || controls.AwaitingUser
	}
	st, _ := state.Load(l.StateDir)
	target := st.Target()
	fb, _ := supervise.EffectiveRoutes(cfg, st)
	f.Provider, f.SwitchAt = l.Provider, l.SwitchAt
	group := l.Group
	if fb == nil {
		return f
	}
	if c, ok := fb.Find(target); ok && target != state.Primary {
		f.Provider, f.SwitchAt, group = c.Provider, c.SwitchAt, c.Group
	}
	for _, c := range fb.Candidates {
		if c.ID == target {
			continue
		}
		f.Routes = append(f.Routes, decide.LimitRoute{ID: c.ID, Provider: c.Provider, Model: c.Model(), Enter: routeEnter(l, c), Disabled: c.Disabled})
	}
	if reg != nil {
		s := health.Evaluate(fb, reg, now, target, group)
		f.Healthy, f.Meets = s.Healthy, s.Meets
	}
	return f
}

var studioAtLimitDetail = map[string]string{
	decide.AtLimitWhyHandoffOff:  "Handoff at a limit is off for this loop (errors.failover_on has no rate_limit).",
	decide.AtLimitWhyNoList:      "This loop has no other routes.",
	decide.AtLimitWhyListEmpty:   "Its route list has no routes.",
	decide.AtLimitWhyListUnread:  "The default route order cannot be read, so this loop has no other routes until it is repaired.",
	decide.AtLimitWhyAllOff:      "Every route in its list is turned off.",
	decide.AtLimitWhyNotHere:     "No route in its list can take this loop, for example a headless route for a BB thread.",
	decide.AtLimitWhyNoneReady:   "No other route passed its last check; it moves when one does.",
	decide.AtLimitWhyTooFewReady: "Fewer routes passed their check than the list's redundancy setting needs.",
}

const (
	studioAtLimitResetNote  = "If the provider reports no reset time, it holds for you after one re-prompt."
	studioAtLimitRouterNote = "Subscription switching moves a Claude Code session that uses the router to its next subscription first; this line applies when none has room."
	studioAtLimitNextNote   = "At a limit it moves to the first route in list order that passes its check; this is the first one now."
)

func studioAtLimitOf(f *decide.LimitFacts, router bool, reserve int, identifiers bool) *studioAtLimit {
	if f == nil {
		return nil
	}
	facts := *f
	facts.Router = router && studioCanonicalProvider(facts.Provider) == "claude-code"
	facts.Reserve = reserve
	a := decide.NextAtLimit(facts)
	out := &studioAtLimit{Kind: string(a.Kind), Why: a.Why, OtherProvider: a.OtherProvider, NewConversation: a.NewConversation, Early: a.Early, EarlyAt: a.EarlyAt, Router: a.Router}
	var detail []string
	switch a.Kind {
	case decide.AtLimitStopped:
		out.Text, detail = "stopped", []string{"Stopped: nothing runs, so nothing moves."}
	case decide.AtLimitHeld:
		out.Text, detail = "held · no move until resumed", []string{"A held loop is not checked, so nothing moves until a person resumes it."}
	case decide.AtLimitNext:
		out.Provider, out.ProviderName = a.Route.Provider, studioProviderName(a.Route.Provider)
		out.Route = strings.Join(nonEmptyStrings(out.ProviderName, a.Route.Model), " · ")
		if identifiers {
			out.RouteID = a.Route.ID
		}
		head := "next"
		if a.Early != "" {
			head += " at " + strconv.Itoa(a.EarlyAt) + "%"
		}
		parts := []string{head + ": " + firstNonEmptyText(out.Route, "another route")}
		if a.NewConversation {
			parts = append(parts, "new thread")
		}
		if a.OtherProvider {
			parts = append(parts, "other provider")
		}
		out.Text = strings.Join(parts, " · ")
		detail = append(detail, studioAtLimitNextNote)
		switch a.Early {
		case decide.AtLimitEarlySwitchAt:
			detail = append(detail, "It moves before the limit, at "+strconv.Itoa(a.EarlyAt)+"% use (switch at).")
		case decide.AtLimitEarlyReserve:
			detail = append(detail, "It moves before the limit, at "+strconv.Itoa(a.EarlyAt)+"% use, to keep your personal reserve.")
		}
		if a.Why == decide.AtLimitWhyHandoffOff {
			detail = append(detail, "Handoff at the limit itself is off, so if the early move does not happen it waits for the reset.")
		}
	default:
		out.Text = "waits for reset"
		switch a.Why {
		case decide.AtLimitWhyHandoffOff:
			out.Text += " · handoff off"
		case decide.AtLimitWhyNoneReady, decide.AtLimitWhyTooFewReady:
			out.Text += " · none ready"
		default:
			out.Text += " · no other route"
		}
		detail = append(detail, studioAtLimitDetail[a.Why], studioAtLimitResetNote)
	}
	if a.Router {
		out.Text = "router, then " + out.Text
		detail = append(detail, studioAtLimitRouterNote)
	}
	out.Detail = strings.Join(nonEmptyStrings(detail...), " ")
	return out
}

func nonEmptyStrings(in ...string) []string {
	out := []string{}
	for _, s := range in {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func studioReserveOf(a accountuse.AccountUse, reserves map[string]int) int {
	reserve := reserves[a.Handle]
	for _, e := range a.Entries {
		reserve = max(reserve, reserves[e.Handle])
	}
	return reserve
}

func studioRouteOrderLoops(loops []dockLoop) *int {
	n := 0
	for _, l := range loops {
		if l.Archived == nil && !l.Inactive && l.Chain.Standard {
			n++
		}
	}
	return &n
}
