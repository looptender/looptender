package supervise

import (
	"slices"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/state"
)

func (t tick) nativeLaneStep(l nativelane.Lane, observedTarget string, coordinator decide.Observation, limited []string) (config.Candidate, bool) {
	if t.cfg == nil || t.cfg.RouteList.Unreadable || t.cfg.RouteList.Invalid != "" || t.cfg.RouteList.ProfileMissing() {
		return config.Candidate{}, false
	}
	t.fb = t.cfg.FallbackSet
	if t.fb == nil || t.reg == nil || !decide.NativeLaneMoveAllowed(t.ctl.Gate(), coordinator) ||
		!slices.Contains(t.loop.Errors.FailoverOn, string(decide.ErrRateLimit)) {
		return config.Candidate{}, false
	}
	from, ok := t.routeAgent(l.Route)
	if !ok || t.routeHold(from) != "" {
		return config.Candidate{}, false
	}
	if coordinator.State == decide.Error || coordinator.IdleUsageLimit {
		if coordinator.LimitWindow.AllModels() {
			return config.Candidate{}, false
		}
		scope := nativelane.Limit{Opus: coordinator.LimitWindow.Model() == "opus", Sonnet: coordinator.LimitWindow.Model() == "sonnet"}
		limited = slices.Clone(limited)
		for _, c := range t.fb.Candidates {
			if scope.Covers(c.Model()) {
				limited = append(limited, c.Model())
			}
		}
		if current, ok := t.routeAgent(observedTarget); ok {
			limited = append(limited, current.Model())
		}
	}
	fb := *t.fb
	fb.Candidates = slices.Clone(fb.Candidates)
	after := l.Route == state.Primary
	for i := range fb.Candidates {
		c := &fb.Candidates[i]
		if c.ID == l.Route {
			if c.Disabled {
				return config.Candidate{}, false
			}
			after = true
			continue
		}
		if !after || l.Tried(c.ID) || decide.SameModel(c.Model(), from.Model()) || slices.ContainsFunc(limited, func(model string) bool { return decide.SameModel(c.Model(), model) }) {
			c.Disabled = true
		}
	}
	summary := t.filterRestrictedSummary(health.Evaluate(&fb, t.reg, t.now, l.Route, from.Group))
	id := t.firstUnskipped(l.Route, summary, string(decide.ErrRateLimit))
	if id == "" || l.PendingMove != nil && l.PendingMove.To != id {
		return config.Candidate{}, false
	}
	return t.fb.Find(id)
}

func (t *tick) limitedLaneModels(f nativelane.File, limits []state.UsageLimit) ([]string, bool) {
	var models []string
	addFamily := func(limit nativelane.Limit) {
		if t.cfg == nil || t.cfg.FallbackSet == nil {
			return
		}
		for _, c := range t.cfg.FallbackSet.Candidates {
			if limit.Covers(c.Model()) {
				models = append(models, c.Model())
			}
		}
	}
	for _, u := range limits {
		if !u.ResetsAt.After(t.now) {
			continue
		}
		if u.Window.AllModels() {
			return nil, false
		}
		addFamily(nativelane.Limit{Opus: u.Window.Model() == "opus", Sonnet: u.Window.Model() == "sonnet"})
		if a, ok := t.routeAgent(u.Target); ok {
			models = append(models, a.Model())
		}
	}
	active := func(at time.Time, reset *time.Time) bool {
		if reset != nil {
			return reset.After(t.now)
		}
		return at.Add(t.loop.SwitchBack.RetryEvery.Duration).After(t.now)
	}
	for _, l := range f.Lanes {
		if l.Limit != nil && l.SettledAt != nil && active(*l.SettledAt, l.Limit.ResetsAt) {
			if l.Limit.AllModels {
				return nil, false
			}
			addFamily(*l.Limit)
			if a, ok := t.routeAgent(l.Route); ok {
				models = append(models, a.Model())
			}
		}
		for _, m := range l.Moves {
			if active(m.At, m.ResetsAt) {
				addFamily(nativelane.Limit{Opus: m.Opus, Sonnet: m.Sonnet})
				models = append(models, m.FromModel)
			}
		}
	}
	return models, true
}
