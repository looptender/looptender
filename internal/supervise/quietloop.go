package supervise

import (
	"fmt"
	"time"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/window"
)

const (
	quietLoopAfter  = 2 * time.Hour
	quietLoopRemind = 24 * time.Hour
)

func (t *tick) settleQuietLoop(actErr error) {
	if t.opts.DryRun || t.opts.StopOnly {
		return
	}
	q, err := state.LoadQuietLoop(t.loop.StateDir)
	if err != nil {
		t.warn("%v; it starts again from this check", err)
	}
	v := decide.Quiet(t.quietInput(q, actErr))
	switch v.Kind {
	case decide.QuietFinished:
		q = nil
	case decide.QuietExplained:
		if v.Cause == decide.QuietLimit {
			q = t.startQuiet(q)
			q.Target, q.Cause = t.res.Target, string(v.Cause)
			q.CountedFrom = t.now
		}
		if q != nil {
			t.countQuiet(q)
		}
	default:
		q = t.startQuiet(q)
		t.countQuiet(q)
		q.Target, q.Cause = t.res.Target, string(v.Cause)
		t.reportQuietLoop(q, v.Overdue)
	}
	if err := state.SaveQuietLoop(t.loop.StateDir, q); err != nil {
		t.warn("since when no turn has finished was not recorded: %v", err)
	}
}

func (t *tick) startQuiet(q *state.QuietLoop) *state.QuietLoop {
	if q == nil || t.now.Before(q.LastAt) {
		return &state.QuietLoop{Since: t.now, CountedFrom: t.now, LastAt: t.now}
	}
	return q
}

func (t *tick) countQuiet(q *state.QuietLoop) {
	if t.now.Sub(q.LastAt) > t.agentUnreadGap() {
		q.LongGaps++
		q.CountedFrom = t.now
	}
	q.LastAt = t.now
}

func (t *tick) quietInput(q *state.QuietLoop, actErr error) decide.QuietInput {
	in := decide.QuietInput{Now: t.now, Yielded: t.res.Yielded, ObservedOnly: t.observedOnly(), SilentAfter: quietLoopAfter, LimitPatience: t.loop.Errors.ReportWaitAfter.Duration}
	switch decide.Action(t.res.Action) {
	case decide.AwaitUser, decide.Stop:
		in.Held = true
	}
	in.Held = in.Held || t.heldCheck || t.personClaimed || t.stopRequested
	if inside, _, err := window.Inside(t.loop.Window, t.now); err == nil {
		in.OutsideWindow = !inside
	}
	if q != nil {
		in.Since, in.Troubled = q.Since, t.now.Sub(q.Since)
	}
	if t.quietObs != nil {
		in.ObsKnown, in.Obs = true, *t.quietObs
	}
	if read := t.agentRead; read != nil {
		in.ReadFailed = read.result == agentReadFailed
		if read.result != agentReadOK {
			u, _ := state.LoadAgentUnread(t.loop.StateDir)
			in.Reported = u != nil && u.Told
		}
	}
	in.Reported = in.Reported || actErr != nil && !t.quietFailure && t.loop.Report.ReportsEvent("error")
	in.HungTurn = t.decisionInput.HungTurn
	if r := t.st.LimitWaitReport; r != nil && r.Outcome == state.LimitWaitRequested && r.Target == t.res.Target {
		in.LimitTold = r.ResetsAt.After(t.now)
	}
	in.NetworkTold = !t.st.NetworkReportedAt.IsZero()
	return in
}

func (t *tick) reportQuietLoop(q *state.QuietLoop, overdue bool) {
	if !q.Due() {
		after := quietLoopAfter
		if q.Cause == string(decide.QuietPending) {
			after = state.AgentPendingLong
		}
		if !overdue && q.LongGaps < agentUnreadLongGaps && t.now.Sub(q.CountedFrom) < after || t.now.Sub(q.Since) < after {
			return
		}
		q.DueAt = t.now
	}
	day := min(1, int(t.now.Sub(q.DueAt)/quietLoopRemind))
	key := fmt.Sprintf("quiet:%s:%d", q.Since.UTC().Format(time.RFC3339), day)
	if !t.loop.Report.ReportsEvent("error") || !t.canReport("error") || onceDone(q.Report, key) {
		return
	}
	if err := state.SaveQuietLoop(t.loop.StateDir, q); err != nil {
		t.warn("report error: not sent because it could not be recorded first")
		return
	}
	cause, action := q.Words()
	text := fmt.Sprintf("%s: no turn has finished normally since %s (%s). Last seen on %s: %s. %s Nothing was held or moved.",
		t.loop.Name, q.Since.UTC().Format(time.RFC3339), state.ShortDuration(t.now.Sub(q.Since)), q.Target, cause, action)
	t.reportOnce(&q.Report, key, "error", text, map[string]any{"target": q.Target, "quietSince": q.Since, "quietCause": q.Cause})
	if r := q.Report; !r.Sent && t.offlineNow() {
		r.Attempts, r.RetryStopped = r.Attempts-1, false
	}
}
