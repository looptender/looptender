package supervise

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/state"
)

func inPlaceWorld(t *testing.T, obs decide.Observation, verdicts ...decide.InPlaceVerdict) (*world, *fakeAdapter) {
	t.Helper()
	w := newWorld(t, true, true)
	w.cfg.Loop.Agent.BB.Model, w.cfg.Loop.Agent.BB.Reasoning = "example-large-model", "high"
	c := &w.cfg.FallbackSet.Candidates[1]
	c.BB = &config.BB{Thread: "thr_primary", SwitchInPlace: true, Model: "example-small-model", Reasoning: "low"}
	w.primary(obs)
	f := &fakeAdapter{obs: decide.Observation{State: decide.Idle}, inPlace: verdicts}
	w.adapters["claude-other"] = f
	reg := &health.Registry{Candidates: map[string]*health.Entry{}}
	for _, id := range []string{"claude-other", "codex-main"} {
		reg.Record(id, probe.Result{At: t0.Add(-time.Hour), Tier: probe.Scheduled, OK: true})
	}
	reg.Save(w.dir)
	w.probeOK = map[string]bool{"claude-other": true, "codex-main": true}
	return w, f
}

func TestHandoffSwitchesInPlace(t *testing.T) {
	for _, v := range []decide.InPlaceVerdict{decide.InPlaceConfirmed, decide.InPlaceAlreadySet} {
		w, f := inPlaceWorld(t, limited, v)
		res := runTick(t, w, t0)
		if res.Target != "claude-other" || res.Handoff == nil || res.Handoff.InPlace != string(v) || res.Handoff.NewThread != "" {
			t.Fatalf("%s: %+v", v, res)
		}
		if f.activated != 0 || len(f.sent) != 1 || len(f.inPlaceWant) != 1 {
			t.Errorf("%s: activated=%d sent=%d wants=%v", v, f.activated, len(f.sent), f.inPlaceWant)
		}
		if got := f.inPlaceWant[0]; got != (decide.InPlaceWant{Provider: "claude-code", Model: "example-small-model", Reasoning: "low"}) {
			t.Errorf("%s: want %+v", v, got)
		}
	}
}

func TestUnverifiedSwitchInPlaceHoldsForAPerson(t *testing.T) {
	w, f := inPlaceWorld(t, limited, decide.InPlaceUnknown, decide.InPlaceConfirmed)
	res := runTick(t, w, t0)
	if res.Action != string(decide.AwaitUser) || res.Target == "claude-other" || !strings.Contains(res.Reason, "did not confirm") || !strings.Contains(res.Reason, "retarget claude-other") {
		t.Fatalf("%+v", res)
	}
	if c, made := w.adapters["codex-main"]; len(f.sent) != 0 || made && len(c.sent) != 0 {
		t.Errorf("sent after an unknown switch: %v", f.sent)
	}
	if st, _ := state.Load(w.dir); st.Target() != state.Primary {
		t.Errorf("target %s", st.Target())
	}
	ctl, _ := control.Load(w.dir)
	if !ctl.AwaitingUser {
		t.Fatalf("not held: %+v", ctl)
	}
	runTick(t, w, t0.Add(10*time.Minute))
	if len(f.inPlaceWant) != 1 || len(f.sent) != 0 {
		t.Errorf("retried while held: wants=%d sent=%d", len(f.inPlaceWant), len(f.sent))
	}
}

func TestSwitchInPlaceWaitsOrIsRejected(t *testing.T) {
	for v, skip := range map[decide.InPlaceVerdict]string{
		decide.InPlaceNotIdle:       "turn boundary",
		decide.InPlaceRefused:       "switch in place: in_place_refused",
		decide.InPlaceOtherProvider: "switch in place: provider_differs",
		decide.InPlaceUnreadable:    "switch in place: execution_options_unreadable",
	} {
		w, f := inPlaceWorld(t, limited, v)
		res := runTick(t, w, t0)
		if res.Target != "codex-main" || len(f.sent) != 0 || res.Handoff.InPlace != string(v) {
			t.Errorf("%s: %+v sent=%v", v, res, f.sent)
			continue
		}
		joined := strings.Join(res.Handoff.Skipped, ";") + strings.Join(res.Warnings, ";")
		if !strings.Contains(joined, skip) {
			t.Errorf("%s: %q", v, joined)
		}
	}
}

