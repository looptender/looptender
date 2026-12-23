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
	agentUnreadAfter     = 15 * time.Minute
	agentUnreadMinChecks = 2
	agentUnreadRemind    = 24 * time.Hour

	agentReadFailed  = "read_failed"
	agentReadUnknown = "state_unknown"
	agentReadOK      = "ok"
)

type agentRead struct {
	target string
	result string
	err    error
}

func (t *tick) noteAgentRead(target string, agent config.Agent, obs decide.Observation, err error) {
	switch {
	case err != nil:
		t.agentRead = &agentRead{target: target, result: agentReadFailed, err: err}
		t.quietFailure = true
	case obs.Gone || obs.SessionLost:
		if !t.opts.DryRun {
			t.st.AgentUnread = nil
		}
	case obs.State != decide.Unknown || agent.Adapter == config.SessionpipeAdapter:
		t.agentRead = &agentRead{target: target, result: agentReadOK}
	case obs.AwaitingInput || obs.DeferredInteraction || len(obs.AwaitingChildren) > 0:
	default:
		t.agentRead = &agentRead{target: target, result: agentReadUnknown}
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
	if read.result == agentReadOK {
		t.reportAgentReadAgain(read.target)
		return
	}
	u := t.st.AgentUnread
	if u == nil || u.Target != read.target || !u.RecoveredAt.IsZero() || t.now.Before(u.Since) ||
		(!u.Told && t.now.Sub(u.LastAt) > t.agentUnreadGap()) {
		u = &state.AgentUnread{Target: read.target, Since: t.now}
		t.st.AgentUnread = u
	}
	u.LastAt = t.now
	u.Checks++
	if !slices.Contains(u.Causes, read.result) {
		u.Causes = append(u.Causes, read.result)
		slices.Sort(u.Causes)
	}
	lasted := t.now.Sub(u.Since)
	if u.Checks < agentUnreadMinChecks || lasted < agentUnreadAfter {
		return
	}
	why := "its state reads unknown"
	if read.err != nil {
		why = read.err.Error()
	}
	key := fmt.Sprintf("unread:%s:%d:%s", u.Since.UTC().Format(time.RFC3339), int(lasted/agentUnreadRemind), strings.Join(u.Causes, "+"))
	text := fmt.Sprintf("%s: could not observe %s: %s. No check has read it since %s (%s), so nothing is sent to it. Run `looptender doctor` for this loop.",
		t.loop.Name, u.Target, why, u.Since.UTC().Format(time.RFC3339), state.ShortDuration(lasted))
	t.reportAgentUnread(u, key, "error", text, map[string]any{"target": u.Target, "agentRead": read.result, "unreadSince": u.Since, "unreadChecks": u.Checks})
	u.Told = u.Told || u.Report != nil && u.Report.Sent
}

func (t *tick) agentUnreadGap() time.Duration {
	return missedGapFactor * max(t.usualInterval(), t.loop.Daemon.Interval.Duration, agentUnreadAfter)
}

func (t *tick) reportAgentReadAgain(target string) {
	u := t.st.AgentUnread
	if u == nil {
		return
	}
	if !u.Told || u.Target != target || !t.loop.Report.ReportsEvent("recovered") {
		t.st.AgentUnread = nil
		return
	}
	if u.RecoveredAt.IsZero() {
		u.RecoveredAt = t.now
	}
	text := fmt.Sprintf("%s: checks can read %s again, after %s.", t.loop.Name, target, state.ShortDuration(u.RecoveredAt.Sub(u.Since)))
	key := "read_again:" + u.Since.UTC().Format(time.RFC3339)
	t.reportAgentUnread(u, key, "recovered", text, map[string]any{"target": target, "agentRead": agentReadOK, "unreadSince": u.Since})
	if r := u.Report; r != nil && r.Key == key && (r.Sent || r.RetryStopped || r.Attempts >= state.MaxOnceAttempts) {
		t.st.AgentUnread = nil
	}
}

func (t *tick) reportAgentUnread(u *state.AgentUnread, key, typ, text string, data map[string]any) {
	if !t.loop.Report.ReportsEvent(typ) || !t.canReport(typ) {
		return
	}
	if r := u.Report; r != nil && r.Key == key && (r.Sent || r.RetryStopped || r.Attempts >= state.MaxOnceAttempts) {
		return
	}
	saved, err := state.Load(t.loop.StateDir)
	if err == nil {
		saved.AgentUnread = u
		err = state.Save(t.loop.StateDir, saved)
	}
	if err != nil {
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
