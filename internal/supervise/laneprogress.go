package supervise

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/session"
	"github.com/looptender/looptender/internal/state"
)

type laneRosterReader interface {
	AssignmentChildren(context.Context) *decide.DirectChildren
}

func laneIdentity(target string, agent config.Agent) string {
	id, _ := session.Of(agent)
	sum := sha256.Sum256([]byte(target + "\x00" + agent.Adapter + "\x00" + id.Kind + "\x00" + id.ID))
	return hex.EncodeToString(sum[:12])
}

func (t *tick) laneFreshness(target string, agent config.Agent) state.LaneFreshness {
	interval := t.loop.Daemon.Interval.Duration
	if interval <= 0 {
		interval = config.DefaultDaemonInterval
	}
	return state.LaneFreshness{Identity: laneIdentity(target, agent), Now: t.now, StaleAfter: 2*interval + tickBudget(t.loop), ProgressObservedAt: t.progressPrevObserved}
}

func (t *tick) laneEvidence(lp *state.LaneProgress) (state.ProgressEvidence, bool) {
	best, ok := lp.Evidence()
	if lp == nil {
		return best, ok
	}
	f, exists, err := nativelane.Load(t.loop.StateDir)
	if err != nil {
		t.warn("the loop's Looptender lanes could not be read; they do not count as progress in this check: %v", err)
		return best, ok
	}
	if !exists {
		return best, ok
	}
	at, finished := nativelane.LastActivity(f)
	if at.After(t.now) || at.Before(lp.Since) || !at.After(best.At) {
		return best, ok
	}
	kind := decide.NativeLaneStarted
	if finished {
		kind = decide.NativeLaneFinished
	}
	return state.ProgressEvidence{Kind: kind, At: at}, true
}

func (t *tick) laneGitTime(p state.Progress) time.Time {
	lp, err := state.LoadLaneProgress(t.loop.StateDir)
	if err != nil {
		return p.ChangedAt
	}
	if t.gitMoved && t.opts.DryRun && lp != nil {
		lp.GitAt = t.now
	}
	return state.GitProgressTime(p, lp)
}

func (t *tick) countLaneProgress(p state.Progress, timeout time.Duration, target string, agent config.Agent) (state.Progress, bool) {
	if !p.Reached(t.now, timeout) {
		return p, false
	}
	lp, err := state.LoadLaneProgress(t.loop.StateDir)
	if err != nil {
		t.warn("lane progress could not be read; only Git counts as progress in this check: %v", err)
		return p, false
	}
	fresh := t.laneFreshness(target, agent)
	prev := lp
	if !lp.Fresh(fresh) {
		lp = nil
	}
	if lp != nil {
		if next, ok := t.extendForLanes(p, *lp, timeout); ok {
			return next, false
		}
	}
	if y := t.loop.Yield; y != nil {
		busy, err := t.opts.Busy(t.ctx, *y)
		if err != nil {
			t.warn("busy check failed; not yielding: %v", err)
		} else if busy {
			return p, true
		}
	}
	if t.ctx.Err() != nil || t.left() < 4*time.Second {
		return p, false
	}
	if _, err := nativelane.Settle(t.ctx, t.loop.StateDir, nativelane.RouteResolver(t.cfg), t.now, !t.opts.DryRun); err != nil {
		t.warn("the loop's Looptender lanes could not be settled before the no-progress hold: %v", err)
	}
	roster, read := t.readLaneRoster(target, agent)
	if !read {
		t.laneExtensionsOut = prev != nil && state.LaneExtensionsUsed(prev) >= t.loop.Progress.LaneExtensionsAllowed()
		return p, false
	}
	next, _, err := state.ObserveLanes(t.loop.StateDir, prev, lp != nil, fresh.Identity, roster, t.now, t.opts.DryRun)
	if err != nil {
		t.warn("lane progress could not be recorded: %v", err)
		return p, false
	}
	if extended, ok := t.extendForLanes(p, next, timeout); ok {
		return extended, false
	}
	t.laneExtensionsOut = state.LaneExtensionsUsed(&next) >= t.loop.Progress.LaneExtensionsAllowed()
	t.laneHoldMark = &next
	return p, false
}

func (t *tick) markLaneHold() {
	if t.laneHoldMark == nil {
		return
	}
	if _, err := state.MarkLaneHold(t.loop.StateDir, *t.laneHoldMark, t.now, t.opts.DryRun); err != nil {
		t.warn("lane progress could not be recorded: %v", err)
	}
}

func (t *tick) extendForLanes(p state.Progress, lp state.LaneProgress, timeout time.Duration) (state.Progress, bool) {
	e, ok := t.laneEvidence(&lp)
	if !ok {
		return p, false
	}
	e.Held = t.ctl.ProgressHeld(t.loop.StateDir, e.At, t.now, t.now)
	next, _, extended, err := state.ExtendProgressForLanes(t.loop.StateDir, p, lp, e, timeout, t.loop.Progress.LaneExtensionsAllowed(), t.now, t.opts.DryRun)
	if err != nil {
		t.warn("lane progress could not be recorded; only Git counts as progress in this check: %v", err)
		return p, false
	}
	return next, extended
}

func (t *tick) readLaneRoster(target string, agent config.Agent) (map[string]string, bool) {
	a, err := t.newAdapter(agent, t.loop.StateDir, target)
	if err != nil {
		return nil, false
	}
	scan, ok := a.(laneRosterReader)
	if !ok {
		return nil, true
	}
	ctx, cancel := context.WithTimeout(t.ctx, min(20*time.Second, t.left()-2*time.Second))
	defer cancel()
	fresh := scan.AssignmentChildren(ctx)
	if fresh != nil {
		for id, child := range fresh.States {
			if child.PendingInteraction {
				t.awaitingChildren = append(t.awaitingChildren, id)
			}
		}
		sort.Strings(t.awaitingChildren)
	}
	if ctx.Err() != nil {
		return nil, false
	}
	return decide.LaneRoster(fresh)
}

func (t *tick) observeLaneProgress(obs decide.Observation, target string, agent config.Agent) {
	if !t.loop.Progress.Lanes || t.loop.Limits.NoProgressTimeout.Duration <= 0 {
		return
	}
	lp, err := state.LoadLaneProgress(t.loop.StateDir)
	if err != nil {
		t.warn("lane progress could not be read: %v", err)
		return
	}
	var roster map[string]string
	if !obs.ChildrenUnverified {
		roster, _ = decide.LaneRoster(obs.DirectChildren)
	}
	fresh := t.laneFreshness(target, agent)
	if _, _, err := state.ObserveLanes(t.loop.StateDir, lp, lp.Fresh(fresh), fresh.Identity, roster, t.now, t.opts.DryRun); err != nil {
		t.warn("lane progress could not be recorded: %v", err)
	}
}
