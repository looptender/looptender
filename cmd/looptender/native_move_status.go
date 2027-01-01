package main

import (
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/nativelane"
)

const nativeMoveReview = "At a usage limit a lane may resume its session on a step with lanes: same, with the same agent and login. Each move uses a lane slot and a daily start. At most five lanes move per check. Each step is tried once per lane. When Claude omits the blocked window, a same-login resume holds unless you use a Mac with Apple silicon, bind the route to the account and turn usage updates on in Accounts. Codex lanes with their own permission profile hold."

func nativeStepReview(failover []string) string {
	if !slices.Contains(failover, "rate_limit") {
		return "Lane moves are configured but off because errors.failover_on omits rate_limit."
	}
	return nativeMoveReview
}

func nativeLimitReview(cfg *config.Config) string {
	if cfg.FallbackSet.AllowsNativeMoves() && !cfg.FallbackSet.MovesNativeLanes() {
		if !slices.Contains(cfg.Loop.Errors.FailoverOn, "rate_limit") {
			return nativeStepReview(cfg.Loop.Errors.FailoverOn)
		}
		return "Only steps marked lanes: new-provider can start a new session. Each move uses a lane slot and a daily start. At most five moves per check, each step once per lane."
	}
	if cfg.FallbackSet.MovesNativeLanes() {
		return nativeStepReview(cfg.Loop.Errors.FailoverOn)
	}
	return "A lane at a limit is held."
}

func writeNativeMoveStatus(w io.Writer, cfg *config.Config) {
	f, exists, err := nativelane.Load(cfg.Loop.StateDir)
	if !exists || err != nil {
		return
	}
	fmt.Fprintln(w, "lane limits:", nativeLimitReview(cfg))
	if cfg.FallbackSet != nil {
		for _, c := range cfg.FallbackSet.Candidates {
			if c.Lanes == config.LanesNewProvider {
				detail := fmt.Sprintf(" on %s using %s", providerLaneAccount(c, ""), c.Model())
				fmt.Fprintf(w, "  %s  %s\n", c.ID, providerLaneLead(c, detail))
			}
		}
	}
	for _, l := range f.Lanes {
		writeNativeMoves(w, cfg, l)
	}
}

func writeNativeMoves(w io.Writer, cfg *config.Config, l nativelane.Lane) {
	if l.Limit != nil && l.Limit.Scope != "" {
		reason := "waiting to check the Claude limit window"
		if l.Limit.Final || l.Limit.Scope == nativelane.ScopeSpent {
			reason = "held at a Claude limit. Check the route account and its usage updates on a Mac with Apple silicon"
		}
		if !l.Limit.Final && l.Limit.Scope == nativelane.ScopeRetry {
			reason = "Claude limit window unclear, one check left"
		}
		fmt.Fprintf(w, "  %s  %s\n", l.ID, reason)
	}
	for _, m := range l.Moves {
		outcome := "resumed"
		if !m.Started {
			outcome = "start unknown, held without retry"
		}
		if p := m.Provider; p != nil {
			if m.Started {
				outcome = "new session"
				if l.Limit != nil {
					outcome = "held at another limit"
				}
			}
			fmt.Fprintf(w, "  %s  %s %s to %s %s at %s (%s)\n", l.ID, p.FromAdapter, m.FromModel, l.Adapter, m.ToModel, m.At.UTC().Format(time.RFC3339), outcome)
			continue
		}
		fmt.Fprintf(w, "  %s  %s to %s at %s (%s)\n", l.ID, m.FromModel, m.ToModel, m.At.UTC().Format(time.RFC3339), outcome)
	}
	if l.ProviderChange() != nil {
		return
	}
	if a, ok := nativelane.RouteResolver(cfg)(l.Route); ok && nativelane.HasMoveEndpoint(a) {
		fmt.Fprintf(w, "  %s cannot move because the route or loop environment sets a provider endpoint.\n", l.ID)
	} else if nativelane.MoveSettingsChanged(cfg, l) {
		fmt.Fprintf(w, "  %s held because the saved route settings no longer match. An update can also change these settings.\n", l.ID)
	}
}

func unknownNativeLaneStarts(dir string) []string {
	f, _, err := nativelane.Load(dir)
	if err != nil {
		return nil
	}
	var ids []string
	for _, l := range f.Lanes {
		if l.State == nativelane.Unknown && len(l.Moves) > 0 {
			ids = append(ids, l.ID)
		}
	}
	return ids
}
