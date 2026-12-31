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
	current, observed := t.routeAgent(observedTarget)
	if (coordinator.State == decide.Error || coordinator.IdleUsageLimit) && (!observed || nativelane.MoveLogin(current) == nativelane.MoveLogin(from)) {
		scope := nativelane.MoveScope(coordinator.LimitWindow, coordinator.MoveWindows, coordinator.MoveLoginBlocked, current.Model())
		if scope.AllModels || from.Adapter == "claude" && len(coordinator.MoveWindows) == 0 && coordinator.LimitWindow.Key == "" && coordinator.LimitWindow.Reason == "" {
			return config.Candidate{}, false
		}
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
	return t.chooseLaneStep(l, from, func(c config.Candidate) bool {
		return slices.ContainsFunc(limited, func(model string) bool { return decide.SameModel(c.Model(), model) })
	})
}

func (t tick) chooseLaneStep(l nativelane.Lane, from config.Agent, blocked func(config.Candidate) bool) (config.Candidate, bool) {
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
		if !after || l.Tried(c.ID) || decide.SameModel(c.Model(), from.Model()) || blocked(*c) {
			c.Disabled = true
		}
	}
	summary := t.filterRestrictedSummary(health.Evaluate(&fb, t.reg, t.now, l.Route, from.Group))
	id := t.firstUnskipped(l.Route, summary, string(decide.ErrRateLimit))
	if id == "" {
		return config.Candidate{}, false
	}
	return t.fb.Find(id)
}

func (t *tick) limitedLaneModels(f nativelane.File, limits []state.UsageLimit, subjects ...nativelane.Lane) ([]string, bool) {
	login := nativelane.MoveLogin(t.loop.Agent)
	provider := nativelane.RouteProvider(t.loop.Agent)
	if len(subjects) > 0 {
		login = subjects[0].MoveLogin
		provider = nativelane.RouteProvider(config.Agent{Adapter: subjects[0].Adapter})
	}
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
		scope, applies := nativelane.UsageLimitFor(u, provider, login)
		if !applies {
			continue
		}
		if scope.AllModels {
			return nil, false
		}
		addFamily(scope)
		if scope.Model != "" {
			models = append(models, scope.Model)
		}
	}
	active := func(at time.Time, reset *time.Time) bool {
		if reset != nil {
			return reset.After(t.now)
		}
		return at.Add(t.loop.SwitchBack.RetryEvery.Duration).After(t.now)
	}
	for _, l := range f.Lanes {
		matches := func(adapter, id string) bool {
			return (adapter == "" || nativelane.RouteProvider(config.Agent{Adapter: adapter}) == provider) && (id == "" || login == "" || id == login)
		}
		if matches(l.Adapter, l.MoveLogin) && l.Limit != nil && l.SettledAt != nil && active(*l.SettledAt, l.Limit.ResetsAt) {
			if l.Limit.AllModels {
				return nil, false
			}
			addFamily(*l.Limit)
			if l.Limit.Model != "" {
				models = append(models, l.Limit.Model)
			} else if a, ok := t.routeAgent(l.Route); ok {
				models = append(models, a.Model())
			}
		}
		adapter, id := l.Adapter, l.MoveLogin
		if p := l.ProviderChange(); p != nil {
			adapter, id = p.FromAdapter, p.FromLogin
		}
		for _, m := range l.Moves {
			if matches(adapter, id) && active(m.At, m.ResetsAt) {
				if m.Provider != nil && m.Provider.AllModels {
					return nil, false
				}
				addFamily(nativelane.Limit{Families: m.Families})
				models = append(models, m.FromModel)
			}
		}
	}
	return models, true
}
