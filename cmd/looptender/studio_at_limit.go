package main

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/probe"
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

type atLimitFacts struct {
	facts          decide.LimitFacts
	claudeDir      string
	missingProfile string
}

func atLimitFactsOf(cfg *config.Config, reg *health.Registry, controls *clientControls, now time.Time) *atLimitFacts {
	if cfg == nil || controls == nil {
		return nil
	}
	l := cfg.Loop
	st, err := state.Load(l.StateDir)
	if err != nil {
		return nil
	}
	fb, _ := supervise.EffectiveRoutes(cfg, st)
	if fb != nil && reg == nil {
		return nil
	}
	f := decide.LimitFacts{
		Control:           decide.Control{Enabled: controls.Enabled, Paused: controls.Paused, Stop: controls.Stop, AwaitingUser: controls.AwaitingUser, Completed: controls.Completed},
		List:              "none",
		ListUnreadable:    cfg.RouteList.Unreadable,
		FailoverOn:        append([]string(nil), l.Errors.FailoverOn...),
		WaitIfResetWithin: l.Errors.WaitIfResetWithin.Duration,
		NewThreadsUsed:    st.NewThreadsCreated,
		NewThreadsMax:     l.Limits.MaxNewThreads,
		NewThreadPending:  st.NewThreadIntent != nil,
	}
	if cfg.RouteList.Source != "" {
		f.List = cfg.RouteList.Source
	}
	target := st.Target()
	cur := l.PrimaryCandidate()
	if fb != nil && target != state.Primary {
		if c, ok := fb.Find(target); ok {
			cur = c
		}
	}
	f.Provider, f.SwitchAt = cur.Provider, cur.SwitchAt
	f.Reserve = atLimitReserve(l, st, target, cur)
	f.Reading = atLimitReading(cur, reg, fb, now)
	out := &atLimitFacts{facts: f}
	if cfg.RouteList.ProfileMissing() {
		out.missingProfile = cfg.RouteList.Profile
	}
	for _, s := range cfg.RouteList.Skipped {
		switch s.Reason {
		case config.RouteSkipSameGroup:
			out.facts.SameGroup++
		case config.RouteSkipOff:
			out.facts.Routes = append(out.facts.Routes, decide.LimitRoute{ID: s.ID, Disabled: true})
		default:
			out.facts.Skipped++
		}
	}
	if cur.Adapter == "claude" {
		out.claudeDir = atLimitClaudeDir(cur)
	}
	if fb == nil {
		return out
	}
	for _, c := range fb.Candidates {
		switch {
		case c.ID == target:
			continue
		case cur.Group != "" && c.Group == cur.Group:
			out.facts.SameGroup++
			continue
		}
		out.facts.Routes = append(out.facts.Routes, decide.LimitRoute{ID: c.ID, Provider: c.Provider, Model: c.Model(), NewThread: c.Adapter == "bb" && c.BB != nil && c.BB.NewThread, Disabled: c.Disabled})
	}
	s := health.Evaluate(fb, reg, now, target, cur.Group)
	out.facts.Healthy, out.facts.Meets = s.Healthy, s.Meets
	return out
}

func atLimitReserve(l config.Loop, st state.File, target string, cur config.Candidate) float64 {
	onLoopAccount := target == state.Primary || st.TargetSetBy == state.SetByTiming
	account := cur.Account
	if account == "" && onLoopAccount {
		account = l.Account
	}
	pct, ok := tickAccountReserve(account)
	if !ok {
		return 0
	}
	r := float64(pct) / 100
	if onLoopAccount && l.Timing != nil && l.Timing.Reserve > r && l.Timing.Reserve <= decide.MaxPersonalReserve {
		r = l.Timing.Reserve
	}
	return r
}

func atLimitReading(cur config.Candidate, reg *health.Registry, fb *config.Fallbacks, now time.Time) bool {
	maxAge := config.DefaultProbeTTL
	if fb != nil && fb.Probe.TTL.Duration > 0 {
		maxAge = fb.Probe.TTL.Duration
	}
	fresh := func(u *probe.Usage) bool {
		return u != nil && len(u.Windows) > 0 && !u.At.IsZero() && now.Sub(u.At) <= maxAge
	}
	if reg != nil {
		if e := reg.Candidates[cur.ID]; e != nil && e.Usage.For(probe.UsageIdentity(cur)) && fresh(e.Usage) {
			return true
		}
	}
	if cur.Account == "" {
		return false
	}
	u, ok := tickAccountQuota(cur.Account)
	if !ok {
		return false
	}
	matches := (u.Source == probe.UsageSourceClaude && cur.Provider == "claude-code") || (u.Source == probe.UsageSourceCodex && cur.Provider == "codex")
	return matches && fresh(&u)
}

func atLimitClaudeDir(c config.Candidate) string {
	dir := c.ProbeEnv()["CLAUDE_CONFIG_DIR"]
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		dir = filepath.Join(home, ".claude")
	}
	dir = filepath.Clean(dir)
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		return real
	}
	return dir
}

