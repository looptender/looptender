package supervise

import (
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/state"
)

func (t *tick) returnPolicy() decide.ReturnPolicy {
	sb := t.loop.SwitchBack
	return decide.ReturnPolicy{
		MinAfter: sb.MinAfter.Duration, RetryEvery: sb.RetryEvery.Duration, RetryMax: sb.RetryMax.Duration,
		MinOnRoute: sb.MinOnRoute.Duration, MaxProbesPerDay: sb.MaxProbesPerDay, Early: sb.Early,
	}
}

func (t *tick) limitNeedsAStep(in decide.Input) bool {
	held := !in.Control.Enabled || in.Control.Stop || in.Control.Paused || in.Control.AwaitingUser || in.Control.Completed
	if t.fb == nil || t.reg == nil || t.opts.DryRun || !in.InWindow || t.admission.Defer || t.st.SkipHandoffOnce ||
		in.ProviderRestricted || in.AccountHeld || in.AccountHoldsUnreadable || held {
		return false
	}
	return in.Failover.Eligible &&
		decide.LimitNeedsAStep(in.Obs, t.now, in.Failover.WaitIfResetWithin, in.RefusalStreak)
}

func (t *tick) recheckSteps(target, group string, summary health.Summary) health.Summary {
	for _, c := range t.fb.Candidates {
		if summary.Meets {
			break
		}
		if c.ID == target || c.Disabled || (group != "" && c.Group == group) || probeSpends(c) || t.routeHold(c.Agent) != "" ||
			t.reg.Healthy(c.ID, t.now, t.fb.Probe.TTL.Duration) || t.newThreadGate(c, string(decide.ErrRateLimit)) != "" ||
			decide.BriefGate(t.handoffBriefs(c.ID), t.now, t.loop.Errors.MaxReprompts, t.loop.Errors.Backoff.Duration) != decide.BriefAllowed {
			continue
		}
		if !decide.StepRecheckDue(t.returnPolicy(), t.stepChecks(c.ID), t.now) {
			continue
		}
		timeout := t.fb.Probe.Timeout.Duration
		if t.networkDown() || t.left() < timeout {
			break
		}
		r := t.runProbe(c, probe.Exact, timeout)
		r.At, r.Tier = t.now, probe.Exact
		t.reg.Record(c.ID, r)
		t.probeSucceeded = t.probeSucceeded || r.OK
		t.keepFailure(c.ID, r)
		t.res.Probes = append(t.res.Probes, ProbeNote{ID: c.ID, Tier: r.Tier, OK: r.OK, ErrorClass: r.ErrorClass, Detail: r.Detail})
		t.incidentProbes.Add(c.ID, string(r.Tier), r.OK, r.ErrorClass)
		if r.OK {
			summary = t.noteRedundancy(target, group)
		}
	}
	return summary
}

func (t *tick) stepChecks(id string) decide.StepChecks {
	e := t.reg.Candidates[id]
	if e == nil || e.Last == nil {
		return decide.StepChecks{}
	}
	c := decide.StepChecks{LastAt: e.Last.At, Declined: decide.Declined(decide.ErrorClass(e.Last.ErrorClass))}
	if e.Last.ResetsAt != nil {
		c.ResetsAt = *e.Last.ResetsAt
	}
	for _, r := range e.History {
		if r.OK {
			break
		}
		c.Failed++
	}
	return c
}

func (t *tick) firstStepDue(target, group string) bool {
	first := t.loop.PrimaryCandidate()
	if target == state.Primary || t.st.TargetSetBy == state.SetByTiming || first.Probe.Kind == "" || (group != "" && first.Group == group) ||
		t.st.SwitchBackRejected >= max(t.loop.Errors.MaxReprompts, 1) {
		return false
	}
	p := t.returnPolicy()
	if p.MaxProbesPerDay > 0 && t.st.ReturnProbesInDay(t.now) >= p.MaxProbesPerDay {
		return false
	}
	return decide.FirstStepDue(p, t.st.LastHandoffAt, t.routesAbove(target)[0], t.now)
}
