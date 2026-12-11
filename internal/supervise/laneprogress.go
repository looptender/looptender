package supervise

import (
	"context"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/state"
)

type laneRosterReader interface {
	AssignmentChildren(context.Context) *decide.DirectChildren
}

func (t *tick) latestLaneEvidence(lp *state.LaneProgress) state.ProgressEvidence {
	var best state.ProgressEvidence
	if lp != nil && lp.Latest != nil && !lp.Latest.At.After(t.now) {
		best = *lp.Latest
	}
	f, exists, err := nativelane.Load(t.loop.StateDir)
	if err != nil {
		t.warn("the loop's Looptender lanes could not be read; they do not count as progress in this check: %v", err)
		return best
	}
	if !exists {
		return best
	}
	at, finished := nativelane.LastActivity(f)
	if at.After(t.now) || !at.After(best.At) {
		return best
	}
	kind := decide.NativeLaneStarted
	if finished {
		kind = decide.NativeLaneFinished
	}
	return state.ProgressEvidence{Kind: kind, At: at}
}

func (t *tick) countLaneProgress(p state.Progress, timeout time.Duration, target string, agent config.Agent) state.Progress {
	lp, err := state.LoadLaneProgress(t.loop.StateDir)
	if err != nil {
		t.warn("lane progress could not be read; only Git counts as progress in this check: %v", err)
		return p
	}
	p, lp = t.applyLaneEvidence(p, lp)
	if !p.Reached(t.now, timeout) || t.ctx.Err() != nil || t.left() < 4*time.Second {
		return p
	}
	if _, err := nativelane.Settle(t.ctx, t.loop.StateDir, nativelane.RouteResolver(t.cfg), t.now, !t.opts.DryRun); err != nil {
		t.warn("the loop's Looptender lanes could not be settled before the no-progress hold: %v", err)
	}
	if next, ok := t.readLaneRoster(lp, target, agent); ok {
		lp = next
	}
	p, _ = t.applyLaneEvidence(p, lp)
	return p
}

func (t *tick) applyLaneEvidence(p state.Progress, lp *state.LaneProgress) (state.Progress, *state.LaneProgress) {
	best := t.latestLaneEvidence(lp)
	next, counted, err := state.CountLaneProgress(t.loop.StateDir, p, lp, best, t.opts.DryRun)
	if err != nil {
		t.warn("lane progress could not be recorded; only Git counts as progress in this check: %v", err)
		return p, lp
	}
	return next, counted
}

func (t *tick) readLaneRoster(lp *state.LaneProgress, target string, agent config.Agent) (*state.LaneProgress, bool) {
	a, err := t.newAdapter(agent, t.loop.StateDir, target)
	if err != nil {
		return nil, false
	}
	scan, ok := a.(laneRosterReader)
	if !ok {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(t.ctx, min(20*time.Second, t.left()-2*time.Second))
	defer cancel()
	fresh := scan.AssignmentChildren(ctx)
	if ctx.Err() != nil {
		return nil, false
	}
	return t.noteLaneRoster(lp, fresh)
}

func (t *tick) noteLaneRoster(lp *state.LaneProgress, children *decide.DirectChildren) (*state.LaneProgress, bool) {
	roster, ok := decide.LaneRoster(children)
	if !ok {
		return nil, false
	}
	next, _, err := state.ObserveLaneRoster(t.loop.StateDir, lp, roster, t.now, t.opts.DryRun)
	if err != nil {
		t.warn("lane progress could not be recorded: %v", err)
		return nil, false
	}
	return &next, true
}

func (t *tick) observeLaneProgress(obs decide.Observation) {
	if !t.loop.Progress.Lanes || obs.ChildrenUnverified {
		return
	}
	lp, err := state.LoadLaneProgress(t.loop.StateDir)
	if err != nil {
		t.warn("lane progress could not be read: %v", err)
		return
	}
	if next, ok := t.noteLaneRoster(lp, obs.DirectChildren); ok {
		lp = next
	}
	if e := t.latestLaneEvidence(lp); !e.At.IsZero() {
		t.laneActivityAt = e.At
	}
}
