package supervise

import (
	"context"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/contextwindow"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

// A context reading may use at most contextTimeout of a check, and is not
// started with less than minContextTime left after what the check still
// reserves and the time a routine report needs (minReportTime), so it never
// costs a report its turn. It comes after the action, so it can never delay
// a send.
const (
	contextTimeout = 5 * time.Second
	minContextTime = time.Second
)

// contextReadDue says whether this check reads the target's context size:
// a check that observed the target and either sends to it (a wake, a
// re-prompt or a nudge that was not held back, with the target unchanged)
// or is the first to see its turn ended, or sends nothing to an idle target
// whose latest reading is not after the latest send (unreadAfterSend): the
// send's turn came and went between two checks. After that reading the
// reading is after the send, so the last case holds again only after the
// next send. previous is the state the last observed check recorded. A pure
// function of what the check already decided; the decision never depends
// on it.
func contextReadDue(d decide.Decision, obs decide.Observation, previous string, heldNudge, sameTarget, dryRun, unreadAfterSend bool) bool {
	if dryRun || !sameTarget || d.Action == decide.AwaitUser || d.Action == decide.Stop {
		return false
	}
	switch d.Action {
	case decide.Wake, decide.Reprompt:
		return true
	case decide.Nudge:
		return !heldNudge
	}
	return turnEndSeen(obs, previous) || obs.State == decide.Idle && d.Action == decide.None && unreadAfterSend
}

// unreadAfterSend: the loop has sent to target and target's latest reading
// is not after that send.
func unreadAfterSend(st *state.File, target string) bool {
	c := st.Context
	return c != nil && c.Target == target && !st.LastSentAt.IsZero() && !c.Latest.At.After(st.LastSentAt)
}

// turnEndSeen: this check is the first to see the turn ended.
func turnEndSeen(obs decide.Observation, previous string) bool {
	return obs.State == decide.Idle && previous != "" && previous != string(decide.Idle)
}

// readContext records the target's context size when the adapter can read
// it and the check has the time. Nothing about it can fail the check, warn,
// or change what the check decided or did: an unavailable reading leaves
// the last one in place, with its own time, and adds nothing to the history.
func (t *tick) readContext(a adapter.Adapter, target string, d decide.Decision, obs decide.Observation, previous string) {
	// A turn end is noted before the reading, so a turn-end reading is not
	// made out of date by its own check, and one that is unavailable is.
	if turnEndSeen(obs, previous) && t.st.Target() == target && !t.opts.DryRun {
		t.st.NoteTurnEnd(target, t.now)
	}
	r, ok := a.(adapter.ContextReader)
	if !ok || !contextReadDue(d, obs, previous, t.heldNudge, t.st.Target() == target, t.opts.DryRun, unreadAfterSend(&t.st, target)) {
		return
	}
	limit := min(contextTimeout, t.left()-minReportTime)
	if limit < minContextTime {
		return
	}
	ctx, cancel := context.WithTimeout(t.ctx, limit)
	defer cancel()
	got, err := r.ReadContext(ctx)
	if err != nil {
		return
	}
	t.st.NoteContext(target, state.ContextReading{UsedTokens: got.UsedTokens, WindowTokens: got.WindowTokens, Estimated: got.Estimated, At: t.now})
	noteHandoffProposal(t.st.Context, t.loop.ContextWindowProposeAt(), t.now)
}

// noteHandoffProposal records on the target's context record whether its
// latest reading made, keeps or re-arms a handoff proposal, once per
// crossing. It writes that record only: nothing the check decides, sends or
// holds reads it. A loop without propose_handoff_at_tokens keeps none.
func noteHandoffProposal(c *state.ContextRecord, threshold *int64, now time.Time) {
	if c == nil {
		return
	}
	estimated := c.Latest.Estimated
	in := contextwindow.ProposeInput{Now: now, Threshold: threshold, Supported: true,
		Reading: &contextwindow.Reading{UsedTokens: c.Latest.UsedTokens, WindowTokens: c.Latest.WindowTokens, Estimated: &estimated, At: c.Latest.At,
			Malformed: c.Version != state.ContextVersion}}
	if h := c.HandoffProposed; h != nil {
		in.Crossing = &contextwindow.Crossing{Threshold: h.Threshold, UsedTokens: h.UsedTokens, At: h.At}
	}
	c.HandoffProposed = nil
	if x := contextwindow.Propose(in).Crossing; x != nil {
		c.HandoffProposed = &state.ContextHandoff{Threshold: x.Threshold, UsedTokens: x.UsedTokens, At: x.At}
	}
}
