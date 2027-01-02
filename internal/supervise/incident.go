package supervise

import (
	"context"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/sessionpipe"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/state"
)

func (t *tick) recordIncident(failed bool) (incident.Record, error) {
	outcome := "succeeded"
	if t.opts.DryRun {
		outcome = "dry_run"
	}
	if failed {
		outcome = "failed"
	}
	t.incidentDecisions.Availability = "captured"
	t.incidentProbes.Availability = "captured"
	cause := incident.Cause(t.res.Reason)
	if t.incidentLimitWait != "" && t.res.Action == string(decide.None) {
		cause = string(t.incidentLimitWait)
	}
	if t.incidentTimingCause != "" {
		cause = t.incidentTimingCause
	}
	if t.chatClosedCause != "" && t.res.Action == t.chatClosedAction && t.res.Reason == t.chatClosedReason {
		cause = t.chatClosedCause
	}
	r := incident.Record{Kind: "tick", Decisions: t.incidentDecisions, CheckStartedAt: t.now, Build: t.opts.Version, Adapter: t.incidentAdapter,
		TargetKey: incident.TargetKey(t.incidentTarget), Observation: t.incidentObservation,
		TargetKeyAfter: incident.TargetKey(t.res.Target), Probes: t.incidentProbes,
		ControlBefore: t.incidentControl, Cause: cause, Action: t.res.Action, Outcome: outcome, DryRun: t.opts.DryRun,
		CountersAvailable: t.incidentStateLoaded, Nudges: t.st.Nudges, Reprompts: t.st.Reprompts,
		LimitWaitReport: t.incidentLimitWaitReport, NewThread: t.incidentNewThread, RouteListChanged: t.incidentRouteListChanged, TurnRetry: t.incidentTurnRetry, Lanes: t.incidentLanes, Refusal: t.refusalMark, ModelFallback: t.fallbackMark, ContextBytes: t.contextBytes}
	if t.returnSaved {
		r.Returned = t.incidentReturn
	}
	if c, err := control.Load(t.loop.StateDir); err == nil {
		r.ControlAfter = incident.Gate(c.Gate())
	}
	if s := t.st.StallRetry; s != nil && s.Target == t.incidentTarget && !s.Waiting && !s.ResumedAt.IsZero() {
		at := s.ResumedAt
		r.LastActiveRecoveryAt = &at
	}
	return r, incident.Append(t.loop.StateDir, r)
}

func activityCheckFromIncident(r incident.Record) state.ActivityCheck {
	c := r.ControlBefore
	controlEnabled := c != nil && c.Enabled && !c.Stop && !c.Paused && !c.AwaitingUser && !c.Completed
	observedIdle := r.Observation.Availability == "observed" && r.Observation.State == "idle"
	return state.ActivityCheck{
		At:             r.CheckStartedAt,
		Action:         r.Action,
		Cause:          r.Cause,
		Outcome:        r.Outcome,
		TurnRetry:      r.TurnRetry,
		DryRun:         r.DryRun,
		ControlEnabled: controlEnabled,
		ObservedIdle:   observedIdle,
		ContextBytes:   r.ContextBytes,
	}
}

func (t *tick) observedOnly() bool {
	return config.ObservedOnly(t.loop.Adapter) || config.ObservedOnly(t.incidentAdapter)
}

func (t *tick) observedWake() bool {
	return t.observedOnly() && t.loop.Agent.WakesObserved()
}

func (t *tick) observedReset(agent config.Agent) decide.ObservedReset {
	if !t.observedWake() || agent.Adapter != config.SessionpipeAdapter || agent.Sessionpipe == nil {
		return decide.ObservedResetNone
	}
	return sessionpipe.LimitReset(*agent.Sessionpipe, filepath.Join(t.loop.StateDir, "targets", t.res.Target), t.now)
}

const WakeCopyReason = "last wake answered by a copy: sessionpipe ran it in a copy of the session it made itself, not in the session; no further wake is sent until the session's next turn or a person resumes this loop, and nothing is ever sent to the copy"

func WakeHoldReason(outcome, code string, until time.Time) string {
	if outcome == sessionpipe.WakeAnsweredByCopy {
		return WakeCopyReason
	}
	s := "last wake " + outcome
	if code != "" {
		s += ": " + code
	}
	return s + ", next attempt after " + until.UTC().Format(time.RFC3339) + " or the session's next turn"
}

func (t *tick) gateObservedWake(a adapter.Adapter, d decide.Decision, agent config.Agent) decide.Decision {
	if d.Action != decide.Wake || !t.observedWake() || t.opts.DryRun {
		return d
	}
	if !t.hostSessionAvailable() {
		t.res.HostSession = "unavailable"
		return decide.Decision{Action: decide.None, Reason: HostSessionReason}
	}
	dir := filepath.Join(t.loop.StateDir, "targets", t.res.Target)
	var target config.Sessionpipe
	if agent.Adapter == config.SessionpipeAdapter && agent.Sessionpipe != nil {
		target = *agent.Sessionpipe
	}
	if held, outcome, code, until := sessionpipe.WakeHold(dir, target, t.now, t.loop.Progress.MinWakeInterval.Duration); held {
		return decide.Decision{Action: decide.None, Reason: WakeHoldReason(outcome, code, until)}
	}
	if checks, ok := a.(interface {
		WakeHeldBack(context.Context) (string, bool)
	}); ok {
		if text, heldBack := checks.WakeHeldBack(t.ctx); heldBack {
			return decide.Decision{Action: decide.None, Reason: text}
		}
	}
	return d
}

func (t *tick) decide(stage string, in decide.Input) decide.Decision {
	in.ObservedOnly = in.ObservedOnly || t.observedOnly()
	in.ObservedWake = in.ObservedWake || t.observedWake()
	d := decide.Decide(in)
	t.incidentDecisions.Add(stage, in, d)
	t.incidentLimitWait, t.stepWait = d.LimitWait, d.StepWait
	t.chatClosedCause, t.chatClosedAction, t.chatClosedReason = "", string(d.Action), d.Reason
	switch {
	case d.ChatClosedHold:
		t.chatClosedCause = incident.ChatClosedHoldCause
	case d.ChatClosed:
		t.chatClosedCause = incident.ChatClosedCause
	}
	t.limitResetsAt = time.Time{}
	if d.LimitWait != "" && in.Obs.ResetsAt.After(t.now) {
		t.limitResetsAt = in.Obs.ResetsAt
	}
	t.handoffAvailable = in.Failover.Available
	return d
}
