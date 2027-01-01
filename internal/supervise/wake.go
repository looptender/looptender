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

type pollTarget struct {
	ctl      control.File
	st       state.File
	agent    config.Agent
	adapter  adapter.Adapter
	inWindow bool
}

func findPollTarget(cfg *config.Config, newAdapter factory.Func) (pollTarget, bool) {
	ctl, err := control.Load(cfg.Loop.StateDir)
	if err != nil || !ctl.Gate().Enabled || ctl.Stop || ctl.Paused || ctl.Completed || ctl.AwaitingUser {
		return pollTarget{}, false
	}
	if cfg.Loop.Limits.DeadlineReached(time.Now()) {
		return pollTarget{}, false
	}
	if max := cfg.Loop.Limits.MaxSends; max > 0 {
		used, err := state.LoadSends(cfg.Loop.StateDir)
		if err != nil || used >= max {
			return pollTarget{}, false
		}
	}
	if timeout := cfg.Loop.Limits.NoProgressTimeout.Duration; timeout > 0 {
		now := time.Now()
		p, err := ProgressAt(cfg.Loop.StateDir, &ctl, now)
		if err != nil || p == nil || now.Before(p.ObservedAt) || p.Reached(now, timeout) || p.Sources != state.ProgressSources(cfg.Loop.Progress.Repositories) {
			return pollTarget{}, false
		}
	}
	inWindow, _, err := window.Inside(cfg.Loop.Window, time.Now())
	if err != nil || !inWindow {
		return pollTarget{}, false
	}
	st, err := state.Load(cfg.Loop.StateDir)
	if err != nil {
		return pollTarget{}, false
	}
	agent := cfg.Loop.Agent
	if st.Target() != state.Primary {
		fb, _ := EffectiveRoutes(cfg, st)
		c, ok := fb.Find(st.Target())
		if !ok || c.Disabled {
			return pollTarget{}, false
		}
		var known bool
		if agent, known = st.CandidateAgent(c); !known {
			return pollTarget{}, false
		}
	}
	if newAdapter == nil {
		newAdapter = factory.New
	}
	a, err := newAdapter(agent, cfg.Loop.StateDir, st.Target())
	if err != nil {
		return pollTarget{}, false
	}
	return pollTarget{ctl: ctl, st: st, agent: agent, adapter: a, inWindow: inWindow}, true
}

type TurnPoll struct {
	Every   time.Duration
	running bool
}

func NewTurnPoll(cfg *config.Config, st state.File) *TurnPoll {
	agent := cfg.Loop.Agent
	if st.Target() != state.Primary {
		fb, _ := EffectiveRoutes(cfg, st)
		c, ok := fb.Find(st.Target())
		if !ok || c.Disabled {
			return nil
		}
		if agent, ok = st.CandidateAgent(c); !ok {
			return nil
		}
	}
	if agent.Adapter != "process" || agent.Process == nil {
		return nil
	}
	every := agent.Process.TurnEndPollEvery()
	running := turnMayRun(decide.State(st.LastState))
	sent := !st.LastSendAttemptAt.IsZero() && !st.LastSendAttemptAt.Before(st.CheckedAt)
	if every <= 0 || !running && !sent {
		return nil
	}
	return &TurnPoll{Every: every, running: running}
}

func turnMayRun(s decide.State) bool {
	return s == decide.Active || s == decide.Pending || s == decide.Stopping
}

func (p *TurnPoll) Ended(ctx context.Context, cfg *config.Config, newAdapter factory.Func) bool {
	target, ok := findPollTarget(cfg, newAdapter)
	if !ok || state.EarlyChecksOff(cfg.Loop.StateDir) {
		return false
	}
	a, ok := target.adapter.(adapter.TurnPoller)
	if !ok {
		return false
	}
	obs, err := a.PollTurn(ctx)
	if err != nil || ctx.Err() != nil || obs.State == decide.Unknown {
		return false
	}
	if turnMayRun(obs.State) {
		p.running = true
		return false
	}
	if p.running {
		return true
	}
	r, ok := target.adapter.(adapter.TurnEndReader)
	if !ok {
		return false
	}
	ended, known := r.LastTurnEndedAt()
	return known && ended.After(target.st.CheckedAt)
}

func PollWake(ctx context.Context, cfg *config.Config, newAdapter factory.Func) bool {
	target, ok := findPollTarget(cfg, newAdapter)
	if !ok {
		return false
	}
	a, st := target.adapter, target.st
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
	d := decide.Decide(decide.Input{Control: target.ctl.Gate(), Obs: obs, InWindow: target.inWindow, ObservedOnly: config.ObservedOnly(target.agent.Adapter), ObservedWake: target.agent.WakesObserved()})
	return d.Action == decide.Wake || (d.Action == decide.AwaitUser && len(obs.AwaitingChildren) > 0)
}
