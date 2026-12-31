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
			st.NoteLimitLeave("claude-other", t0.Add(-5*time.Minute), time.Time{})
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
