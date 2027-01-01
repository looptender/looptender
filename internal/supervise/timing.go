package supervise

import (
	"fmt"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/allowance"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/timing"
)

type TimingNote struct {
	Action  string `json:"action"`
	To      string `json:"to,omitempty"`
	Rule    string `json:"rule"`
	Reason  string `json:"reason"`
	Text    string `json:"text"`
	Outcome string `json:"outcome"`
	Error   string `json:"error,omitempty"`
}

const LeftConfiguration = "left_configuration"

func (t *tick) reapplyRoute(target string, obs decide.Observation) {
	tr := t.st.Timing
	pending := tr != nil && tr.Pending != nil
	if (!pending && !t.st.ReapplyRoute) || t.opts.DryRun || t.cfg.RouteList.Unreadable || t.cfg.TimingStepsUnavailable != "" {
		return
	}
	if !timingIdleKnown(obs) {
		return
	}
	if t.left() < repairRouteTime {
		t.warn("the thread may not be on %s, the route on record; there is no time left in this check to set it, so the next check does", target)
		return
	}
	agent := t.stepAgent(target)
	a, err := t.newAdapter(agent, t.loop.StateDir, target)
	if err == nil {
		if act, ok := a.(adapter.Activator); ok {
			if !t.routeChangeAllowed() {
				return
			}
			err = act.Activate(t.ctx)
		}
	}
	if err != nil {
		t.warn("the thread may not be on %s, the route on record, and it could not be set (%v); the next check tries again", target, err)
		return
	}
	reason := "route_left_configuration"
	if pending {
		reason = "unsettled_step"
	}
	t.incidentTiming("repair", incident.TimingRepair, reason)
	if pending {
		t.warn("timing: a step from %s to %s was recorded and not settled; the thread was set to %s, the route on record", tr.Pending.From, tr.Pending.To, target)
		tr.Pending = nil
	}
	if t.st.ReapplyRoute {
		t.warn("the route the loop was on is no longer configured; the thread was set to %s's model and effort", target)
		t.st.ReapplyRoute = false
	}
}

func (t *tick) stepAgent(id string) config.Agent {
	_, agent := t.resolve(id)
	if id == state.Primary || agent.BB == nil || t.loop.BB == nil {
		return agent
	}
	bb := *agent.BB
	if bb.Model == "" {
		bb.Model = t.loop.BB.Model
	}
	if bb.Reasoning == "" {
		bb.Reasoning = t.loop.BB.Reasoning
	}
	agent.BB = &bb
	return agent
}

func atTurnBoundary(d decide.Decision, obs decide.Observation) bool {
	return timingIdleKnown(obs) && d.Action == decide.Wake && !d.ChildErrorWake
}

func (t *tick) buildTimingInput(obs decide.Observation, gate decide.Control, boundary bool) timing.Input {
	in := timing.FromRecords(t.cfg, t.st, t.reg, t.now)
	if pct, ok := t.accountReservePercent(t.loop.Account); ok {
		if ar := float64(pct) / 100.0; ar > in.Timing.Reserve && ar <= decide.MaxPersonalReserve {
			in.Timing.Reserve = ar
		}
	}
	if u := t.candidateUsage(state.Primary, t.loop.PrimaryCandidate(), nil); u != nil && (in.Usage == nil || u.At.After(in.Usage.At)) {
		in.Usage = u
	}
	in.Resting = t.restingSteps()
	in.Held = !gate.Enabled || gate.Paused || gate.Stop || gate.AwaitingUser || gate.Completed
	in.InError = obs.State == decide.Error
	in.RefusalOrUnknown = obs.State == decide.Unknown
	in.TurnEnded = boundary
	in.OtherMove = t.resolvedMove
	in.ModelSwitch = state.ModelSwitchClaims(t.loop.StateDir, in.Current)
	return in
}

func (t *tick) timingStepDownDue(obs decide.Observation, gate decide.Control) bool {
	if t.routeNeedsRepair() || t.cfg.RouteList.Unreadable || t.cfg.TimingStepsUnavailable != "" {
		return false
	}
	if !t.loop.TimingActive() || len(t.loop.Timing.Steps) == 0 || !timingIdleKnown(obs) {
		return false
	}
	in := t.buildTimingInput(obs, gate, true)
	if at := timing.RetargetReset(in); at != nil && in.Retarget != nil {
		in.Retarget.ResetsAt = at
	}
	dec := timing.Decide(in)
	return dec.Action == timing.Down || dec.Action == timing.Back
}

