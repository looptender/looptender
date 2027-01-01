package supervise

import (
	"errors"
	"slices"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/state"
)

func (t *tick) nativeMoveLimits(f nativelane.File, lane nativelane.Lane, scopes laneScopes) (models []string, available, waiting bool) {
	latest, others, err := state.LoadUsageLimits(t.loop.StateDir)
	if err != nil {
		return nil, false, false
	}
	if latest != nil {
		others = append(others, *latest)
	}
	f = f.WithRecentLimits(t.loop.StateDir, nativelane.RouteResolver(t.cfg), t.opts.Clock())
	for i, other := range f.Lanes {
		f.Lanes[i] = scopes[other.ID].Apply(other, t.opts.Clock())
		if other.State == nativelane.Running && other.Limit != nil && other.Adapter == lane.Adapter && (other.MoveLogin == "" || other.MoveLogin == lane.MoveLogin) {
			return nil, false, true
		}
	}
	models, available = t.limitedLaneModels(f, others, lane)
	return models, available, false
}

func (t *tick) moveNativeLanes(obs decide.Observation, target string, d decide.Decision, inWindow bool, resume nativelane.ResumeTurn) decide.Observation {
	return t.moveNativeLanesWith(obs, target, d, inWindow, resume, nativelane.StartProviderSession)
}

func (t *tick) moveNativeLanesWith(obs decide.Observation, target string, d decide.Decision, inWindow bool, resume nativelane.ResumeTurn, start nativelane.ProviderStart) decide.Observation {
	if t.opts.DryRun || len(t.nativeLanes.Unannounced) == 0 {
		return obs
	}
	dir := t.loop.StateDir
	var held []nativelane.Lane
	waiting := map[string]bool{}
	defer func() {
		if len(waiting) > 0 {
			t.nativeLanes.Unannounced = slices.DeleteFunc(t.nativeLanes.Unannounced, func(l nativelane.Lane) bool { return waiting[l.ID] })
		}
		if err := nativelane.FinalizeLimits(t.ctx, dir, held, t.now); err != nil {
			t.warn("could not save final lane results: %v", err)
		}
	}()
	if t.cfg.RouteList.Unreadable || t.cfg.RouteList.Invalid != "" || t.cfg.RouteList.ProfileMissing() || t.cfg.CheckSources() != nil {
		return obs
	}
	if !t.cfg.FallbackSet.AllowsNativeMoves() || !slices.Contains(t.loop.Errors.FailoverOn, string(decide.ErrRateLimit)) {
		held = t.nativeLanes.Unannounced
		return obs
	}
	if !inWindow || t.admission.Defer || !decide.NativeLaneMoveAllowed(t.ctl.Gate(), obs) || !decide.LanesAllowed(d.Action, obs.State, inWindow, obs.AwaitingInput) && d.Action != decide.Handoff {
		return obs
	}
	resolve := nativelane.RouteResolver(t.cfg)
	var scopes laneScopes
	if t.cfg.FallbackSet.MovesNativeLanes() {
		scopes = t.claudeLaneScopes(waiting)
	}
	moved := 0
	for _, l := range t.nativeLanes.Unannounced {
		if l.Limit == nil || l.Limit.Final || l.Loop != t.loop.Name {
			continue
		}
		if waiting[l.ID] {
			continue
		}
		scope := scopes[l.ID]
		if scope != nil {
			l = scope.Lane
		}
		if moved >= nativelane.MaxMovesPerCheck {
			held = append(held, l)
			continue
		}
		if t.left() < time.Second || t.networkDown() || t.ctx.Err() != nil || t.cfg.CheckSources() != nil || !t.controlAdmitsLanes() || !t.claimAdmitsLanes() {
			break
		}
		f, _, err := nativelane.Load(dir)
		if err != nil {
			obs.ChildrenUnverified = true
			break
		}
		if l.ProviderRule != nil {
			if stored, ok := f.Find(l.ID); ok && stored.Limit != nil && stored.Limit.Turn.Equal(l.Limit.Turn) && stored.SessionID == l.SessionID {
				l = stored
			}
			if handled, charged, err := t.tryProviderMove(f, l, target, obs, moved, scopes, start); handled {
				if charged {
					moved++
					if err != nil {
						t.warn("lane %s: the new session could not be confirmed and will not be retried", l.ID)
					}
				} else if errors.Is(err, nativelane.ErrMoveHeld) {
					held = append(held, l)
				} else if err != nil {
					waiting[l.ID] = true
					t.warn("lane %s: could not reserve the new session", l.ID)
				}
				continue
			}
		}
		if l.Limit.Scope != "" && scope == nil || !f.CanMove(scope.Apply(l, t.opts.Clock()), t.opts.Clock(), moved) {
			held = append(held, l)
			continue
		}
		limited, ok, pending := t.nativeMoveLimits(f, l, scopes)
		if pending {
			waiting[l.ID] = true
			continue
		}
		if !ok {
			held = append(held, l)
			continue
		}
		from, listed := resolve(l.Route)
		step, ready := t.nativeLaneStep(l, target, obs, limited)
		req := nativelane.Request{ClaudeScope: scope, MoveClock: t.opts.Clock, SavedHold: t.opts.SavedHold, StateDir: dir, Loop: l.Loop, ID: l.ID, Route: step.ID, Agent: step.Agent, OwnFolders: t.loop.LanesOwnFoldersOnly, Bounds: config.ReadLaneBounds(t.loop.ModelPolicy)}
		if l.PendingMove != nil {
			if _, matches := f.PlanMove(l, from, req, step.Lanes, t.opts.Clock(), moved); !matches {
				if err := nativelane.ClearPendingMove(dir, l); err != nil {
					continue
				}
				l.PendingMove = nil
			}
		}
		if !ready || !listed || step.Lanes != config.LanesSame {
			held = append(held, l)
			continue
		}
		allowed := func() bool {
			if scope != nil && scope.Apply(l, t.opts.Clock()).Limit.AllModels || t.ctx.Err() != nil || t.left() <= 0 || !LaneStartAdmitted() || !t.claimAdmitsLanes() || t.cfg.CheckSources() != nil {
				return false
			}
			t.loadProviderRestrictions()
			current, _, err := nativelane.Load(dir)
			if err != nil {
				return false
			}
			blocked, ok, pending := t.nativeMoveLimits(current, l, scopes)
			if pending {
				waiting[l.ID] = true
			}
			if !ok {
				return false
			}
			next, ok := t.nativeLaneStep(l, target, obs, blocked)
			return ok && next.ID == step.ID && next.Lanes == config.LanesSame && t.controlAdmitsLanes()
		}
		charged, err := nativelane.MoveAtLimit(t.ctx, l, from, req, step.Lanes, t.now, moved, allowed, resume)
		if charged {
			moved++
		} else if !waiting[l.ID] && errors.Is(err, nativelane.ErrMoveHeld) {
			held = append(held, l)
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
			if move.Provider != nil {
				m = prompt.WithNativeProviderMoved(m, l.ID, move.Provider.FromAdapter, l.Adapter, move.FromModel, move.ToModel)
			} else {
				m = prompt.WithNativeLaneMoved(m, move.FromModel, move.ToModel, reset)
			}
			notices = append(notices, nativelane.MoveNotice{ID: l.ID, Move: move})
			if len(notices) == 3 {
				return m, notices
			}
		}
	}
	return m, notices
}