func TestNoSwitchInPlaceWithoutALimitSignal(t *testing.T) {
	for name, obs := range map[string]decide.Observation{
		"refused":    {State: decide.Error, ErrorClass: decide.ErrRefused},
		"restricted": {State: decide.Error, ErrorClass: decide.ErrRestricted},
		"unknown":    {State: decide.Error, ErrorClass: decide.ErrUnknown},
		"idle":       {State: decide.Idle},
	} {
		w, f := inPlaceWorld(t, obs, decide.InPlaceConfirmed)
		res := runTick(t, w, t0)
		if len(f.inPlaceWant) != 0 || len(f.sent) != 0 || res.Target == "claude-other" {
			t.Errorf("%s: switched: %+v", name, res)
		}
	}
	w, f := inPlaceWorld(t, limited, decide.InPlaceConfirmed)
	control.Update(w.dir, func(c *control.File) { c.Paused = true })
	runTick(t, w, t0)
	if len(f.inPlaceWant) != 0 {
		t.Error("switched while paused")
	}
}

func TestSwitchBackInPlace(t *testing.T) {
	setup := func(v decide.InPlaceVerdict) (*world, *fakeAdapter) {
		w, _ := inPlaceWorld(t, limited, decide.InPlaceConfirmed)
		w.cfg.Loop.SwitchBack = config.SwitchBack{Enabled: true, MinAfter: config.Duration{Duration: time.Hour}, RetryEvery: config.Duration{Duration: 30 * time.Minute}}
		w.cfg.Loop.Probe = config.Probe{Kind: "command", Command: []string{"x"}}
		w.adapters[state.Primary].obs.ResetsAt = t0.Add(2 * time.Hour)
		if res := runTick(t, w, t0); res.Target != "claude-other" {
			t.Fatalf("setup: %+v", res)
		}
		p := w.adapters[state.Primary]
		p.obs = decide.Observation{State: decide.Idle}
		p.inPlace = []decide.InPlaceVerdict{v}
		w.probeOK[state.Primary] = true
		return w, p
	}
	w, p := setup(decide.InPlaceConfirmed)
	res := runTick(t, w, t0.Add(2*time.Hour+time.Minute))
	if res.Action != "switch_back" || res.Target != state.Primary || len(p.sent) != 1 || p.activated != 0 {
		t.Fatalf("confirmed: %+v sent=%d activated=%d", res, len(p.sent), p.activated)
	}
	if got := p.inPlaceWant[0]; got.Model != "example-large-model" || got.Reasoning != "high" {
		t.Errorf("want %+v", got)
	}
	w, p = setup(decide.InPlaceUnknown)
	res = runTick(t, w, t0.Add(2*time.Hour+time.Minute))
	if res.Action != string(decide.AwaitUser) || len(p.sent) != 0 || !strings.Contains(res.Reason, "retarget primary") {
		t.Fatalf("unknown: %+v", res)
	}
	if st, _ := state.Load(w.dir); st.Target() != "claude-other" {
		t.Errorf("target %s", st.Target())
	}
	w, p = setup(decide.InPlaceNotIdle)
	res = runTick(t, w, t0.Add(2*time.Hour+time.Minute))
	if res.Target == state.Primary || len(p.sent) != 0 || !strings.Contains(res.Reason, "turn boundary") {
		t.Fatalf("not idle: %+v", res)
	}
}