func (t *tick) timingStep(a adapter.Adapter, d decide.Decision, obs decide.Observation, gate decide.Control) adapter.Adapter {
	l := t.loop
	if t.routeNeedsRepair() || t.cfg.RouteList.Unreadable || t.cfg.TimingStepsUnavailable != "" {
		return a
	}
	boundary := atTurnBoundary(d, obs)
	if timing.LeftConfiguration(l, t.st) {
		return t.returnFromLeftStep(a, boundary)
	}
	if !l.TimingActive() || len(l.Timing.Steps) == 0 {
		return a
	}
	in := t.buildTimingInput(obs, gate, boundary)
	in.Held = in.Held || d.Action == decide.AwaitUser || d.Action == decide.Stop
	if !t.opts.DryRun && in.Retarget != nil && (t.st.Timing == nil || t.st.Timing.Retarget == nil) {
		t.timingRecord().Retarget = &state.TimingRetarget{At: in.Retarget.At}
	}
	if at := timing.RetargetReset(in); at != nil {
		in.Retarget.ResetsAt = at
		if !t.opts.DryRun {
			t.timingRecord().Retarget.ResetsAt = at
		}
	}
	dec := timing.Decide(in)
	note := &TimingNote{Action: dec.Action, To: dec.To, Rule: dec.Rule, Reason: dec.Reason, Text: dec.Text(timingSpan), Outcome: "stay"}
	t.res.Timing = note
	if dec.Action == timing.Stay {
		return a
	}
	var resets time.Time
	if dec.ResetsAt != nil {
		resets = dec.ResetsAt.UTC()
	}
	move := state.TimingMove{At: t.now, From: in.Current, To: dec.To, Action: dec.Action, Rule: dec.Rule, Reason: dec.Reason, Window: dec.Window, ResetsAt: resets, Text: note.Text}
	return t.applyStep(a, move, note)
}

func (t *tick) returnFromLeftStep(a adapter.Adapter, boundary bool) adapter.Adapter {
	from := t.st.Target()
	note := &TimingNote{Action: timing.Back, To: state.Primary, Rule: timing.RuleGate, Reason: LeftConfiguration,
		Text: timing.LeftText(t.loop, from), Outcome: "stay"}
	t.res.Timing = note
	if !boundary {
		return a
	}
	move := state.TimingMove{At: t.now, From: from, To: state.Primary, Action: timing.Back, Rule: timing.RuleGate, Reason: LeftConfiguration, Text: note.Text}
	return t.applyStep(a, move, note)
}

func (t *tick) applyStep(a adapter.Adapter, move state.TimingMove, note *TimingNote) adapter.Adapter {
	l := t.loop
	if t.opts.DryRun {
		note.Outcome = "dry_run"
		return a
	}
	if c, err := control.Load(l.StateDir); err != nil || !c.Gate().Enabled || c.Paused || c.Stop || c.AwaitingUser || c.Completed {
		note.Outcome = "held"
		return a
	}
	tr := t.timingRecord()
	if err := t.recordTimingIntent(&move); err != nil {
		t.warn("timing: the step to %s was not recorded, so it was not made: %v", move.To, err)
		note.Outcome, note.Error = "failed", "not recorded"
		return a
	}
	na, err := t.newAdapter(t.stepAgent(move.To), l.StateDir, move.To)
	if err == nil {
		if act, ok := na.(adapter.Activator); ok {
			if !t.routeChangeAllowed() {
				note.Outcome = "held"
				return a
			}
			err = act.Activate(t.ctx)
		}
	}
	if err != nil {
		t.timingFailed(move, note, err)
		return a
	}
	failed := 0
	if tr.FailedTo == move.To && tr.FailedAction == move.Action {
		failed = tr.Failures
	}
	tr.Pending = nil
	tr.LastMove = &move
	if move.Action == timing.Up {
		tr.LastUp = &move
	}
	tr.Failures, tr.FailedTo, tr.FailedAction, tr.FailedWindow, tr.FailedResetsAt, tr.Capped, tr.FailReported = 0, "", "", "", time.Time{}, false, false
	t.st.ActiveTarget, t.st.TargetSetBy, t.st.ReapplyRoute = move.To, state.SetByTiming, false
	if move.Reason == LeftConfiguration {
		t.st.TargetSetBy = state.SetByConfiguration
	}
	t.res.Target = move.To
	note.Outcome = "applied"
	cause := incident.TimingReturn
	switch move.Action {
	case timing.Up:
		cause = incident.TimingStepUp
	case timing.Down:
		cause = incident.TimingStepDown
	}
	t.incidentTiming(move.Rule, cause, move.Reason)
	text := fmt.Sprintf("%s: timing %s", l.Name, timingPast(note.Text))
	if failed > 0 {
		text += fmt.Sprintf(" (after %d failed attempts)", failed)
	}
	data := map[string]any{"from": move.From, "to": move.To, "rule": move.Rule, "reason": move.Reason, "window": move.Window, "outcome": "applied"}
	t.afterSave = append(t.afterSave, func() { t.report("timing", text, data) })
	return na
}

