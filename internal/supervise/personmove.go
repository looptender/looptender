package supervise

import (
	"errors"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

const personMoveReason = "person_move"

func (t *tick) takeMove() {
	if t.opts.DryRun {
		return
	}
	req, err := control.TakeMove(t.loop.StateDir)
	if err != nil {
		t.warn("a move request could not be read and was dropped: %v", err)
		t.recordMoveOutcome(control.MoveOutcome{Outcome: "refused", Reason: "unreadable"})
		t.report(personMoveReason, t.loop.Name+": a move request could not be read and was dropped; nothing moved", map[string]any{"outcome": "refused"})
		return
	}
	t.move = req
	if req == nil {
		return
	}
	switch err := control.ClaimMoveGrant(t.loop.StateDir, *req, t.now); {
	case err == nil:
	case errors.Is(err, control.ErrMoveGrantExpiry):
		t.moveGrantExpired = true
	case errors.Is(err, control.ErrMoveNotIssued):
		t.moveNotIssued = true
	default:
		t.warn("the record of moves issued by Looptender Studio could not be read: %v", err)
		t.moveNotIssued = true
	}
}

func (t *tick) personMoveVerdict(target string, obs decide.Observation, in decide.Input, d decide.Decision, skipOnce bool) (config.Candidate, decide.MoveVerdict) {
	req := t.move
	mi := decide.MoveInput{
		Control:            in.Control,
		NotIssued:          t.moveNotIssued,
		GrantExpired:       t.moveGrantExpired,
		RequestAge:         t.now.Sub(req.RequestedAt),
		Route:              req.Route,
		From:               req.From,
		Current:            target,
		ObservedOnly:       t.observedOnly(),
		Decided:            d.Action,
		SkipHandoffOnce:    skipOnce,
		Obs:                obs,
		RefusalStreak:      in.RefusalStreak,
		DeclineHeld:        in.DeclineAcknowledged,
		ProviderRestricted: in.ProviderRestricted || in.ProviderRestrictionUnreadable,
		AccountHeld:        in.AccountHeld || in.AccountHoldsUnreadable,
		NewThreadPending:   t.st.NewThreadIntent != nil,
		NetworkDown:        in.NetworkDown,
		AdmissionDefer:     t.admission.Defer,
	}
	c := moveCandidate(&mi, t.fb, t.st, t.loop, t.now)
	if mi.Configured && t.providerRestricted(routeProvider(c.Agent)) {
		mi.TargetProviderRestricted = true
	}
	mi.TargetAccountHeld = mi.Configured && t.accountHeld(c.Agent)
	v := decide.PersonMove(mi)
	if v == decide.MoveAllowed && t.networkDown() {
		mi.NetworkDown = true
		v = decide.PersonMove(mi)
	}
	return c, v
}

func (t *tick) settleMoveIfUnsettled() {
	if t.move == nil || t.moveSettled {
		return
	}
	t.settleMove("refused", "check_stopped", "the check stopped before it could decide (its state, its session claim or its window could not be read), so the move to "+t.move.Route+" was dropped")
}

func moveCandidate(mi *decide.MoveInput, fb *config.Fallbacks, st state.File, loop config.Loop, now time.Time) config.Candidate {
	var c config.Candidate
	if fb != nil {
		c, mi.Configured = fb.Find(mi.Route)
		mi.Disabled = c.Disabled
	}
	if mi.Configured && isNewThread(c) {
		mi.NewThread = true
		persons, err := control.LoadPersonThreads(loop.StateDir)
		mi.NewThreadGate = decide.PersonNewThreadGate(now.Sub(st.LastNewThreadAt), config.MinNewThreadInterval, !st.LastNewThreadAt.IsZero(), persons.Created, loop.Limits.PersonThreads(), err == nil)
	}
	return c
}

func currentObservedOnly(cfg *config.Config, fb *config.Fallbacks, current string) bool {
	if config.ObservedOnly(cfg.Loop.Adapter) {
		return true
	}
	if current == state.Primary {
		return false
	}
	c, ok := fb.Find(current)
	return ok && config.ObservedOnly(c.Adapter)
}

type MovePreview struct {
	Candidate      config.Candidate
	Current        string
	Verdict        decide.MoveVerdict
	NewThread      bool
	InPlace        bool
	NewThreadsMax  int
	NewThreadsBy   int
	PersonMax      int
	PersonUsed     int
	PersonCountErr error
}

func PreviewPersonMove(cfg *config.Config, st state.File, gate decide.Control, route string, now time.Time) MovePreview {
	fb, _ := EffectiveRoutes(cfg, st)
	return previewMove(cfg, fb, st, gate, route, now)
}

func PreviewPersonMoveWith(cfg *config.Config, fb *config.Fallbacks, st state.File, gate decide.Control, route string, now time.Time) MovePreview {
	return previewMove(cfg, fb, st, gate, route, now)
}

func previewMove(cfg *config.Config, fb *config.Fallbacks, st state.File, gate decide.Control, route string, now time.Time) MovePreview {
	mi := decide.MoveInput{
		Control:          gate,
		Route:            route,
		From:             st.Target(),
		Current:          st.Target(),
		ObservedOnly:     currentObservedOnly(cfg, fb, st.Target()),
		Decided:          decide.None,
		DeclineHeld:      st.DeclineHeldTarget != "",
		NewThreadPending: st.NewThreadIntent != nil,
	}
	c := moveCandidate(&mi, fb, st, cfg.Loop, now)
	persons, personsErr := control.LoadPersonThreads(cfg.Loop.StateDir)
	p := MovePreview{Candidate: c, Current: mi.Current, Verdict: decide.PersonMove(mi), NewThread: mi.NewThread, NewThreadsMax: cfg.Loop.Limits.MaxNewThreads, NewThreadsBy: st.NewThreadsCreated,
		PersonMax: cfg.Loop.Limits.PersonThreads(), PersonUsed: persons.Created, PersonCountErr: personsErr}
	p.InPlace = !p.NewThread && c.BB != nil && c.BB.SwitchInPlace
	return p
}

func (t *tick) settleMove(outcome, code, reason string) {
	if t.move == nil || t.moveSettled {
		return
	}
	t.moveSettled = true
	req := t.move
	if outcome != "moved" {
		t.warn("move to %s: %s", req.Route, reason)
	}
	t.recordMoveOutcome(control.MoveOutcome{ID: req.ID, Route: req.Route, From: req.From, Outcome: outcome, Reason: code})
	t.report(personMoveReason, t.loop.Name+": "+reason, map[string]any{"route": req.Route, "from": req.From, "outcome": outcome, "request": req.ID})
}

func (t *tick) recordMoveOutcome(o control.MoveOutcome) {
	o.At = t.now
	if !config.ValidRouteID(o.Route) {
		o.Route = ""
	}
	if o.From != state.Primary && !config.ValidRouteID(o.From) {
		o.From = ""
	}
	if len(o.ID) > 64 || strings.Trim(o.ID, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-") != "" {
		o.ID = ""
	}
	if err := control.SaveMoveOutcome(t.loop.StateDir, o); err != nil {
		t.warn("the move outcome could not be recorded: %v", err)
	}
}

func (t *tick) settleMoveAtEnd() {
	if t.move == nil || t.moveSettled {
		return
	}
	if gate := t.ctl.Gate(); gate.Stop || !gate.Enabled || gate.Paused || gate.AwaitingUser || gate.Completed {
		v := decide.MoveHeld
		if gate.Stop {
			v = decide.MoveStopped
		}
		t.settleMove("refused", string(v), v.Reason(t.move.Route))
		return
	}
	why := strings.TrimSpace(t.res.Reason)
	if why == "" {
		why = "no reason recorded"
	}
	t.settleMove("refused", "check_stopped", "the check ended before the move to "+t.move.Route+" ("+why+"), so it was dropped")
}

func (t *tick) movedCode() string {
	if note := t.res.Handoff; note != nil && note.NewThread != "" {
		return "moved_new_thread"
	}
	return "moved"
}

func (t *tick) movedNote(to string) string {
	note := t.res.Handoff
	text := "moved to " + to + " as a person asked"
	if note != nil && note.NewThread != "" {
		text += " in a new BB thread"
	}
	return text
}

func (t *tick) notMovedReason(route string) string {
	text := "the move to " + route + " did not happen"
	if note := t.res.Handoff; note != nil && len(note.Skipped) > 0 {
		text += " (" + strings.Join(note.Skipped, "; ") + ")"
	} else if note != nil && len(note.Tried) > 0 {
		text += " (its probe did not confirm it could take over)"
	} else if t.probesDeferred {
		text += " (this check ran out of time)"
	}
	return text
}

type MoveTarget struct {
	ID   string
	Mode string
}

func MoveTargets(cfg *config.Config, st state.File, gate decide.Control, now time.Time) []MoveTarget {
	fb, _ := EffectiveRoutes(cfg, st)
	if fb == nil {
		return nil
	}
	var out []MoveTarget
	for _, c := range fb.Candidates {
		p := previewMove(cfg, fb, st, gate, c.ID, now)
		if p.Verdict != decide.MoveAllowed {
			continue
		}
		mode := "own_session"
		switch {
		case p.NewThread:
			mode = "new_thread"
		case p.InPlace:
			mode = "in_place"
		}
		out = append(out, MoveTarget{ID: c.ID, Mode: mode})
	}
	return out
}