func TestSendFailureAfterASameThreadSwitchHolds(t *testing.T) {
	w, f := inPlaceWorld(t, limited, decide.InPlaceConfirmed)
	f.sendErr = errors.New("bb thread tell: thread_busy")
	res := runTick(t, w, t0)
	if res.Action != string(decide.AwaitUser) || !strings.Contains(res.Reason, "could not be sent") || !strings.Contains(res.Reason, "retarget claude-other") {
		t.Fatalf("flagged: %+v", res)
	}
	if c, made := w.adapters["codex-main"]; made && len(c.sent) != 0 {
		t.Errorf("went on to another route: %v", c.sent)
	}
	if st, _ := state.Load(w.dir); st.Target() != state.Primary {
		t.Errorf("target %s", st.Target())
	}
	if !strings.Contains(res.Reason, "switched the thread of claude-other") {
		t.Errorf("reason %q", res.Reason)
	}
	stillHeld(t, w, t0.Add(10*time.Minute))

	w, f = inPlaceWorld(t, limited, decide.InPlaceAlreadySet)
	f.sendErr = errors.New("bb thread tell: thread_busy")
	res = runTick(t, w, t0)
	if res.Action != string(decide.AwaitUser) || strings.Contains(res.Reason, "switched") || !strings.Contains(res.Reason, "was already on its model") {
		t.Fatalf("already set: %+v", res)
	}
	stillHeld(t, w, t0.Add(10*time.Minute))

	w = newWorld(t, true, true)
	w.cfg.FallbackSet.Candidates[1].BB = &config.BB{Thread: "thr_primary", Model: "example-small-model"}
	w.primary(limited)
	legacy := &fakeAdapter{obs: decide.Observation{State: decide.Idle}, sendErr: errors.New("bb thread tell: thread_busy")}
	w.adapters["claude-other"] = legacy
	reg := &health.Registry{Candidates: map[string]*health.Entry{}}
	for _, id := range []string{"claude-other", "codex-main"} {
		reg.Record(id, probe.Result{At: t0.Add(-time.Hour), Tier: probe.Scheduled, OK: true})
	}
	reg.Save(w.dir)
	w.probeOK = map[string]bool{"claude-other": true, "codex-main": true}
	res = runTick(t, w, t0)
	if res.Action != string(decide.AwaitUser) || legacy.activated != 1 || len(legacy.inPlaceWant) != 0 || !strings.Contains(res.Reason, "could not be sent") {
		t.Fatalf("unflagged: %+v activated=%d", res, legacy.activated)
	}
	stillHeld(t, w, t0.Add(10*time.Minute))
}

func stillHeld(t *testing.T, w *world, at time.Time) {
	t.Helper()
	type counts struct{ sent, wants, activated int }
	before := map[string]counts{}
	for id, a := range w.adapters {
		before[id] = counts{len(a.sent), len(a.inPlaceWant), a.activated}
	}
	res := runTick(t, w, at)
	for id, a := range w.adapters {
		if got := (counts{len(a.sent), len(a.inPlaceWant), a.activated}); got != before[id] {
			t.Errorf("second check acted on %s: %+v, was %+v (%+v)", id, got, before[id], res)
		}
	}
	if ctl, _ := control.Load(w.dir); !ctl.AwaitingUser {
		t.Errorf("hold lost on the second check: %+v", res)
	}
}

func TestSendFailureAfterEnteringTheLoopsThreadHolds(t *testing.T) {
	w, f := inPlaceWorld(t, decide.Observation{State: decide.Idle}, decide.InPlaceConfirmed)
	st, _ := state.Load(w.dir)
	st.ActiveTarget = "codex-main"
	if err := state.Save(w.dir, st); err != nil {
		t.Fatal(err)
	}
	w.adapters["codex-main"] = &fakeAdapter{obs: limited}
	w.cfg.FallbackSet.Redundancy.MinHealthy = 1
	w.probeOK = map[string]bool{"claude-other": true, "same-account": true}
	f.sendErr = errors.New("bb thread tell: thread_busy")
	res := runTick(t, w, t0)
	if res.Action != string(decide.AwaitUser) || !strings.Contains(res.Reason, "switched the thread of claude-other") || !strings.Contains(res.Reason, "stays on codex-main") {
		t.Fatalf("%+v", res)
	}
	if a, made := w.adapters["same-account"]; made && len(a.sent) != 0 {
		t.Errorf("went on to another route: %v", a.sent)
	}
	if st, _ := state.Load(w.dir); st.Target() != "codex-main" {
		t.Errorf("target %s", st.Target())
	}
	stillHeld(t, w, t0.Add(10*time.Minute))

	w, f = inPlaceWorld(t, decide.Observation{State: decide.Idle}, decide.InPlaceAlreadySet)
	st, _ = state.Load(w.dir)
	st.ActiveTarget = "codex-main"
	if err := state.Save(w.dir, st); err != nil {
		t.Fatal(err)
	}
	w.adapters["codex-main"] = &fakeAdapter{obs: limited}
	w.cfg.FallbackSet.Redundancy.MinHealthy = 1
	w.probeOK = map[string]bool{"claude-other": true}
	f.sendErr = errors.New("bb thread tell: thread_busy")
	res = runTick(t, w, t0)
	if res.Action == string(decide.AwaitUser) && strings.Contains(res.Reason, "could not be sent") {
		t.Fatalf("held although nothing was switched: %+v", res)
	}
}

