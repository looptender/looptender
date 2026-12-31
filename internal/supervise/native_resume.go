package supervise

import (
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/state"
)

func (t *tick) nativeMoveLimits(f nativelane.File) ([]string, bool) {
	latest, others, err := state.LoadUsageLimits(t.loop.StateDir)
	if err != nil {
		return nil, false
	}
	if latest != nil {
		others = append(others, *latest)
	}
	return t.limitedLaneModels(f, others)
}

func (t *tick) moveNativeLanes(obs decide.Observation, target string, d decide.Decision, inWindow bool, resume nativelane.ResumeTurn) decide.Observation {
	if t.opts.DryRun || !inWindow || t.admission.Defer || len(t.nativeLanes.Unannounced) == 0 ||
		!decide.NativeLaneMoveAllowed(t.ctl.Gate(), obs) || !decide.LanesAllowed(d.Action, obs.State, inWindow, obs.AwaitingInput) && d.Action != decide.Handoff {
		return obs
	}
	dir := t.loop.StateDir
	if !t.cfg.FallbackSet.MovesNativeLanes() {
		if !t.cfg.RouteList.Unreadable && t.cfg.RouteList.Invalid == "" && !t.cfg.RouteList.ProfileMissing() && t.cfg.CheckSources() == nil {
			for _, l := range t.nativeLanes.Unannounced {
				if l.PendingMove != nil && l.Loop == t.loop.Name {
					if err := nativelane.ClearPendingMove(dir, l); err != nil {
						t.warn("lane %s: could not clear the pending step", l.ID)
					}
				}
			}
		}
		return obs
	}
	resolve := nativelane.RouteResolver(t.cfg)
	moved := 0
	for _, l := range t.nativeLanes.Unannounced {
		if l.Limit == nil || l.Loop != t.loop.Name {
			continue
		}
		if t.cfg.RouteList.Unreadable || t.cfg.RouteList.Invalid != "" || t.cfg.RouteList.ProfileMissing() || moved >= nativelane.MaxMovesPerCheck || t.left() < time.Second || t.networkDown() || t.ctx.Err() != nil || t.cfg.CheckSources() != nil || !t.controlAdmitsLanes() || !t.claimAdmitsLanes() {
			break
		}
		f, _, err := nativelane.Load(dir)
		if err != nil {
			obs.ChildrenUnverified = true
			break
		}
		if !f.CanMove(l, t.now, moved) {
			continue
		}
		limited, ok := t.nativeMoveLimits(f)
		if !ok {
			break
		}
		from, listed := resolve(l.Route)
		step, ready := t.nativeLaneStep(l, target, obs, limited)
		req := nativelane.Request{StateDir: dir, Loop: l.Loop, ID: l.ID, Route: step.ID, Agent: step.Agent, OwnFolders: t.loop.LanesOwnFoldersOnly, Bounds: config.ReadLaneBounds(t.loop.ModelPolicy)}
		if l.PendingMove != nil {
			if _, matches := f.PlanMove(l, from, req, step.Lanes, t.now, moved); !matches {
				if err := nativelane.ClearPendingMove(dir, l); err != nil {
					continue
				}
				l.PendingMove = nil
			}
		}
		if !ready || !listed || step.Lanes != config.LanesSame {
			continue
		}
		allowed := func() bool {
			if t.ctx.Err() != nil || t.left() <= 0 || !LaneStartAdmitted() || !t.claimAdmitsLanes() || t.cfg.CheckSources() != nil {
				return false
			}
			t.loadProviderRestrictions()
			current, _, err := nativelane.Load(dir)
			if err != nil {
				return false
			}
			blocked, ok := t.nativeMoveLimits(current)
			if !ok {
				return false
			}
			next, ok := t.nativeLaneStep(l, target, obs, blocked)
			return ok && next.ID == step.ID && next.Lanes == config.LanesSame && t.controlAdmitsLanes()
		}
		charged, err := nativelane.MoveAtLimit(t.ctx, l, from, req, step.Lanes, t.now, moved, allowed, resume)
		if charged {
			moved++
		}
		if err != nil && charged {
			t.warn("lane %s: the move could not be confirmed and will not be retried", l.ID)
		}
	}
	if moved > 0 {
		f, _, err := nativelane.Load(dir)
		if err != nil {
			obs.ChildrenUnverified = true
			t.nativeLanes = nativelane.Summary{}
			return obs
		}
		s := f.Summary()
		s.Records = t.nativeLanes.Records
		obs.ActiveChildren += s.Running - t.nativeLanes.Running
		t.nativeLanes = s
	}
	return obs
}

func (t *tick) nativeMovesText(d decide.Decision, m prompt.Message) (prompt.Message, []nativelane.MoveNotice) {
	if !t.nativeLanes.Exists || !decide.OrdinaryWake(d) || m.NoticeOnly || !decide.CarriesAwayLine(d, t.decisionInput) {
		return m, nil
	}
	f, _, err := nativelane.Load(t.loop.StateDir)
	if err != nil {
		return m, nil
	}
	var notices []nativelane.MoveNotice
	for _, l := range f.Lanes {
		for _, move := range l.Moves {
			if !move.Started || move.Told {
				continue
			}
			var reset time.Time
			if move.ResetsAt != nil {
				reset = *move.ResetsAt
			}
			m = prompt.WithLanesMoved(m, 1, move.FromModel, move.ToModel, reset)
			notices = append(notices, nativelane.MoveNotice{ID: l.ID, Move: move})
			if len(notices) == 3 {
				return m, notices
			}
		}
	}
	return m, notices
}
