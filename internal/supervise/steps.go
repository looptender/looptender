package supervise

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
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
	if t.fb == nil || t.reg == nil || !in.InWindow || t.st.SkipHandoffOnce ||
		in.ProviderRestricted || in.AccountHeld || in.AccountHoldsUnreadable || held {
		return false
	}
	return in.Failover.Eligible &&
		decide.LimitNeedsAStep(in.Obs, t.now, in.Failover.WaitIfResetWithin, in.RefusalStreak)
}

func (t *tick) recheckSteps(target, group string, summary health.Summary) health.Summary {
	for _, c := range t.fb.Candidates {
		if summary.Meets && t.anyStepReady(summary) {
			break
		}
		if c.ID == target || c.Disabled || (group != "" && c.Group == group) || probeSpends(c) || !t.stepReady(c) ||
			t.reg.Healthy(c.ID, t.now, t.fb.Probe.TTL.Duration) {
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

func (t *tick) stepRested(id string) bool {
	l := t.st.LimitLeaves[id]
	return l.Route != t.routeIdentity(id) || decide.StepRested(t.returnPolicy(), l, t.now)
}

func (t *tick) restingSteps() map[string]bool {
	resting := map[string]bool{}
	for id := range t.st.LimitLeaves {
		if id != state.Primary && !t.stepRested(id) {
			resting[id] = true
		}
	}
	return resting
}

func RestingSteps(cfg *config.Config, st state.File, now time.Time) map[string]bool {
	return (&tick{loop: cfg.Loop, fb: cfg.FallbackSet, st: st, now: now}).restingSteps()
}

func (t *tick) stepReady(c config.Candidate) bool {
	g := t.meteredGate(c.ID)
	return t.routeHold(c.Agent) == "" && (g == nil || !g.Hold) && t.stepRested(c.ID) && t.newThreadBlock(c, string(decide.ErrRateLimit)) == "" &&
		decide.BriefGate(t.handoffBriefs(c.ID), t.now, t.loop.Errors.MaxReprompts, t.loop.Errors.Backoff.Duration) == decide.BriefAllowed
}

func (t *tick) anyStepReady(summary health.Summary) bool {
	for _, id := range summary.Healthy {
		if c, ok := t.fb.Find(id); ok && t.stepReady(c) {
			return true
		}
	}
	return false
}

func (t *tick) aStepComesLater(target, group string) bool {
	if t.firstStepComesBack(target, group) {
		return true
	}
	for _, c := range t.fb.Candidates {
		if c.ID == target || c.Disabled || (group != "" && c.Group == group) || probeSpends(c) || t.routeHold(c.Agent) != "" || t.stepChecks(c.ID).Declined ||
			t.newThreadBlock(c, string(decide.ErrRateLimit)) == string(decide.NewThreadCapped) ||
			decide.BriefGate(t.handoffBriefs(c.ID), t.now, t.loop.Errors.MaxReprompts, t.loop.Errors.Backoff.Duration) == decide.BriefCapped {
			continue
		}
		if e := t.reg.Candidates[c.ID]; !t.stepRested(c.ID) || e != nil && e.Last != nil && e.Last.ErrorClass == string(decide.ErrRateLimit) {
			return true
		}
	}
	return false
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

func (t *tick) firstStepPossible(target, group string) bool {
	first := t.loop.PrimaryCandidate()
	return target != state.Primary && t.st.TargetSetBy != state.SetByTiming && first.Probe.Kind != "" && (group == "" || first.Group != group) &&
		t.st.SwitchBackRejected < max(t.loop.Errors.MaxReprompts, 1)
}

func (t *tick) firstStepDue(target, group string) bool {
	if !t.firstStepPossible(target, group) || !t.stepRested(state.Primary) {
		return false
	}
	p := t.returnPolicy()
	if p.MaxProbesPerDay > 0 && t.st.ReturnProbesInDay(t.now) >= p.MaxProbesPerDay {
		return false
	}
	return decide.FirstStepDue(p, t.st.LastHandoffAt, t.routesAbove(target)[0], t.now)
}

func (t *tick) firstStepComesBack(target, group string) bool {
	if !t.firstStepPossible(target, group) {
		return false
	}
	first := t.routesAbove(target)[0]
	if first.Skip != "" {
		return false
	}
	if !t.stepRested(state.Primary) || first.ResetsAt.After(t.now) {
		return true
	}
	e := t.reg.Candidates[state.Primary]
	return e == nil || e.Last == nil || e.Last.At.Before(t.st.LastHandoffAt) || e.Last.OK || e.Last.ErrorClass == string(decide.ErrRateLimit)
}

func (t *tick) routeIdentity(id string) string {
	c := t.loop.PrimaryCandidate()
	if id != state.Primary {
		found, ok := config.Candidate{}, false
		if t.fb != nil {
			found, ok = t.fb.Find(id)
		}
		if !ok {
			return ""
		}
		c = found
	}
	sum := sha256.Sum256([]byte(strings.Join([]string{c.Adapter, c.Provider, c.Account, c.Model()}, "\x00")))
	return hex.EncodeToString(sum[:8])
}

func (t *tick) noteStepWait(target string, obs decide.Observation) {
	w := t.st.StepWait
	switch {
	case t.opts.DryRun:
	case t.res.Target != target || decide.LimitWaitOver(obs):
		t.st.StepWait = nil
	case t.stepWait && (w == nil || w.Target != target):
		t.st.StepWait = &decide.StepWait{Target: target, Since: t.now}
	}
}

func (t *tick) anotherErrorDuringTheWait(target string, obs decide.Observation) {
	if w := t.st.StepWait; w != nil && w.Target == target && obs.State == decide.Error && obs.ErrorClass != decide.ErrRateLimit && !decide.Declined(obs.ErrorClass) {
		t.st.Reprompts = 0
	}
}

func (t *tick) noteStepTry() {
	if w := t.st.StepWait; w != nil {
		w.Tries++
		w.LastAt = t.now
	}
}

func (t *tick) stepTry(target string, obs decide.Observation) (waiting, due bool) {
	w := t.st.StepWait
	if w == nil || w.Target != target {
		return false, false
	}
	return true, w.TryDue(t.returnPolicy(), obs.ResetsAt, t.now)
}
