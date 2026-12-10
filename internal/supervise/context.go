package supervise

import (
	"context"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/contextwindow"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

var hostCompaction = contextwindow.HostCompaction

const (
	contextTimeout = 5 * time.Second
	minContextTime = time.Second
)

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

func unreadAfterSend(st *state.File, target string) bool {
	c := st.Context
	return c != nil && c.Target == target && !st.LastSentAt.IsZero() && !c.Latest.At.After(st.LastSentAt)
}

func turnEndSeen(obs decide.Observation, previous string) bool {
	return obs.State == decide.Idle && previous != "" && previous != string(decide.Idle)
}

func (t *tick) readContext(a adapter.Adapter, target string, d decide.Decision, obs decide.Observation, previous string) {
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
	t.st.NoteContext(target, state.ContextReading{UsedTokens: got.UsedTokens, WindowTokens: got.WindowTokens, Estimated: got.Estimated, At: t.now, Provider: got.Provider})
	noteHandoffProposal(t.st.Context, t.loop.ContextWindowProposeAt(), t.now)
}

func noteHandoffProposal(c *state.ContextRecord, threshold *int64, now time.Time) {
	if c == nil {
		return
	}
	estimated := c.Latest.Estimated
	in := contextwindow.ProposeInput{Now: now, Threshold: threshold, Supported: true, Host: c.Latest.Provider, Compaction: hostCompaction(c.Latest.Provider),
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
