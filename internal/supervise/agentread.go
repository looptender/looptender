package supervise

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

const (
	agentUnreadAfter    = 15 * time.Minute
	agentUnreadLongGaps = 2
	agentUnreadRemind   = 24 * time.Hour

	agentReadFailed  = "read_failed"
	agentReadUnknown = "state_unknown"
	agentReadOK      = "ok"
	agentReadGone    = "gone"
)

type agentRead struct {
	target   string
	identity string
	result   string
	pending  bool
	err      error
}

func (t *tick) noteAgentRead(target string, agent config.Agent, obs decide.Observation, err error) {
	switch {
	case err != nil:
		t.agentRead = &agentRead{target: target, result: agentReadFailed, err: err}
		t.quietFailure = true
	case obs.Gone || obs.SessionLost:
		t.agentRead = &agentRead{target: target, result: agentReadGone}
	case obs.State != decide.Unknown || agent.Adapter == config.SessionpipeAdapter:
		t.agentRead = &agentRead{target: target, result: agentReadOK, pending: obs.State == decide.Pending && !obs.AwaitingInput && !obs.DeferredInteraction}
	case obs.AwaitingInput || obs.DeferredInteraction || len(obs.AwaitingChildren) > 0:
	default:
		t.agentRead = &agentRead{target: target, result: agentReadUnknown}
	}
	if t.agentRead != nil {
		t.agentRead.identity = laneIdentity(target, agent)
	}
}

func (t *tick) agentStateUnknown() bool {
	return t.agentRead != nil && t.agentRead.result == agentReadUnknown
}

func (t *tick) settleAgentRead() {
	read := t.agentRead
	if read == nil || t.opts.DryRun {
		return
	}
	u, err := state.LoadAgentUnread(t.loop.StateDir)
	if err != nil {
		t.warn("%v; it starts again from this check", err)
	}
	switch read.result {
	case agentReadGone:
		u = nil
	case agentReadOK:
		u = t.reportAgentReadAgain(u, read.target)
	default:
		u = t.reportAgentUnread(u, read)
	}
	if err := state.SaveAgentUnread(t.loop.StateDir, u); err != nil {
		t.warn("whether the agent could be read was not recorded: %v", err)
	}
}

func (t *tick) reportAgentUnread(u *state.AgentUnread, read *agentRead) *state.AgentUnread {
	if u == nil || u.Target != read.target || !u.RecoveredAt.IsZero() || t.now.Before(u.Since) {
		u = &state.AgentUnread{Target: read.target, Since: t.now, CountedFrom: t.now}
	} else if t.now.Sub(u.LastAt) > t.agentUnreadGap() {
		u.LongGaps++
		u.CountedFrom = t.now
	}
	u.LastAt = t.now
	u.Checks++
	if !slices.Contains(u.Causes, read.result) {
		u.Causes = append(u.Causes, read.result)
		slices.Sort(u.Causes)
	}
	lasted := t.now.Sub(u.Since)
	if !u.Told && u.LongGaps < agentUnreadLongGaps && t.now.Sub(u.CountedFrom) < agentUnreadAfter {
		return u
	}
	why := "its state reads unknown"
	if read.err != nil {
		why = read.err.Error()
	}
	key := fmt.Sprintf("unread:%s:%d:%s", u.Since.UTC().Format(time.RFC3339), int(lasted/agentUnreadRemind), strings.Join(u.Causes, "+"))
	text := fmt.Sprintf("%s: could not observe %s: %s. No check has read it since %s (%s), so nothing is sent to it. Run `looptender doctor` for this loop.",
		t.loop.Name, u.Target, why, u.Since.UTC().Format(time.RFC3339), state.ShortDuration(lasted))
	t.sendAgentRead(u, key, "error", text, map[string]any{"target": u.Target, "agentRead": read.result, "unreadSince": u.Since, "unreadChecks": u.Checks})
	u.Told = u.Told || u.Report != nil && u.Report.Sent
	return u
}

func (t *tick) agentUnreadGap() time.Duration {
	return missedGapFactor * max(t.usualInterval(), t.loop.Daemon.Interval.Duration, agentUnreadAfter)
}

func (t *tick) reportAgentReadAgain(u *state.AgentUnread, target string) *state.AgentUnread {
	if u == nil || !u.Told || u.Target != target || !t.loop.Report.ReportsEvent("recovered") {
		return nil
	}
	if u.RecoveredAt.IsZero() {
		u.RecoveredAt = t.now
	}
	text := fmt.Sprintf("%s: checks can read %s again, after %s.", t.loop.Name, target, state.ShortDuration(u.RecoveredAt.Sub(u.Since)))
	key := "read_again:" + u.Since.UTC().Format(time.RFC3339)
	t.sendAgentRead(u, key, "recovered", text, map[string]any{"target": target, "agentRead": agentReadOK, "unreadSince": u.Since})
	if onceDone(u.Report, key) {
		return nil
	}
	return u
}

func onceDone(r *state.OnceReport, key string) bool {
	return r != nil && r.Key == key && (r.Sent || r.RetryStopped || r.Attempts >= state.MaxOnceAttempts)
}

func (t *tick) sendAgentRead(u *state.AgentUnread, key, typ, text string, data map[string]any) {
	if !t.loop.Report.ReportsEvent(typ) || !t.canReport(typ) || onceDone(u.Report, key) {
		return
	}
	if err := state.SaveAgentUnread(t.loop.StateDir, u); err != nil {
		t.warn("report %s: not sent because it could not be recorded first", typ)
		return
	}
	t.reportOnce(&u.Report, key, typ, text, data)
	if r := u.Report; !r.Sent && t.offlineNow() {
		r.Attempts, r.RetryStopped = r.Attempts-1, false
	}
}

func (t *tick) offlineNow() bool {
	if t.networkChecked {
		return t.networkOffline
	}
	if t.opts.Online == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(t.ctx, t.reserveNetwork)
	defer cancel()
	return !t.opts.Online(ctx)
}
