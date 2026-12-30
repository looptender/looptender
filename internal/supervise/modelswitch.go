package supervise

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/factory"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

const (
	modelSwitchEvent    = "model_switch"
	modelSwitchTimeout  = 60 * time.Second
	modelSwitchMaxSteps = 3

	SwitchChangedByHand  = "changed_by_hand"
	SwitchBBRefused      = "bb_refused"
	SwitchNotConfirmed   = "not_confirmed"
	SwitchEndedByPerson  = "ended_by_person"
	SwitchRequestDropped = "request_dropped"
)

type modelSwitcher struct {
	ctx     context.Context
	loop    config.Loop
	now     time.Time
	rec     *state.ModelSwitch
	in      decide.ModelSwitchInput
	adapter adapter.Adapter
	agentOf func(route string) (config.Agent, bool)
	allowed func() bool
	warn    func(string, ...any)
	report  func(text string, data map[string]any)
}

func ModelSwitchBounds(loop config.Loop, route string, agent config.Agent, known bool, provider string, set state.ModelSwitchValues, thread decide.ThreadOptions) decide.SwitchBounds {
	b := decide.SwitchBounds{RouteRefuses: !known || agent.Adapter != "bb" || agent.BB == nil || agent.BB.Thread == ""}
	if b.RouteRefuses {
		return b
	}
	at := time.Unix(0, 0)
	if _, ok := config.EffectiveAgent(route, agent, &config.SwitchWindow{Route: route, Provider: provider, Model: set.Model, Effort: set.Effort, From: at, Until: at.Add(1)}, at); !ok {
		b.RouteRefuses = true
	}
	if set.Effort != "" {
		path, err := config.EffortCeilingPath()
		var c config.EffortCeiling
		if err == nil {
			c, err = config.LoadEffortCeiling(path)
		}
		b.AboveCeiling = err != nil || (config.CeilingRoute{Verdict: config.EffortCeilingVerdict(set.Effort, c.Effort)}).Refused()
	}
	if p := loop.ModelPolicy; p != nil {
		model, effort := set.Model, set.Effort
		if model == "" {
			model = firstSet(thread.Model, agent.Model())
		}
		if effort == "" {
			effort = firstSet(thread.Reasoning, agent.Effort())
		}
		v := p.Check(config.PolicyRoleLoop, provider, model, effort)
		b.OutsidePolicy = v == config.PolicyOutside || v == config.PolicyNotStated && thread.OptionsKnown
	}
	return b
}

