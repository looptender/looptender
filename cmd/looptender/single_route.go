package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
)

func singleRouteWarning(cfg *config.Config) string {
	if config.ObservedOnly(cfg.Loop.Adapter) {
		return ""
	}
	routes := 0
	if cfg.FallbackSet != nil {
		for _, c := range cfg.FallbackSet.Candidates {
			if !c.Disabled {
				routes++
			}
		}
	}
	why := ""
	switch {
	case routes == 0:
		why = "it has no other route to hand off to"
	case !slices.Contains(cfg.Loop.Errors.FailoverOn, "rate_limit"):
		why = "errors.failover_on does not include rate_limit, so no route takes over on a usage limit"
	default:
		return ""
	}
	told := ""
	if cfg.Loop.Report == nil {
		told = " With no report section, nobody is told while it waits."
	}
	return fmt.Sprintf("This loop has a single route: %s. Any provider usage limit stops its work for the limit's full length, which can be days for a weekly limit: it waits and sends nothing until the limit lifts.%s", why, told)
}

const sharedLimitFix = "Give each route whose model may have a limit of its own its own group. The check before a move still tells whether that model can run."

func sharedLimitWarning(cfg *config.Config) string {
	if cfg.FallbackSet == nil {
		return ""
	}
	first := cfg.Loop.PrimaryCandidate()
	seen := map[string]config.Candidate{first.Group: first}
	var pairs []string
	for _, c := range cfg.FallbackSet.Candidates {
		if c.Disabled || c.Group == "" {
			continue
		}
		earlier, shared := seen[c.Group]
		if !shared {
			seen[c.Group] = c
			continue
		}
		if c.Model() != earlier.Model() && c.Provider == earlier.Provider {
			pairs = append(pairs, fmt.Sprintf("%s and %s (%s)", earlier.ID, c.ID, c.Group))
		}
	}
	if len(pairs) == 0 {
		return ""
	}
	return "These routes run different models but share a limit group, so at a limit on one the loop never moves to the other: " + strings.Join(pairs, "; ") + "."
}

func doctorRoutes(r *doctorReport, cfg *config.Config, cfgPath string, st state.File, stateReadable bool, held string, now time.Time) {
	if w := singleRouteWarning(cfg); w != "" && held != "completed" && held != "disabled" && held != "archived" {
		r.add("routes.single", "warning", w, singleRouteFix(cfg, cfgPath))
	}
	if w := sharedLimitWarning(cfg); w != "" {
		r.add("routes.shared_limit", "warning", w, sharedLimitFix)
	}
	for _, p := range successorPlans(cfg) {
		r.add("routes.successors."+p.Candidate, "warning", p.Text(), "Leave it on to have blocked lanes continued on the new provider, or set bb.replace_blocked_children: false.")
	}
	if !stateReadable {
		return
	}
	s := describeLimitWait(st.LimitWaitReport, cfg.Loop, held, now)
	if s.State == "none" || s.ResetPassed {
		return
	}
	if s.ResetsAt == nil {
		level, text := "warning", fmt.Sprintf("Long limit wait: %s has been at a provider limit with no reported reset since the check of %s, and no other route can take over yet. The loop is not held: it keeps checking its routes and tries this one again from time to time. %s", s.Target, s.Since.UTC().Format(time.RFC3339), limitWaitTold(s))
		fix := limitWaitWayOut
		if held != "" {
			level, fix = "ok", ""
			text = fmt.Sprintf("A long limit wait was recorded before the hold (%s): %s was at a provider limit with no reported reset since the check of %s. This may be out of date.", held, s.Target, s.Since.UTC().Format(time.RFC3339))
		}
		r.add("limit_wait", level, text, fix)
		return
	}
	if held != "" {
		msg := fmt.Sprintf("A long limit wait was recorded before the hold (%s): %s was waiting on a provider limit at the check of %s, with the reset reported for %s, in about %s. The loop is held (%s), so this may be out of date.", held, s.Target, s.DetectedAt.UTC().Format(time.RFC3339), s.ResetsAt.UTC().Format(time.RFC3339), s.ResetIn, held)
		if s.ResetAfterDeadline {
			msg += " The reset falls after the loop's deadline."
		}
		r.add("limit_wait", "ok", msg, "")
		return
	}
	r.add("limit_wait", "warning", fmt.Sprintf("Long limit wait: %s has been waiting on a provider limit since the check of %s, and the reset is reported for %s, in about %s. No handoff is possible because %s. The loop is not held and sends nothing until then.%s %s",
		s.Target, s.DetectedAt.UTC().Format(time.RFC3339), s.ResetsAt.UTC().Format(time.RFC3339), s.ResetIn, limitWaitReasonText(s.Reason), map[bool]string{true: " The reset falls after the loop's deadline, which will hold the loop first.", false: ""}[s.ResetAfterDeadline], limitWaitTold(s)), limitWaitWayOut)
}

func singleRouteFix(cfg *config.Config, cfgPath string) string {
	if cfg.Loop.Adapter == "bb" && !cfg.Loop.FollowsStandard() {
		return "To have a new conversation on another provider take over at a limit, run looptender fallbacks arm -c " + commandQuote(cfgPath) + " (it previews first). " + limitWaitWayOut
	}
	return limitWaitWayOut
}