func (t *tick) timingFailed(move state.TimingMove, note *TimingNote, err error) {
	l, tr := t.loop, t.timingRecord()
	if tr.FailedTo != move.To || tr.FailedAction != move.Action || !sameInstance(tr.FailedResetsAt, move.ResetsAt) {
		tr.FailedTo, tr.FailedAction, tr.FailedWindow, tr.FailedResetsAt, tr.Failures, tr.Capped, tr.FailReported = move.To, move.Action, move.Window, move.ResetsAt, 0, false, false
	}
	tr.Failures++
	note.Outcome, note.Error = "failed", err.Error()
	t.warn("timing: update to %s failed (%v); %s remains the route on record, but the thread route is unverified; wake waits for repair", move.To, err, move.From)
	data := map[string]any{"from": move.From, "to": move.To, "rule": move.Rule, "reason": move.Reason, "failures": tr.Failures}
	switch {
	case move.Action == timing.Up && tr.Failures >= l.Errors.MaxReprompts:
		tr.Capped = true
		gave := move
		tr.GaveUp = &gave
		note.Outcome = "capped"
		data["outcome"] = "capped"
		t.report("timing", fmt.Sprintf("%s: timing could not step up to %s %d times for this %s window and stops trying until it resets; %s remains the route on record, and wake waits for repair", l.Name, move.To, tr.Failures, move.Window, move.From), data)
	case move.Action != timing.Up && !tr.FailReported:
		tr.FailReported = true
		data["outcome"] = "failed"
		t.report("timing", fmt.Sprintf("%s: timing could not move from %s to %s (%v); it tries again at each turn boundary", l.Name, move.From, move.To, err), data)
	case move.Action != timing.Up && tr.Failures == l.Errors.MaxReprompts:
		data["outcome"] = "still_failing"
		t.report("timing", fmt.Sprintf("%s: route on record is %s after %d failed moves to %s; wake waits for repair, and timing keeps trying at each turn boundary", l.Name, move.From, tr.Failures, move.To), data)
	}
}

func sameInstance(a, b time.Time) bool {
	d := a.Sub(b)
	return d <= allowance.SameReset && d >= -allowance.SameReset
}

func (t *tick) incidentTiming(rule, cause, reason string) {
	if t.incidentTimingCause != "" && cause == incident.TimingRepair {
		return
	}
	t.incidentTimingCause = cause
	t.incidentDecisions.AddTiming(rule, cause, reason)
}

func (t *tick) timingRecord() *state.TimingRecord {
	if t.st.Timing == nil {
		t.st.Timing = &state.TimingRecord{}
	}
	return t.st.Timing
}

func (t *tick) recordTimingIntent(m *state.TimingMove) error {
	saved, err := state.Load(t.loop.StateDir)
	if err != nil {
		return err
	}
	if saved.Timing == nil {
		saved.Timing = &state.TimingRecord{}
	}
	saved.Timing.Pending = m
	if err := state.Save(t.loop.StateDir, saved); err != nil {
		return err
	}
	t.timingRecord().Pending = m
	return nil
}

func timingSpan(d time.Duration) string {
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh %dm", int(d/time.Hour), int(d%time.Hour/time.Minute))
	}
	return fmt.Sprintf("%dd %dh", int(d/(24*time.Hour)), int(d%(24*time.Hour)/time.Hour))
}

func timingPast(text string) string {
	for _, p := range [][2]string{{"step up ", "stepped up "}, {"step down ", "stepped down "}, {"return ", "returned "}} {
		if len(text) >= len(p[0]) && text[:len(p[0])] == p[0] {
			return p[1] + text[len(p[0]):]
		}
	}
	return text
}

func (t *tick) routeChangeAllowed() bool {
	c, err := control.Load(t.loop.StateDir)
	return err == nil && c.Gate().Enabled && !c.Paused && !c.Stop && !c.AwaitingUser && !c.Completed
}

func timingIdleKnown(obs decide.Observation) bool {
	return obs.State == decide.Idle && !obs.Gone && !obs.AwaitingInput && !obs.DeferredInteraction &&
		len(obs.AwaitingChildren) == 0 && !obs.ChildrenUnverified && !obs.RetryUnverified && !obs.Retrying && !obs.TurnUnknown &&
		obs.Queued == 0 && obs.ActiveChildren == 0 && obs.Background == 0
}

func (t *tick) routeNeedsRepair() bool {
	return t.st.ReapplyRoute || t.st.Timing != nil && t.st.Timing.Pending != nil
}