func firstSet(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (m *modelSwitcher) bounds(r state.ModelSwitch) decide.SwitchBounds {
	agent, known := m.agentOf(r.Route)
	thread := m.in.Thread
	if r.Route != m.in.Route {
		thread = decide.ThreadOptions{}
	}
	return ModelSwitchBounds(m.loop, r.Route, agent, known, r.Provider, r.Set, thread)
}

func (m *modelSwitcher) live() bool { return m.rec != nil && m.rec.State.Live() }

func (m *modelSwitcher) decide() decide.SwitchOutcome {
	in := m.in
	if m.rec != nil {
		r := m.rec.Decision()
		in.Record, in.Bounds = &r, m.bounds(*m.rec)
	}
	return decide.ModelSwitch(in)
}

func (m *modelSwitcher) readThread() {
	r, ok := m.adapter.(adapter.ThreadOptionsReader)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(m.ctx, modelSwitchTimeout)
	defer cancel()
	m.in.Thread = r.ThreadOptions(ctx)
}

func (m *modelSwitcher) run() {
	if v := m.decide().Verdict; v == decide.SwitchDoStopped || v == decide.SwitchDoHeld || v == decide.SwitchDoNone && m.live() {
		return
	}
	req, raw, err := state.ReadModelSwitchRequest(m.loop.StateDir)
	if (m.live() && m.rec.Route == m.in.Route) || (req != nil && req.Route == m.in.Route) {
		m.readThread()
	}
	if err != nil || req != nil {
		if !m.take(req, raw, err) {
			return
		}
	}
	for range modelSwitchMaxSteps {
		if !m.live() || !m.step() {
			return
		}
	}
}

func (m *modelSwitcher) take(req *state.ModelSwitchRequest, raw []byte, readErr error) bool {
	asked := m.in
	asked.Request = &decide.SwitchRequest{}
	next := state.ModelSwitch{}
	if readErr == nil {
		next = req.Pending()
		if m.live() {
			next = m.rec.ReplacedBy(*req)
		}
		granted := control.ModelSwitchGranted(m.loop.StateDir, raw)
		if granted != nil && !errors.Is(granted, control.ErrModelSwitchNotGranted) {
			m.warn("the record of the person's model switch could not be read: %v", granted)
		}
		asked.Request = &decide.SwitchRequest{Record: req.Decision(), Bounds: m.bounds(next), Readable: true, Granted: granted == nil}
	}
	alone := asked
	alone.Refusal = false
	refusal := decide.ModelSwitch(alone).Refusal
	if refusal == "" && m.live() && m.in.Refusal {
		return true
	}
	if err := control.ConsumeModelSwitch(m.loop.StateDir, state.ModelSwitchRequestName, raw); err != nil {
		m.warn("the model switch request could not be taken, so it was not acted on: %v", err)
		return true
	}
	if refusal != "" {
		m.refuse(next, asked.Request.Granted, refusal)
		return true
	}
	was := m.rec
	m.rec = &next
	if !m.save() {
		m.rec = was
		return true
	}
	m.changed("")
	return true
}

func (m *modelSwitcher) refuse(next state.ModelSwitch, granted bool, why decide.SwitchRefusal) {
	if m.live() || !granted || m.now.Before(next.ConfirmedAt) {
		c := state.ModelSwitchChange{At: m.now, State: decide.SwitchRefused, Reason: string(why), Route: m.in.Route}
		if granted {
			c.ID, c.Route, c.Model, c.Effort, c.EndsAt, c.By = next.ID, next.Route, next.Set.Model, next.Set.Effort, next.EndsAt, next.By
		}
		m.warn("a model switch request was refused (%s) and removed; nothing was changed for it", why)
		m.note(c)
		return
	}
	m.rec = &next
	m.end(decide.SwitchRefused, string(why))
}

func (m *modelSwitcher) step() bool {
	out := m.decide()
	switch out.Verdict {
	case decide.SwitchDoInForce:
		if m.rec.State == decide.SwitchApplyUnconfirmed {
			m.rec.State = decide.SwitchInForce
			if m.save() {
				m.changed("")
			}
		}
	case decide.SwitchDoRefused:
		m.end(decide.SwitchRefused, string(out.Refusal))
	case decide.SwitchDoExpired:
		m.end(decide.SwitchExpired, "")
	case decide.SwitchDoApply:
		return m.apply(out.Parts)
	case decide.SwitchDoStandDown:
		m.standDown(out.Parts)
	case decide.SwitchDoRevert, decide.SwitchDoRevertAgain:
		m.revert(out.Parts, string(out.Refusal))
	case decide.SwitchDoEndedLeft:
		m.end(decide.SwitchEndedLeft, SwitchChangedByHand)
	case decide.SwitchDoEndedElsewhere:
		m.end(decide.SwitchEndedElsewhere, "")
	case decide.SwitchDoStandDownUnconfirmed:
		m.end(decide.SwitchStoodDown, SwitchNotConfirmed)
	}
	return false
}

func (m *modelSwitcher) standDown(parts decide.SwitchParts) {
	m.rec.ModelStoodDown = m.rec.ModelStoodDown || parts.Model
	m.rec.EffortStoodDown = m.rec.EffortStoodDown || parts.Effort
	if (m.rec.Set.Model == "" || m.rec.ModelStoodDown) && (m.rec.Set.Effort == "" || m.rec.EffortStoodDown) {
		m.end(decide.SwitchStoodDown, SwitchChangedByHand)
		return
	}
	if m.save() {
		m.changed(SwitchChangedByHand)
	}
}

func (m *modelSwitcher) apply(parts decide.SwitchParts) bool {
	before := *m.rec
	if m.rec.Set.Model != "" && m.rec.BeforeModel == nil {
		m.rec.BeforeModel = &state.ModelSwitchBefore{Value: m.in.Thread.Model, Source: state.SwitchBeforeObserved}
	}
	if m.rec.Set.Effort != "" && m.rec.BeforeEffort == nil {
		m.rec.BeforeEffort = &state.ModelSwitchBefore{Value: m.in.Thread.Reasoning, Source: state.SwitchBeforeObserved}
	}
	m.rec.State, m.rec.AppliedAt = decide.SwitchApplyUnconfirmed, m.now
	if !m.save() {
		*m.rec = before
		return false
	}
	want := decide.InPlaceWant{Provider: m.rec.Provider}
	if parts.Model {
		want.Model = m.rec.Set.Model
	}
	if parts.Effort {
		want.Reasoning = m.rec.Set.Effort
	}
	switch v := m.update(want); v {
	case decide.InPlaceConfirmed, decide.InPlaceAlreadySet:
		m.rec.State = decide.SwitchInForce
		if m.save() {
			m.changed("")
		}
	case decide.InPlaceRefused:
		*m.rec = before
		if before.ReplacedModel == "" && before.ReplacedEffort == "" {
			m.end(decide.SwitchRefused, SwitchBBRefused)
			return false
		}
		m.rec.State = decide.SwitchRevertUnconfirmed
		if !m.save() {
			return false
		}
		m.changed(SwitchBBRefused)
		return true
	case decide.InPlaceUnknown:
		m.warn("model switch: BB did not confirm the change to %s; it is not tried again, and what it set is put back at %s", m.rec.Set.Words(), m.rec.EndsAt.Format(time.RFC3339))
		m.changed(SwitchNotConfirmed)
	default:
		*m.rec = before
		m.save()
		m.warn("model switch: nothing was changed at this check (%s)", v)
	}
	return false
}

func (m *modelSwitcher) revert(parts decide.SwitchParts, reason string) {
	before := *m.rec
	m.rec.State = decide.SwitchRevertUnconfirmed
	m.rec.ModelStoodDown = m.rec.ModelStoodDown || m.rec.BeforeModel != nil && !parts.Model
	m.rec.EffortStoodDown = m.rec.EffortStoodDown || m.rec.BeforeEffort != nil && !parts.Effort
	if !m.save() {
		*m.rec = before
		return
	}
	want := decide.InPlaceWant{Provider: m.rec.Provider}
	if parts.Model {
		want.Model = m.rec.BeforeModel.Value
	}
	if parts.Effort {
		want.Reasoning = m.rec.BeforeEffort.Value
	}
	switch v := m.update(want); v {
	case decide.InPlaceConfirmed, decide.InPlaceAlreadySet:
		m.end(decide.SwitchReverted, reason)
	case decide.InPlaceRefused, decide.InPlaceUnknown:
		why := SwitchNotConfirmed
		if v == decide.InPlaceRefused {
			why = SwitchBBRefused
		}
		m.warn("model switch: BB did not confirm putting the conversation back (%s); it is tried again at the next turn boundary", why)
		if before.State != decide.SwitchRevertUnconfirmed {
			m.changed(why)
		}
	default:
		*m.rec = before
		m.save()
		m.warn("model switch: the conversation was not put back at this check (%s); it is tried again at the next turn boundary", v)
	}
}

func (m *modelSwitcher) update(want decide.InPlaceWant) decide.InPlaceVerdict {
	s, ok := m.adapter.(adapter.InPlaceSwitcher)
	if !ok {
		return decide.InPlaceUnreadable
	}
	if !m.allowed() {
		return decide.InPlaceNotIdle
	}
	ctx, cancel := context.WithTimeout(m.ctx, modelSwitchTimeout)
	defer cancel()
	return s.SwitchInPlace(ctx, want)
}

func (m *modelSwitcher) end(to decide.SwitchState, reason string) {
	m.rec.State, m.rec.EndedAt = to, m.now
	if m.rec.EndedAt.Before(m.rec.AppliedAt) {
		m.rec.EndedAt = m.rec.AppliedAt
	}
	if m.save() {
		m.changed(reason)
	}
}

func (m *modelSwitcher) save() bool {
	if err := state.SaveModelSwitch(m.loop.StateDir, *m.rec); err != nil {
		m.warn("the model switch record could not be saved: %v", err)
		return false
	}
	return true
}

func (m *modelSwitcher) changed(reason string) {
	r := m.rec
	m.note(state.ModelSwitchChange{At: m.now, ID: r.ID, State: r.State, Reason: reason, Route: r.Route, Model: r.Set.Model, Effort: r.Set.Effort, EndsAt: r.EndsAt, By: r.By})
}

func (m *modelSwitcher) note(c state.ModelSwitchChange) {
	if err := state.RecordModelSwitchChange(m.loop.StateDir, c); err != nil {
		m.warn("the model switch change could not be recorded: %v", err)
	}
	data := map[string]any{"state": string(c.State), "route": c.Route}
	for k, v := range map[string]string{"reason": c.Reason, "model": c.Model, "effort": c.Effort, "request": c.ID} {
		if v != "" {
			data[k] = v
		}
	}
	if !c.EndsAt.IsZero() {
		data["endsAt"] = c.EndsAt.UTC().Format(time.RFC3339)
	}
	if err := state.Append(m.loop.StateDir, state.Event{At: m.now, Loop: m.loop.Name, Event: modelSwitchEvent, Target: c.Route, Outcome: string(c.State), Reason: c.Reason, Extra: data}); err != nil {
		m.warn("the model switch could not be written to the loop's log: %v", err)
	}
	if m.report != nil {
		m.report(m.loop.Name+": "+ModelSwitchChangeText(c), data)
	}
}

var modelSwitchReasons = map[string]string{
	SwitchChangedByHand:                "changed by hand during the window",
	SwitchBBRefused:                    "BB refused the change",
	SwitchNotConfirmed:                 "BB did not confirm the change",
	SwitchEndedByPerson:                "ended by a person",
	SwitchRequestDropped:               "ended by a person before a check took it",
	string(decide.SwitchUnreadable):    "the request could not be read",
	string(decide.SwitchNotGranted):    "no person confirmed the request",
	string(decide.SwitchRequestOld):    "the request was older than 30 minutes, or dated in the future",
	string(decide.SwitchOutsidePolicy): "outside the loop's model policy",
	string(decide.SwitchAboveCeiling):  "above the device's effort ceiling, or the ceiling could not be read",
	string(decide.SwitchRouteRefuses):  "the route cannot take that model or effort",
	string(decide.SwitchOtherProvider): "the conversation is on another provider",
}

func ModelSwitchReason(code string) string {
	if w := modelSwitchReasons[code]; w != "" {
		return w
	}
	return strings.ReplaceAll(code, "_", " ")
}

var modelSwitchStates = map[decide.SwitchState]string{
	decide.SwitchPending:           "waits for the next turn boundary",
	decide.SwitchApplyUnconfirmed:  "was sent to BB and not confirmed",
	decide.SwitchInForce:           "is in force",
	decide.SwitchRevertUnconfirmed: "is over and not put back yet",
	decide.SwitchReverted:          "is over; the conversation was put back",
	decide.SwitchEndedLeft:         "is over; the conversation was left as it is",
	decide.SwitchEndedElsewhere:    "is over; the loop was on another route, so nothing was put back",
	decide.SwitchExpired:           "ended before it was applied",
	decide.SwitchRefused:           "was refused; nothing was changed",
	decide.SwitchStoodDown:         "stood down; the conversation is left as it is",
}

func ModelSwitchChangeText(c state.ModelSwitchChange) string {
	text := "model switch"
	if w := (state.ModelSwitchValues{Model: c.Model, Effort: c.Effort}).Words(); w != "" {
		text += " to " + w
	}
	what := modelSwitchStates[c.State]
	if what == "" {
		what = "changed"
	}
	text += " " + what
	if c.Reason != "" {
		text += " (" + ModelSwitchReason(c.Reason) + ")"
	}
	if c.State.Live() && c.State != decide.SwitchRevertUnconfirmed && !c.EndsAt.IsZero() {
		text += "; ends " + c.EndsAt.UTC().Format(time.RFC3339)
	}
	return text
}

func SwitchedAgent(route string, a config.Agent, rec *state.ModelSwitch, now time.Time) config.Agent {
	if rec == nil || a.Adapter != "bb" {
		return a
	}
	out, _ := config.EffectiveAgent(route, a, rec.Window(), now)
	return out
}

func (t *tick) switchedAgent(route string, a config.Agent) config.Agent {
	return SwitchedAgent(route, a, t.switchRec, t.now)
}

func (t *tick) loadModelSwitch() {
	rec, err := state.LoadModelSwitch(t.loop.StateDir)
	if err != nil {
		t.switchUnread = true
		t.warn("the model switch record could not be read, so no model is changed for it: %v", err)
		return
	}
	t.switchRec = rec
}

func (t *tick) switchRouteAgent(route string) (config.Agent, bool) {
	if route == state.Primary {
		return t.loop.Agent, true
	}
	c, ok := t.fb.Find(route)
	if !ok || c.Disabled {
		return config.Agent{}, false
	}
	return t.st.CandidateAgent(c)
}

func (t *tick) modelSwitch(a adapter.Adapter, target string, agent config.Agent, obs decide.Observation) {
	if t.opts.DryRun || t.switchUnread {
		return
	}
	declined := obs.State == decide.Error && decide.Declined(obs.ErrorClass)
	if at := t.st.DeclineHeldAt; !declined && !at.IsZero() {
		declined = !decide.DeclineSettled(at, obs, tellsTurnEnd(a), t.personSteppedIn())
	}
	m := &modelSwitcher{ctx: t.ctx, loop: t.loop, now: t.now, rec: t.switchRec, adapter: a, agentOf: t.switchRouteAgent, allowed: t.routeChangeAllowed, warn: t.warn,
		report: func(text string, data map[string]any) { t.report(modelSwitchEvent, text, data) },
		in: decide.ModelSwitchInput{Control: t.ctl.Gate(), Superseded: t.ctl.SupersededBy != "", Now: t.now, Route: target,
			Refusal: declined || t.routeHold(agent) != "",
			Thread:  decide.ThreadOptions{State: obs.State, Queued: obs.Queued, Background: obs.Background}}}
	m.run()
	t.switchRec = m.rec
}

type EndModelSwitchOptions struct {
	Now                     time.Time
	NewAdapter              factory.Func
	ProviderRestrictionsDir string
	Warn                    func(string, ...any)
}

func EndModelSwitch(ctx context.Context, cfg *config.Config, opts EndModelSwitchOptions) (*state.ModelSwitch, error) {
	dir := cfg.Loop.StateDir
	rec, err := state.LoadModelSwitch(dir)
	if err != nil {
		return nil, err
	}
	req, raw, reqErr := state.ReadModelSwitchRequest(dir)
	m := &modelSwitcher{ctx: ctx, loop: cfg.Loop, now: opts.Now.UTC(), rec: rec, allowed: func() bool { return true }, warn: opts.Warn}
	if req != nil || reqErr != nil {
		if err := control.ConsumeModelSwitch(dir, state.ModelSwitchRequestName, raw); err != nil {
			return rec, fmt.Errorf("the waiting request could not be removed: %w", err)
		}
		if req != nil {
			m.note(state.ModelSwitchChange{At: m.now, ID: req.ID, State: decide.SwitchExpired, Reason: SwitchRequestDropped, Route: req.Route, Model: req.Set.Model, Effort: req.Set.Effort, EndsAt: req.EndsAt, By: req.By})
		}
	}
	if !m.live() {
		return rec, nil
	}
	if m.now.Before(rec.ConfirmedAt) {
		return rec, errors.New("this device's clock is earlier than the time the switch was confirmed; nothing changed")
	}
	if rec.State == decide.SwitchPending && rec.ReplacedModel == "" && rec.ReplacedEffort == "" {
		m.end(decide.SwitchExpired, SwitchEndedByPerson)
		return state.LoadModelSwitch(dir)
	}
	if rec.State != decide.SwitchRevertUnconfirmed {
		rec.State = decide.SwitchRevertUnconfirmed
		if !m.save() {
			return rec, errors.New("the switch was not ended")
		}
		m.changed(SwitchEndedByPerson)
	}
	st, err := state.Load(dir)
	if err != nil {
		return rec, err
	}
	fb, _ := EffectiveRoutes(cfg, st)
	t := &tick{ctx: ctx, cfg: cfg, loop: cfg.Loop, fb: fb, st: st, now: m.now, res: &Result{}, opts: Options{ProviderRestrictionsDir: opts.ProviderRestrictionsDir}}
	target, agent := t.resolve(st.Target())
	t.loadProviderRestrictions()
	m.agentOf = t.switchRouteAgent
	if m.adapter, err = opts.NewAdapter(agent, dir, target); err != nil {
		return rec, err
	}
	octx, cancel := context.WithTimeout(ctx, observeTimeout)
	obs, err := m.adapter.Observe(octx)
	cancel()
	if err != nil {
		return rec, fmt.Errorf("the conversation could not be read: %w", err)
	}
	m.in = decide.ModelSwitchInput{Control: decide.Control{Enabled: true}, Now: m.now, Route: target,
		Refusal: obs.State == decide.Error && decide.Declined(obs.ErrorClass) || !st.DeclineHeldAt.IsZero() || t.routeHold(agent) != "",
		Thread:  decide.ThreadOptions{State: obs.State, Queued: obs.Queued, Background: obs.Background}}
	if rec.Route == target {
		m.readThread()
	}
	m.step()
	return state.LoadModelSwitch(dir)
}