var studioAtLimitDetail = map[string]string{
	decide.AtLimitWhyHandoffOff:    "Handoff at a limit is off for this loop (errors.failover_on has no rate_limit).",
	decide.AtLimitWhyNoList:        "This loop has no other routes.",
	decide.AtLimitWhyListEmpty:     "Its route list has no routes.",
	decide.AtLimitWhyListUnread:    "The default route order cannot be read, so this loop has no other routes until it is repaired.",
	decide.AtLimitWhyAllOff:        "Every route in its list is turned off.",
	decide.AtLimitWhyNotHere:       "No route in its list can take this loop, for example a headless route for a BB thread.",
	decide.AtLimitWhySameGroup:     "Every other route in its list is in the same group as the route it is on, so none can take over.",
	decide.AtLimitWhyNoneReady:     "No other route passed its last check; it moves when one does.",
	decide.AtLimitWhyTooFewReady:   "Fewer routes passed their check than the list's redundancy setting needs.",
	decide.AtLimitWhyNewThreadCap:  "The only ready routes start a new BB thread, and this loop has used its new-thread cap (limits.max_new_threads), so it holds for you.",
	decide.AtLimitWhyNewThreadOpen: "A new BB thread this loop asked for has not been confirmed, so it holds for you before any other move.",
}

const (
	studioAtLimitResetNote  = "If the provider reports no reset time, it holds for you after one re-prompt."
	studioAtLimitRouterNote = "Subscription switching serves this session's login folder, so the router moves it to the next Claude Code subscription with room first; this line applies when none has room."
	studioAtLimitNextNote   = "At a limit it moves to the first route in list order that passes its check; this is the first one now."
	studioAtLimitThreadNote = "A new BB thread is started at most once an hour; sooner than that, it tries the next ready route."
)

func studioAtLimitOf(a *atLimitFacts, sw *studioSwitching, identifiers bool) *studioAtLimit {
	if a == nil {
		return nil
	}
	facts := a.facts
	facts.Router = sw != nil && sw.On && a.claudeDir != "" && slices.Contains(sw.pointed, a.claudeDir)
	r := decide.NextAtLimit(facts)
	out := &studioAtLimit{Kind: string(r.Kind), Why: r.Why, OtherProvider: r.OtherProvider, NewConversation: r.NewConversation, Early: r.Early, EarlyAt: r.EarlyAt, Router: r.Router}
	var detail []string
	switch r.Kind {
	case decide.AtLimitStopped:
		switch r.Why {
		case decide.AtLimitWhyCompleted:
			out.Text, detail = "completed", []string{"Its goal is marked complete, so nothing is sent and nothing moves."}
		case decide.AtLimitWhyDisabled:
			out.Text, detail = "disabled", []string{"Supervision is disabled for this loop, so nothing is sent and nothing moves."}
		default:
			out.Text, detail = "stopped", []string{"A stop was asked for, so nothing is sent and nothing moves."}
		}
	case decide.AtLimitHeld:
		out.Text, detail = "held · no move until resumed", []string{"A held loop is still checked, but it sends nothing and moves nowhere until a person resumes it."}
	case decide.AtLimitHolds:
		out.Text = "holds for you · new-thread cap used"
		if r.Why == decide.AtLimitWhyNewThreadOpen {
			out.Text = "holds for you · new BB thread unconfirmed"
		}
		detail = []string{studioAtLimitDetail[r.Why]}
	case decide.AtLimitNext:
		out.Provider, out.ProviderName = r.Route.Provider, studioProviderName(r.Route.Provider)
		out.Route = strings.Join(nonEmptyStrings(out.ProviderName, r.Route.Model), " · ")
		if identifiers {
			out.RouteID = r.Route.ID
		}
		head := "next"
		if r.Early != "" {
			head += " at " + strconv.Itoa(r.EarlyAt) + "%"
		}
		parts := []string{head + ": " + firstNonEmptyText(out.Route, "another route")}
		if r.NewConversation {
			parts = append(parts, "new BB thread")
		}
		if r.OtherProvider {
			parts = append(parts, "other provider")
		}
		out.Text = strings.Join(parts, " · ")
		detail = append(detail, studioAtLimitNextNote)
		switch r.Early {
		case decide.AtLimitEarlySwitchAt:
			detail = append(detail, "With a fresh usage reading it moves before the limit, at "+strconv.Itoa(r.EarlyAt)+"% use (switch at).")
		case decide.AtLimitEarlyReserve:
			detail = append(detail, "With a fresh usage reading it moves before the limit, at "+strconv.Itoa(r.EarlyAt)+"% use, to keep your personal reserve.")
		}
		if r.NewConversation {
			detail = append(detail, studioAtLimitThreadNote)
		}
		if r.Why == decide.AtLimitWhyHandoffOff {
			detail = append(detail, "Handoff at the limit itself is off, so if the early move does not happen it waits for the reset.")
		} else if w := facts.WaitIfResetWithin; w > 0 {
			detail = append(detail, "If the limit resets within "+w.String()+", it waits instead (errors.wait_if_reset_within).")
		}
	default:
		out.Text = "waits for reset"
		switch r.Why {
		case decide.AtLimitWhyHandoffOff:
			out.Text += " · handoff off"
		case decide.AtLimitWhyNoneReady, decide.AtLimitWhyTooFewReady:
			out.Text += " · none ready"
		default:
			out.Text += " · no other route"
		}
		why := studioAtLimitDetail[r.Why]
		if r.Why == decide.AtLimitWhyListUnread && a.missingProfile != "" {
			why = "Its route profile " + a.missingProfile + " is not in the default route order, so this loop has no other routes until the profile is back."
		}
		detail = append(detail, why, studioAtLimitResetNote)
	}
	if r.Router {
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

func studioRouteOrderLoops(loops []dockLoop) *int {
	n := 0
	for _, l := range loops {
		if l.Archived == nil && !l.Inactive && l.Chain.Standard {
			n++
		}
	}
	return &n
}
