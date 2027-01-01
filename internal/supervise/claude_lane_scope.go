package supervise

import (
	"context"
	"math"
	"slices"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/nativelane"
)

type ClaudeLaneReader interface {
	ReadClaudeLaneUsage(context.Context, config.Agent) ClaudeLaneUsage
}

type ClaudeLaneUsage struct {
	Windows  []accounts.ClaudeWindow
	Current  func(config.Agent) bool
	Disabled bool
}

func (u ClaudeLaneUsage) scope(a config.Agent, now time.Time) ([]string, time.Time, bool) {
	if u.Disabled || u.Current == nil || !u.Current(a) {
		return nil, time.Time{}, false
	}
	seen := map[string]bool{}
	var families []string
	var until time.Time
	matched := false
	for _, w := range u.Windows {
		if seen[w.Key] || math.IsNaN(w.UsedPercent) || w.UsedPercent < 0 || w.UsedPercent > 100 || accounts.ClaudeWindowModel(w.Key) != w.Model {
			return nil, time.Time{}, false
		}
		seen[w.Key] = true
		if w.Model == "" && w.Key != "five_hour" && w.Key != "seven_day" && w.Key != "seven_day_oauth_apps" {
			return nil, time.Time{}, false
		}
		if w.ResetsAt == nil && w.Model != "" && w.UsedPercent == 0 {
			continue
		}
		if w.ResetsAt == nil || !w.ResetsAt.After(now) {
			return nil, time.Time{}, false
		}
		if until.IsZero() || w.ResetsAt.Before(until) {
			until = *w.ResetsAt
		}
		if w.UsedPercent == 100 {
			if w.Model == "" {
				return nil, time.Time{}, true
			}
			families = append(families, w.Key)
			matched = matched || accounts.ClaudeModelMatches(w.Model, a.Model())
		}
	}
	if !seen["seven_day"] || !matched {
		return nil, time.Time{}, false
	}
	slices.Sort(families)
	return families, until, false
}

type laneScopes map[string]*nativelane.ClaudeScope

func (t *tick) claudeLaneScopes(waiting map[string]bool) laneScopes {
	scopes := laneScopes{}
	if t.opts.DryRun || t.opts.ClaudeLaneUsage == nil {
		return scopes
	}
	dir := t.loop.StateDir
	resolve := nativelane.RouteResolver(t.cfg)
	groups := map[string][]nativelane.Lane{}
	var logins []string
	for _, l := range t.nativeLanes.Unannounced {
		if l.Limit == nil || l.Limit.Scope == "" || l.Loop != t.loop.Name || l.AnnouncedAt != nil || l.NoticeAttempts != 0 || !l.CanReadClaudeScope(dir) {
			continue
		}
		a, ok := resolve(l.Route)
		if !ok || a.Claude == nil || a.Model() != l.Limit.Model || a.BillingBasis().API() || nativelane.MoveSettingsChanged(t.cfg, l) || nativelane.MoveLogin(a) != l.MoveLogin {
			continue
		}
		if len(groups[l.MoveLogin]) == 0 {
			logins = append(logins, l.MoveLogin)
		}
		groups[l.MoveLogin] = append(groups[l.MoveLogin], l)
	}
	for _, login := range logins {
		lanes := groups[login]
		if t.networkDown() || t.ctx.Err() != nil || t.cfg.CheckSources() != nil || !t.controlAdmitsLanes() || !t.claimAdmitsLanes() {
			break
		}
		agent, _ := resolve(lanes[0].Route)
		if err := nativelane.ClaimClaudeScope(dir, lanes); err != nil {
			t.warn("could not reserve the Claude lane usage reading")
			continue
		}
		const budget = 15 * time.Second
		u := ClaudeLaneUsage{}
		if t.left() >= budget+time.Second {
			ctx, cancel := context.WithTimeout(t.ctx, budget)
			u = t.opts.ClaudeLaneUsage.ReadClaudeLaneUsage(ctx, agent)
			if ctx.Err() != nil {
				u = ClaudeLaneUsage{}
			}
			cancel()
		}
		for _, l := range lanes {
			a, _ := resolve(l.Route)
			if a.Account != agent.Account || a.Claude.CLI != agent.Claude.CLI {
				continue
			}
			families, until, blocked := u.scope(a, t.opts.Clock())
			if len(families) > 0 {
				scopes[l.ID] = &nativelane.ClaudeScope{Lane: l, Families: families, Until: until, Current: func() bool { return u.Current(a) }}
			} else if !blocked && !u.Disabled && l.Limit.Scope == nativelane.ScopeRetry {
				waiting[l.ID] = true
				t.warn("lane %s held because the Claude limit window is unclear. The next check can try once more", l.ID)
			}
		}
	}
	return scopes
}
