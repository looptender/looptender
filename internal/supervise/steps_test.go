package supervise

import (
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

func limitedSteps(t *testing.T, w *world) {
	t.Helper()
	w.cfg.Loop.Errors.FailoverOn = []string{"rate_limit"}
	w.cfg.Loop.SwitchBack.RetryEvery.Duration, w.cfg.Loop.SwitchBack.RetryMax.Duration = config.DefaultSwitchBackRetry, 4*time.Hour
	w.cfg.FallbackSet.Redundancy.MinHealthy = 1
	for _, id := range []string{"primary", "claude-other", "codex-main"} {
		w.adapters[id] = &fakeAdapter{name: id, obs: limited}
	}
}

func TestAStepLeftAtALimitRestsWhateverItsCheckSays(t *testing.T) {
	for _, kind := range []string{"command", "claude", "codex"} {
		t.Run(kind, func(t *testing.T) {
			w, _ := declinedWorld(t, decide.ErrRateLimit)
			limitedSteps(t, w)
			for i := range w.cfg.FallbackSet.Candidates {
				w.cfg.FallbackSet.Candidates[i].Probe.Kind = kind
			}
			st, err := state.Load(w.dir)
			if err != nil {
				t.Fatal(err)
			}
			st.NoteLimitLeave("claude-other", routeIdentityOf(w, "claude-other"), t0.Add(-5*time.Minute), time.Time{})
			if err := state.Save(w.dir, st); err != nil {
				t.Fatal(err)
			}
			res := runTick(t, w, t0)
			if res.Handoff == nil || res.Handoff.To != "codex-main" || !strings.Contains(strings.Join(res.Handoff.Skipped, " "), decide.StepRestingReason) {
				t.Fatalf("%+v", res.Handoff)
			}
		})
	}
}

func TestStepsWhoseTurnsKeepHittingALimitDoNotTradePlaces(t *testing.T) {
	w, _ := declinedWorld(t, decide.ErrRateLimit)
	limitedSteps(t, w)
	w.probeOK["same-account"] = false
	moves := 0
	for i := range 36 {
		res := runTick(t, w, t0.Add(time.Duration(i)*10*time.Minute))
		if res.Handoff != nil && res.Handoff.To != "" {
			moves++
		}
	}
	if moves < 3 || moves > 12 {
		t.Fatalf("%d moves in 36 checks", moves)
	}
	st, err := state.Load(w.dir)
	if err != nil || len(st.LimitLeaves) < 2 {
		t.Fatalf("%+v %v", st.LimitLeaves, err)
	}
	if ctl, err := control.Load(w.dir); err != nil || ctl.AwaitingUser {
		t.Fatalf("held for a person: %+v %v", ctl, err)
	}
}

func TestASpentNewThreadCapDoesNotHoldAListThatCanWait(t *testing.T) {
	for name, healthy := range map[string]bool{"the capped step is confirmed": true, "the capped step failed its check": false} {
		t.Run(name, func(t *testing.T) {
			w, _, f := newThreadWorld(t)
			limitedSteps(t, w)
			w.cfg.Loop.Limits.MaxNewThreads = 1
			w.cfg.FallbackSet.Probe.Disabled = true
			w.probeOK["codex-main"], w.probeOK["claude-other"] = false, healthy
			reg, err := health.Load(w.dir)
			if err != nil {
				t.Fatal(err)
			}
			reg.Record("codex-main", probe.Result{At: t0.Add(-5 * time.Minute), Tier: probe.Exact, ErrorClass: "rate_limit"})
			reg.Record("claude-other", probe.Result{At: t0.Add(-time.Minute), Tier: probe.Exact, OK: healthy, ErrorClass: map[bool]string{false: "rate_limit"}[healthy]})
			if err := reg.Save(w.dir); err != nil {
				t.Fatal(err)
			}
			if err := state.Save(w.dir, state.File{NewThreadsCreated: 1}); err != nil {
				t.Fatal(err)
			}
			res := mustThreadTick(t, w, f, t0)
			if ctl, _ := control.Load(w.dir); ctl.AwaitingUser || res.Reason == decide.NewThreadCapReason || len(f.spawned) != 0 {
				t.Fatalf("%+v held=%v", res, ctl.AwaitingUser)
			}
			w.probeOK["codex-main"] = true
			res = mustThreadTick(t, w, f, t0.Add(40*time.Minute))
			if res.Target != "codex-main" || len(f.spawned) != 0 {
				t.Fatalf("the other step was not checked again: %+v handoff=%+v probes=%+v", res, res.Handoff, res.Probes)
			}
		})
	}
}

func TestGoingBackToTheFirstRouteRemembersTheStepLeftAtALimit(t *testing.T) {
	w, _ := declinedWorld(t, decide.ErrRateLimit)
	limitedSteps(t, w)
	w.cfg.Loop.Probe = config.Probe{Kind: "command", Command: []string{"x"}}
	w.probeOK = map[string]bool{"primary": true, "codex-main": true}
	left := t0.Add(-2 * time.Hour)
	st := state.File{ActiveTarget: "codex-main", LastHandoffAt: left, PrimaryResetsAt: t0.Add(time.Minute)}
	st.NoteLeftRoute("primary", left, st.PrimaryResetsAt)
	if err := state.Save(w.dir, st); err != nil {
		t.Fatal(err)
	}
	if res := runTick(t, w, t0); res.Target != "codex-main" {
		t.Fatalf("the first route was tried before its known reset: %+v", res)
	}
	if res := runTick(t, w, t0.Add(10*time.Minute)); res.Target != "primary" {
		t.Fatalf("the first route was not tried after its reset: %+v", res)
	}
	st, err := state.Load(w.dir)
	if err != nil || st.LimitLeaves["codex-main"].Times != 1 {
		t.Fatalf("%+v %v", st.LimitLeaves, err)
	}
	res := runTick(t, w, t0.Add(20*time.Minute))
	if res.Target != "primary" || res.Handoff == nil || !strings.Contains(strings.Join(res.Handoff.Skipped, " "), "codex-main: "+decide.StepRestingReason) {
		t.Fatalf("back on the step just left: %+v handoff=%+v", res, res.Handoff)
	}
}

func routeIdentityOf(w *world, id string) string {
	return (&tick{loop: w.cfg.Loop, fb: w.cfg.FallbackSet}).routeIdentity(id)
}

func heldForAPerson(t *testing.T, w *world) bool {
	t.Helper()
	ctl, err := control.Load(w.dir)
	if err != nil {
		t.Fatal(err)
	}
	return ctl.AwaitingUser
}

func lastStepWorld(t *testing.T) (*world, *fakeAdapter) {
	t.Helper()
	w, _ := declinedWorld(t, decide.ErrRateLimit)
	limitedSteps(t, w)
	w.cfg.Loop.Probe = config.Probe{Kind: "command", Command: []string{"x"}}
	w.cfg.Loop.Errors.ReportWaitAfter = config.Duration{Duration: 6 * time.Hour}
	w.cfg.Loop.Report = &config.Report{Events: []string{"limit_wait", "await_user"}}
	w.probeOK, w.probeClass = map[string]bool{}, map[string]string{}
	if err := state.Save(w.dir, state.File{ActiveTarget: "codex-main", LastHandoffAt: t0.Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	last := w.adapters["codex-main"]
	last.obs.ResetUnknown = true
	return w, last
}

func TestSevenDaysAtALimitWithNoResetEndInAReportAndFurtherTries(t *testing.T) {
	w, last := lastStepWorld(t)
	var tries []time.Time
	for i := range 7 * 48 {
		at := t0.Add(time.Duration(i) * 30 * time.Minute)
		before := len(last.sent)
		res := runTick(t, w, at)
		if res.Target != "codex-main" || heldForAPerson(t, w) {
			t.Fatalf("check %d: %+v", i, res)
		}
		if len(last.sent) > before {
			tries = append(tries, at)
		}
	}
	if len(tries) < 35 || len(tries) > 55 {
		t.Fatalf("%d tries in 7 days", len(tries))
	}
	for i := len(tries) - 5; i < len(tries); i++ {
		if gap := tries[i].Sub(tries[i-1]); gap != 4*time.Hour {
			t.Fatalf("tries %s apart", gap)
		}
	}
	reports := limitWaitReports(w)
	if len(reports) != 1 || !strings.Contains(reports[0].Text, "no reset time") || reports[0].Data["reason"] != "limit_no_fallback" {
		t.Fatalf("%+v", reports)
	}
	since := reports[0].Data["waitingSince"].(time.Time)
	if waited := reports[0].At.Sub(since); waited < 6*time.Hour || waited > 7*time.Hour {
		t.Fatalf("reported %s after the wait began", waited)
	}
	end := t0.Add(7 * 24 * time.Hour)
	last.obs = decide.Observation{State: decide.Idle}
	runTick(t, w, end)
	st := loadState(t, w)
	if st.StepWait != nil || st.LimitWaitReport != nil {
		t.Fatalf("the wait did not end: %+v %+v", st.StepWait, st.LimitWaitReport)
	}
}

func TestAFirstRouteThatAlwaysHitsItsLimitIsNotGoneBackToOnEveryCheck(t *testing.T) {
	w, _ := declinedWorld(t, decide.ErrRateLimit)
	limitedSteps(t, w)
	w.cfg.Loop.Probe = config.Probe{Kind: "command", Command: []string{"x"}}
	w.cfg.Loop.SwitchBack.Enabled = true
	w.cfg.Loop.SwitchBack.MinAfter.Duration, w.cfg.Loop.SwitchBack.MinOnRoute.Duration = config.DefaultSwitchBackAfter, config.DefaultSwitchBackMinOn
	w.cfg.Loop.SwitchBack.MaxProbesPerDay = config.DefaultSwitchBackProbes
	w.probeOK = map[string]bool{"primary": true, "claude-other": true}
	w.adapters["claude-other"].obs = decide.Observation{State: decide.Idle}
	moves, at := 0, "primary"
	for i := range 48 * 6 {
		if res := runTick(t, w, t0.Add(time.Duration(i)*10*time.Minute)); res.Target != at {
			moves, at = moves+1, res.Target
		}
	}
	if moves < 4 || moves > 16 || heldForAPerson(t, w) {
		t.Fatalf("%d moves in 48 hours", moves)
	}
}

func TestAFirstRouteThatFailsForAnotherReasonLeadsToAPerson(t *testing.T) {
	for class, held := range map[string]bool{"auth": true, "unknown": true, "refused": true, "rate_limit": false} {
		t.Run(class, func(t *testing.T) {
			w, _ := lastStepWorld(t)
			w.probeClass = map[string]string{"primary": class, "claude-other": "auth", "same-account": "auth"}
			for i := range 48 {
				runTick(t, w, t0.Add(time.Duration(i)*30*time.Minute))
			}
			if got := heldForAPerson(t, w); got != held {
				t.Fatalf("held %v", got)
			}
		})
	}
}

func TestARefusedStepIsNotCheckedAgain(t *testing.T) {
	for class, again := range map[string]bool{"refused": false, "restricted": false, "auth": true, "rate_limit": true} {
		t.Run(class, func(t *testing.T) {
			w, _ := lastStepWorld(t)
			w.cfg.FallbackSet.Probe.Disabled = true
			reg := &health.Registry{Candidates: map[string]*health.Entry{}}
			reg.Record("claude-other", probe.Result{At: t0.Add(-9 * time.Hour), Tier: probe.Exact, ErrorClass: class})
			if err := reg.Save(w.dir); err != nil {
				t.Fatal(err)
			}
			w.probeClass["claude-other"] = class
			runTick(t, w, t0)
			if got := strings.Contains(strings.Join(w.probes, " "), "claude-other:"); got != again {
				t.Fatalf("checks %v", w.probes)
			}
		})
	}
}

func TestTheFirstRouteIsNotTriedAfterARefusalOrPastTheDailyCap(t *testing.T) {
	due := func(change func(*state.File)) bool {
		w, _ := lastStepWorld(t)
		w.cfg.Loop.SwitchBack.MaxProbesPerDay = 3
		st := loadState(t, w)
		change(&st)
		reg := &health.Registry{Candidates: map[string]*health.Entry{}}
		tk := &tick{loop: w.cfg.Loop, fb: w.cfg.FallbackSet, reg: reg, st: st, now: t0, res: &Result{}}
		return tk.firstStepDue("codex-main", "")
	}
	probed := func(n int) func(*state.File) {
		return func(st *state.File) {
			for range n {
				st.ReturnProbes = append(st.ReturnProbes, t0.Add(-2*time.Hour))
			}
		}
	}
	for name, c := range map[string]struct {
		change func(*state.File)
		want   bool
	}{
		"nothing in the way":            {func(*state.File) {}, true},
		"a refused or restricted check": {func(st *state.File) { st.SwitchBackRejected = 99 }, false},
		"below the daily cap":           {probed(2), true},
		"at the daily cap":              {probed(3), false},
		"resting": {func(st *state.File) {
			st.LimitLeaves = map[string]decide.LimitLeave{"primary": {At: t0.Add(-time.Minute), Times: 1, Route: "identity"}}
		}, false},
	} {
		if name == "resting" {
			w, _ := lastStepWorld(t)
			id := routeIdentityOf(w, "primary")
			c.change = func(st *state.File) { st.NoteLimitLeave("primary", id, t0.Add(-time.Minute), time.Time{}) }
		}
		if got := due(c.change); got != c.want {
			t.Errorf("%s: due %v", name, got)
		}
	}
}

func TestStepsAreNotCheckedWhileARuleHoldsTheLoop(t *testing.T) {
	w, _ := lastStepWorld(t)
	ok := decide.Input{Control: decide.Control{Enabled: true}, InWindow: true, Failover: decide.Failover{Eligible: true}, Obs: limited}
	for name, c := range map[string]struct {
		change func(*decide.Input)
		want   bool
	}{
		"nothing holds it":       {func(*decide.Input) {}, true},
		"stopped":                {func(in *decide.Input) { in.Control.Stop = true }, false},
		"paused":                 {func(in *decide.Input) { in.Control.Paused = true }, false},
		"waiting for a person":   {func(in *decide.Input) { in.Control.AwaitingUser = true }, false},
		"completed":              {func(in *decide.Input) { in.Control.Completed = true }, false},
		"off":                    {func(in *decide.Input) { in.Control.Enabled = false }, false},
		"provider restriction":   {func(in *decide.Input) { in.ProviderRestricted = true }, false},
		"account hold":           {func(in *decide.Input) { in.AccountHeld = true }, false},
		"account holds unread":   {func(in *decide.Input) { in.AccountHoldsUnreadable = true }, false},
		"an unrecovered refusal": {func(in *decide.Input) { in.RefusalStreak = 1 }, false},
		"an unknown error":       {func(in *decide.Input) { in.Obs.ErrorClass = decide.ErrUnknown }, false},
	} {
		in := ok
		c.change(&in)
		tk := &tick{loop: w.cfg.Loop, fb: w.cfg.FallbackSet, reg: &health.Registry{}, now: t0}
		if got := tk.limitNeedsAStep(in); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestARestEndsWithResumeOrAnotherAccount(t *testing.T) {
	w, _ := lastStepWorld(t)
	st := loadState(t, w)
	for range 4 {
		st.NoteLimitLeave("claude-other", routeIdentityOf(w, "claude-other"), t0, time.Time{})
	}
	rested := func(st state.File) bool {
		return (&tick{loop: w.cfg.Loop, fb: w.cfg.FallbackSet, st: st, now: t0.Add(time.Hour)}).stepRested("claude-other")
	}
	if rested(st) {
		t.Fatal("the step does not rest")
	}
	resumed := st
	resumed.RetryRepaired()
	if !rested(resumed) {
		t.Fatal("the rest outlived Resume")
	}
	for i := range w.cfg.FallbackSet.Candidates {
		if c := &w.cfg.FallbackSet.Candidates[i]; c.ID == "claude-other" {
			c.Account = "example-other-account"
		}
	}
	if !rested(st) {
		t.Fatal("the rest outlived a changed account")
	}
}

func TestAnOverloadedComputerDoesNotTurnTheWaitIntoAHold(t *testing.T) {
	run := func(overloaded int) (busy []int) {
		w, last := lastStepWorld(t)
		for i := range 12 {
			setHost(t, true, map[bool]float64{true: 150, false: 4}[i == overloaded])
			probes, sent := len(w.probes), len(last.sent)
			runTick(t, w, t0.Add(time.Duration(i)*30*time.Minute))
			if heldForAPerson(t, w) {
				t.Fatalf("overloaded at %d: check %d held the loop", overloaded, i)
			}
			if len(w.probes) > probes {
				busy = append(busy, i)
			}
			if i == overloaded && (len(w.probes) != probes || len(last.sent) != sent) {
				t.Fatalf("overloaded at %d: work was started: %v, %d sends", overloaded, w.probes[probes:], len(last.sent)-sent)
			}
		}
		return busy
	}
	busy := run(-1)
	if len(busy) < 2 {
		t.Fatalf("steps are checked only at %v, so this shows too little", busy)
	}
	for _, i := range append(busy, 10) {
		run(i)
	}
}

func TestAnotherErrorDuringTheWaitGetsItsOwnReprompts(t *testing.T) {
	for class, held := range map[decide.ErrorClass]bool{decide.ErrOverloaded: false, decide.ErrNetwork: false, decide.ErrUnknown: false, decide.ErrAuth: true} {
		t.Run(string(class), func(t *testing.T) {
			w, last := lastStepWorld(t)
			for i := range 20 {
				runTick(t, w, t0.Add(time.Duration(i)*30*time.Minute))
			}
			if heldForAPerson(t, w) || loadState(t, w).StepWait == nil {
				t.Fatal("the loop does not wait")
			}
			last.obs = decide.Observation{State: decide.Error, ErrorClass: class}
			at, sent := t0.Add(10*time.Hour), len(last.sent)
			runTick(t, w, at)
			if heldForAPerson(t, w) != held {
				t.Fatalf("held: %v", !held)
			}
			if held {
				return
			}
			for i := 1; i < 12 && !heldForAPerson(t, w); i++ {
				runTick(t, w, at.Add(time.Duration(i)*30*time.Minute))
			}
			if got := len(last.sent) - sent; !heldForAPerson(t, w) || got != w.cfg.Loop.Errors.MaxReprompts {
				t.Fatalf("%d re-prompts for the new error, held %v", got, heldForAPerson(t, w))
			}
		})
	}
}

func TestAStepOverItsSwitchPointDoesNotTradePlacesWithALimitedOne(t *testing.T) {
	w, _ := declinedWorld(t, decide.ErrRateLimit)
	limitedSteps(t, w)
	w.probeOK = map[string]bool{"claude-other": true, "codex-main": true}
	w.adapters["claude-other"].obs = decide.Observation{State: decide.Idle}
	reset := t0.Add(48 * time.Hour)
	moves, at := 0, "primary"
	for i := range 36 {
		now := t0.Add(time.Duration(i) * 10 * time.Minute)
		reg, err := health.Load(w.dir)
		if err != nil {
			t.Fatal(err)
		}
		for j := range w.cfg.FallbackSet.Candidates {
			if c := &w.cfg.FallbackSet.Candidates[j]; c.ID == "claude-other" {
				c.SwitchAt = 0.8
				c.Probe.Kind, c.Probe.Model = "claude", "example-small"
				id := probe.UsageIdentity(*c)
				reg.Record(c.ID, probe.Result{OK: true, Tier: probe.Scheduled, At: now, UsageIdentity: id,
					Usage: &probe.Usage{At: now, Source: probe.UsageSourceClaude, Identity: id, Windows: []probe.UsageWindow{{Key: "five_hour", Used: 0.95, ResetsAt: &reset}}}})
			}
		}
		if err := reg.Save(w.dir); err != nil {
			t.Fatal(err)
		}
		if res := runTick(t, w, now); res.Target != at {
			moves, at = moves+1, res.Target
		}
	}
	if moves < 3 || moves > 14 {
		t.Fatalf("%d moves in 36 checks", moves)
	}
}
