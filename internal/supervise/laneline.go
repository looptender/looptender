package supervise

import (
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/state"
)

type laneCount struct {
	observed bool
	working  int
	verified bool
	check    state.LaneIdleCheck
	native   nativelane.File
	settled  bool
	idle     *state.LaneIdle
	carried  bool
}

func (t *tick) countLanes(obs decide.Observation, target string, agent config.Agent) {
	fresh := t.laneFreshness(target, agent)
	c := laneCount{observed: true, working: obs.ActiveChildren}
	c.check = state.LaneIdleCheck{Identity: fresh.Identity, Now: t.now, StaleAfter: fresh.StaleAfter, Working: obs.ActiveChildren}
	listed := agent.BB == nil || obs.DirectChildren != nil
	native, _, err := nativelane.Load(t.loop.StateDir)
	if err == nil {
		c.native, c.check.LaneChange = native, nativelane.LastChange(native)
	}
	c.verified = err == nil && listed && !obs.Gone && !obs.ChildrenUnverified && decide.LanesSettledOrWorking(obs.DirectChildren) && nativelane.OutcomesKnown(native)
	t.lanes = c
}

func (t *tick) settleLaneIdle() {
	c := &t.lanes
	if c.settled {
		return
	}
	c.settled = true
	if !c.observed || !c.verified && c.working == 0 || t.loop.Progress.LaneSlots <= 0 {
		return
	}
	prev, err := state.LoadLaneIdle(t.loop.StateDir)
	if err != nil {
		t.warn("%v", err)
		return
	}
	next := prev.After(c.check)
	if !t.opts.DryRun && (prev != nil || next != nil) {
		if err := state.SaveLaneIdle(t.loop.StateDir, next); err != nil {
			t.warn("how long no lane has been working could not be recorded, so this check does not say it: %v", err)
			return
		}
	}
	c.idle = next
}

func (t *tick) laneAtUsageLimit() bool {
	if t.lanesAtLimit > 0 {
		return true
	}
	for _, l := range t.lanes.native.Lanes {
		if l.State != nativelane.Errored || l.ErrorClass != string(decide.ErrRateLimit) {
			continue
		}
		if until, err := nativelane.SpentUntil(t.loop.StateDir, l.Route, t.now); err != nil || until.After(t.now) {
			return true
		}
	}
	return false
}

func (t *tick) withLanesLine(d decide.Decision, m prompt.Message, usageWarned bool) prompt.Message {
	t.settleLaneIdle()
	c, in := &t.lanes, t.decisionInput
	f := c.native
	line, due := decide.LanesLineDue(decide.LaneUse{
		Slots: t.loop.Progress.LaneSlots, Working: c.working, Verified: c.verified, NoneFor: c.idle.NoneFor(),
		OrdinaryWake: decide.OrdinaryWake(d), NoticeOnly: m.NoticeOnly, AfterRefusal: !decide.CarriesAwayLine(d, in),
		PersonReply: len(t.carried) > 0, UsageWarned: usageWarned, LaneLimited: t.laneAtUsageLimit(),
		AtDailyCap: f.Enabled && nativelane.SpawnedSince(f, t.now.Add(-24*time.Hour)) >= f.MaxPerDay,
		Overloaded: in.HostOverload || t.res.Admission != nil && t.res.Admission.Level == decide.LoadOverloaded,
	})
	if !due {
		return m
	}
	c.carried = true
	return prompt.WithLanesLine(m, line.Slots, line.Minutes)
}

func (t *tick) noteLanes(ev *state.Event) {
	c := t.lanes
	ev.LanesVerified = &c.verified
	if c.observed {
		ev.LanesWorking = &c.working
	}
	ev.LanesLine = t.res.LanesLine
}
