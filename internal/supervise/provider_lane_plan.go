package supervise

import (
	"slices"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/state"
)

func (t tick) providerLanePlan(l nativelane.Lane, target string, obs decide.Observation, moved int) (nativelane.ProviderPlan, bool) {
	var hold nativelane.ProviderPlan
	if l.ProviderRule == nil || t.cfg == nil || t.cfg.FallbackSet == nil || t.reg == nil || t.cfg.RouteList.Unreadable || t.cfg.RouteList.Invalid != "" || t.cfg.RouteList.ProfileMissing() || t.cfg.CheckSources() != nil || !decide.NativeLaneMoveAllowed(t.ctl.Gate(), obs) || !slices.Contains(t.loop.Errors.FailoverOn, string(decide.ErrRateLimit)) {
		return hold, false
	}
	t.fb = t.cfg.FallbackSet
	from, ok := t.routeAgent(l.Route)
	if !ok || t.routeHold(from) != "" {
		return hold, false
	}
	dir := t.loop.StateDir
	f, _, err := nativelane.Load(dir)
	if err != nil {
		return hold, false
	}
	latest, limits, err := state.LoadUsageLimits(dir)
	if err != nil {
		return hold, false
	}
	if latest != nil {
		limits = append(limits, *latest)
	}
	t.now = t.opts.Clock()
	recent := f.WithRecentLimits(dir, nativelane.RouteResolver(t.cfg), t.now)
	current, known := t.routeAgent(target)
	step, ok := t.chooseLaneStep(l, from, func(c config.Candidate) bool {
		login := nativelane.MoveLogin(c.Agent)
		if obs.State == decide.Error || obs.IdleUsageLimit {
			if !known {
				return true
			}
			if nativelane.MoveLogin(current) == login {
				scope := nativelane.MoveScope(obs.LimitWindow, obs.MoveWindows, obs.MoveLoginBlocked, current.Model())
				if scope.Covers(c.Model()) || decide.SameModel(current.Model(), c.Model()) || current.Adapter == "claude" && !obs.LimitWindow.Known() && len(obs.MoveWindows) == 0 {
					return true
				}
			}
		}
		models, open := t.limitedLaneModels(recent, limits, nativelane.Lane{Adapter: c.Adapter, MoveLogin: login})
		return !open || slices.ContainsFunc(models, func(model string) bool { return decide.SameModel(c.Model(), model) })
	})
	if !ok || step.Lanes != config.LanesNewProvider || t.routeHold(step.Agent) != "" || !t.reg.Healthy(step.ID, t.now, t.fb.Probe.TTL.Duration) {
		return hold, false
	}
	return f.PlanProviderMove(l, t.cfg, step.ID, config.ReadLaneBounds(t.loop.ModelPolicy), t.now, moved)
}