func TestSwitchBackSendFailureAfterAnInPlaceSwitchHolds(t *testing.T) {
	w, _ := inPlaceWorld(t, limited, decide.InPlaceConfirmed)
	w.cfg.Loop.SwitchBack = config.SwitchBack{Enabled: true, MinAfter: config.Duration{Duration: time.Hour}, RetryEvery: config.Duration{Duration: 30 * time.Minute}}
	w.cfg.Loop.Probe = config.Probe{Kind: "command", Command: []string{"x"}}
	w.adapters[state.Primary].obs.ResetsAt = t0.Add(2 * time.Hour)
	if res := runTick(t, w, t0); res.Target != "claude-other" {
		t.Fatalf("setup: %+v", res)
	}
	p := w.adapters[state.Primary]
	p.obs = decide.Observation{State: decide.Idle}
	p.inPlace = []decide.InPlaceVerdict{decide.InPlaceConfirmed}
	p.sendErr = errors.New("bb thread tell: thread_busy")
	w.probeOK[state.Primary] = true
	res := runTick(t, w, t0.Add(2*time.Hour+time.Minute))
	if res.Action != string(decide.AwaitUser) || !strings.Contains(res.Reason, "could not be sent") || !strings.Contains(res.Reason, "retarget primary") {
		t.Fatalf("%+v", res)
	}
	if st, _ := state.Load(w.dir); st.Target() != "claude-other" {
		t.Errorf("target %s", st.Target())
	}
	stillHeld(t, w, t0.Add(3*time.Hour))
}

func TestEnteringTheLoopsThreadFromAnotherThreadIsVerified(t *testing.T) {
	w, f := inPlaceWorld(t, limited)
	w.cfg.Loop.SwitchBack = config.SwitchBack{Enabled: true, MinAfter: config.Duration{Duration: time.Hour}, RetryEvery: config.Duration{Duration: 30 * time.Minute}}
	w.cfg.Loop.Probe = config.Probe{Kind: "command", Command: []string{"x"}}
	w.adapters[state.Primary].obs.ResetsAt = t0.Add(2 * time.Hour)
	w.probeOK["claude-other"] = false
	if res := runTick(t, w, t0); res.Target != "codex-main" || len(f.inPlaceWant) != 0 {
		t.Fatalf("setup: %+v", res)
	}
	w.adapters["codex-main"].obs = decide.Observation{State: decide.Idle}
	p := w.adapters[state.Primary]
	p.obs = decide.Observation{State: decide.Idle}
	p.inPlace = []decide.InPlaceVerdict{decide.InPlaceNotIdle, decide.InPlaceConfirmed}
	w.probeOK[state.Primary] = true
	res := runTick(t, w, t0.Add(2*time.Hour+time.Minute))
	if res.Target == state.Primary || p.activated != 0 || len(p.sent) != 0 || !strings.Contains(res.Reason, "turn boundary") {
		t.Fatalf("mid-turn: %+v activated=%d", res, p.activated)
	}
	res = runTick(t, w, t0.Add(3*time.Hour))
	if res.Action != "switch_back" || res.Target != state.Primary || p.activated != 0 || len(p.sent) != 1 {
		t.Fatalf("switch-back: %+v activated=%d", res, p.activated)
	}
	if got := p.inPlaceWant[1]; got.Model != "example-large-model" || got.Reasoning != "high" {
		t.Errorf("want %+v", got)
	}

	w, f = inPlaceWorld(t, decide.Observation{State: decide.Idle}, decide.InPlaceConfirmed)
	st, _ := state.Load(w.dir)
	st.ActiveTarget = "codex-main"
	if err := state.Save(w.dir, st); err != nil {
		t.Fatal(err)
	}
	w.adapters["codex-main"] = &fakeAdapter{obs: limited}
	w.cfg.FallbackSet.Redundancy.MinHealthy = 1
	w.probeOK = map[string]bool{"claude-other": true}
	res = runTick(t, w, t0)
	if res.Target != "claude-other" || len(f.inPlaceWant) != 1 || f.activated != 0 || len(f.sent) != 1 {
		t.Fatalf("from another thread into the opted-in route: %+v wants=%v activated=%d", res, f.inPlaceWant, f.activated)
	}
}

