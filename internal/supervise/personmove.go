package supervise

import (
	"strings"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
)

const personMoveReason = "person_move"

func (t *tick) takeMove() {
	if t.opts.DryRun {
		return
	}
	req, err := control.TakeMove(t.loop.StateDir)
	if err != nil {
		t.warn("a move request could not be read and was dropped: %v", err)
		t.report(personMoveReason, t.loop.Name+": a move request could not be read and was dropped; nothing moved", map[string]any{"outcome": "refused"})
		return
	}
	t.move = req
}

func (t *tick) personMoveVerdict(target string, obs decide.Observation, in decide.Input) (config.Candidate, decide.MoveVerdict) {
	req := t.move
	mi := decide.MoveInput{
		Control:          in.Control,
		RequestAge:       t.now.Sub(req.RequestedAt),
		Route:            req.Route,
		Current:          target,
		Obs:              obs,
		RefusalStreak:    in.RefusalStreak,
		DeclineHeld:      in.DeclineAcknowledged,
		NewThreadPending: t.st.NewThreadIntent != nil,
		NetworkDown:      in.NetworkDown,
		AdmissionDefer:   t.admission.Defer,
	}
	var c config.Candidate
	if t.fb != nil {
		c, mi.Configured = t.fb.Find(req.Route)
		mi.Disabled = c.Disabled
	}
	if mi.Configured && isNewThread(c) {
		mi.NewThread = true
		mi.NewThreadGate = decide.NewThreadGate(t.st.NewThreadsCreated, t.loop.Limits.MaxNewThreads, t.now.Sub(t.st.LastNewThreadAt), config.MinNewThreadInterval, !t.st.LastNewThreadAt.IsZero())
	}
	return c, decide.PersonMove(mi)
}

func (t *tick) settleMove(outcome, reason string) {
	if t.move == nil || t.moveSettled {
		return
	}
	t.moveSettled = true
	req := t.move
	if outcome != "moved" {
		t.warn("move to %s: %s", req.Route, reason)
	}
	t.report(personMoveReason, t.loop.Name+": "+reason, map[string]any{"route": req.Route, "from": req.From, "outcome": outcome, "request": req.ID})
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
		t.settleMove("refused", v.Reason(t.move.Route))
		return
	}
	why := strings.TrimSpace(t.res.Reason)
	if why == "" {
		why = "no reason recorded"
	}
	t.settleMove("refused", "the check ended before the move to "+t.move.Route+" ("+why+"), so it was dropped")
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
