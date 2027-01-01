package supervise

import (
	"context"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/factory"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/window"
)

const (
	turnEndSpacing = 15 * time.Second
	turnEndFresh   = 30 * time.Second
)

func turnEndDue(a adapter.Adapter, checkedAt, now time.Time) bool {
	r, ok := a.(adapter.TurnEndReader)
	if !ok {
		return false
	}
	ended, known := r.LastTurnEndedAt()
	return known && ended.After(checkedAt) && now.Sub(ended) <= turnEndFresh && now.Sub(checkedAt) >= turnEndSpacing
}

func PollWake(ctx context.Context, cfg *config.Config, newAdapter factory.Func) bool {
	ctl, err := control.Load(cfg.Loop.StateDir)
	if err != nil || !ctl.Gate().Enabled || ctl.Stop || ctl.Paused || ctl.Completed || ctl.AwaitingUser {
		return false
	}
	if cfg.Loop.Limits.DeadlineReached(time.Now()) {
		return false
	}
	if max := cfg.Loop.Limits.MaxSends; max > 0 {
		used, err := state.LoadSends(cfg.Loop.StateDir)
		if err != nil || used >= max {
			return false
		}
	}
	if timeout := cfg.Loop.Limits.NoProgressTimeout.Duration; timeout > 0 {
		now := time.Now()
		p, err := ProgressAt(cfg.Loop.StateDir, &ctl, now)
		if err != nil || p == nil || now.Before(p.ObservedAt) || p.Reached(now, timeout) || p.Sources != state.ProgressSources(cfg.Loop.Progress.Repositories) {
			return false
		}
	}
	inWindow, _, err := window.Inside(cfg.Loop.Window, time.Now())
	if err != nil || !inWindow {
		return false
	}
	st, err := state.Load(cfg.Loop.StateDir)
	if err != nil {
		return false
	}
	agent := cfg.Loop.Agent
	if st.Target() != state.Primary {
		fb, _ := EffectiveRoutes(cfg, st)
		c, ok := fb.Find(st.Target())
		if !ok || c.Disabled {
			return false
		}
		var known bool
		if agent, known = st.CandidateAgent(c); !known {
			return false
		}
	}
	if newAdapter == nil {
		newAdapter = factory.New
	}
	a, err := newAdapter(agent, cfg.Loop.StateDir, st.Target())
	if err != nil {
		return false
	}
	p, ok := a.(adapter.WakePoller)
	if !ok {
		return false
	}
	lanes := p.PollWake(ctx)
	if !lanes && (!turnEndDue(a, st.CheckedAt, time.Now()) || state.EarlyChecksOff(cfg.Loop.StateDir)) {
		return false
	}
	obs, err := a.Observe(ctx)
	if err != nil || ctx.Err() != nil {
		return false
	}
	if !lanes {
		return obs.State != decide.Active
	}
	d := decide.Decide(decide.Input{Control: ctl.Gate(), Obs: obs, InWindow: inWindow, ObservedOnly: config.ObservedOnly(agent.Adapter), ObservedWake: agent.WakesObserved()})
	return d.Action == decide.Wake || (d.Action == decide.AwaitUser && len(obs.AwaitingChildren) > 0)
}