func TestUnflaggedSameThreadSwitchBackSendFailureHolds(t *testing.T) {
	w := newWorld(t, true, true)
	w.cfg.Loop.Agent.BB.Model = "example-large-model"
	w.cfg.FallbackSet.Candidates[1].BB = &config.BB{Thread: "thr_primary", Model: "example-small-model"}
	w.cfg.Loop.SwitchBack = config.SwitchBack{Enabled: true, MinAfter: config.Duration{Duration: time.Hour}, RetryEvery: config.Duration{Duration: 30 * time.Minute}}
	w.cfg.Loop.Probe = config.Probe{Kind: "command", Command: []string{"x"}}
	obs := limited
	obs.ResetsAt = t0.Add(2 * time.Hour)
	p := w.primary(obs)
	reg := &health.Registry{Candidates: map[string]*health.Entry{}}
	for _, id := range []string{"claude-other", "codex-main"} {
		reg.Record(id, probe.Result{At: t0.Add(-time.Hour), Tier: probe.Scheduled, OK: true})
	}
	reg.Save(w.dir)
	w.probeOK = map[string]bool{"claude-other": true, "codex-main": true}
	if res := runTick(t, w, t0); res.Target != "claude-other" {
		t.Fatalf("setup: %+v", res)
	}
	w.adapters["claude-other"].obs = decide.Observation{State: decide.Idle}
	p.obs = decide.Observation{State: decide.Idle}
	p.sendErr = errors.New("bb thread tell: thread_busy")
	w.probeOK[state.Primary] = true
	res := runTick(t, w, t0.Add(2*time.Hour+time.Minute))
	if res.Action != string(decide.AwaitUser) || p.activated != 1 || len(p.inPlaceWant) != 0 || !strings.Contains(res.Reason, "switched the thread of primary") {
		t.Fatalf("%+v activated=%d", res, p.activated)
	}
	if st, _ := state.Load(w.dir); st.Target() != "claude-other" {
		t.Errorf("target %s", st.Target())
	}
	stillHeld(t, w, t0.Add(3*time.Hour))
}

func TestAReturnWaitsForWorkingLanesOnlyWhenItLeavesTheConversation(t *testing.T) {
	for name, c := range map[string]struct {
		edit func(*world, *decide.Observation)
		want string
	}{
		"the same conversation": {func(*world, *decide.Observation) {}, "switch_back"},
		"a lane was not read":   {func(_ *world, o *decide.Observation) { o.ChildrenUnverified = true }, "none"},
		"it works itself":       {func(_ *world, o *decide.Observation) { o.State = decide.Active }, "none"},
		"its probe fails":       {func(w *world, _ *decide.Observation) { w.probeOK[state.Primary] = false }, "none"},
		"another conversation": {func(w *world, _ *decide.Observation) {
			w.cfg.FallbackSet.Candidates[1].BB = &config.BB{Thread: "thr_other", Model: "example-small-model"}
		}, "none"},
	} {
		w, f := inPlaceWorld(t, decide.Observation{State: decide.Idle})
		w.cfg.Loop.SwitchBack.Enabled, w.probeOK[state.Primary] = true, true
		w.adapters[state.Primary].inPlace = []decide.InPlaceVerdict{decide.InPlaceConfirmed}
		f.obs.ActiveChildren = 2
		c.edit(w, &f.obs)
		if err := state.Save(w.dir, state.File{ActiveTarget: "claude-other", TargetSetBy: state.SetByHandoff, LastHandoffAt: t0.Add(-48 * time.Hour), LastSendAttemptAt: t0.Add(-time.Minute)}); err != nil {
			t.Fatal(err)
		}
		res := runTick(t, w, t0)
		if res.Action != c.want || (res.Target == state.Primary) != (c.want == "switch_back") {
			t.Errorf("%s: %+v", name, res)
		}
		if sent := len(w.adapters[state.Primary].sent); (sent == 1) != (c.want == "switch_back") {
			t.Errorf("%s: %d briefs", name, sent)
		}
	}
}
