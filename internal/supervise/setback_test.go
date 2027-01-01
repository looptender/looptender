package supervise

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

func stuckStep(t *testing.T, effort string, moves map[string]string) (*world, *effortAdapter, func(time.Time) Result) {
	t.Helper()
	w, e, tick := stepEffortWorld(t, effort)
	e.model, e.moves = strongModel+"[1m]", moves
	e.onStep = func(what string) {
		if what == "model" && strings.HasPrefix(e.models[len(e.models)-1], strongModel) {
			e.setErr = errors.New("fictional")
		}
	}
	return w, e, tick
}

func TestAFailedStepThatCannotBeSetBackStaysOnRecordAndIsTriedAgain(t *testing.T) {
	w, e, tick := stuckStep(t, "low", map[string]string{weakModel + " low": "high", weakModel + " minimal": "high", weakModel + " none": "high"})
	res := tick(t0)
	rec := stepRecord(t, w)
	if res.ModelStep != "step_failed" || rec == nil || rec.Failed || rec.SetBackError == "" || rec.SetBack == nil ||
		rec.SetBack.On != weakModel || rec.SetBack.OnEffort != "high" || rec.SetBack.Model != strongModel+"[1m]" || rec.SetBack.Effort != "low" {
		t.Fatalf("%+v %+v", res, rec)
	}
	if got := rec.SetBack.RunsOn(); got != "it runs on "+weakModel+" at effort high" {
		t.Fatal(got)
	}
	tries := len(e.models)
	if _, err := control.Update(w.dir, func(f *control.File) { f.Paused = true }); err != nil {
		t.Fatal(err)
	}
	if tick(t0.Add(time.Hour)); len(e.models) != tries {
		t.Fatal("the model was changed while the loop was paused")
	}
	if _, err := control.Update(w.dir, func(f *control.File) { f.Paused = false }); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 12; i++ {
		tick(t0.Add(time.Duration(i+1) * time.Hour))
	}
	if len(e.models) != tries+12 || e.model != weakModel {
		t.Fatalf("%d further tries, want 12, on %s", len(e.models)-tries, e.model)
	}
	e.onStep, e.setErr = nil, nil
	tick(t0.Add(40 * time.Hour))
	if e.model != strongModel+"[1m]" || e.effort != "low" {
		t.Fatalf("on %s at %s", e.model, e.effort)
	}
	if rec := stepRecord(t, w); rec != nil && (rec.SetBack != nil || rec.SetBackError != "" || !rec.Failed) {
		t.Fatalf("%+v", rec)
	}
}

func TestASetBackLeavesAModelAPersonChose(t *testing.T) {
	w, e, tick := stuckStep(t, "low", map[string]string{weakModel + " low": "high", weakModel + " minimal": "high", weakModel + " none": "high"})
	tick(t0)
	tries := len(e.models)
	e.model, e.effort, e.onStep, e.setErr = thirdModel, "medium", nil, nil
	tick(t0.Add(2 * time.Hour))
	if rec := stepRecord(t, w); len(e.models) != tries || e.model != thirdModel || e.effort != "medium" || rec == nil || rec.SetBack != nil || !rec.Failed {
		t.Fatalf("on %s at %s: %+v", e.model, e.effort, rec)
	}
}

func TestAFailedStepKeepsTheVersionOfTheModel(t *testing.T) {
	_, e, tick := stepEffortWorld(t, "low")
	e.model = strongModel + "[1m]"
	e.moves = map[string]string{weakModel + " low": "high", weakModel + " minimal": "high", weakModel + " none": "high"}
	if res := tick(t0); res.ModelStep != "step_failed" || e.model != strongModel+"[1m]" || e.effort != "low" {
		t.Fatalf("%+v on %s at %s", res, e.model, e.effort)
	}
}

type flakyReads struct {
	*effortAdapter
	reads int
	fail  int
}

func (f *flakyReads) ThreadOptions(ctx context.Context) decide.ThreadOptions {
	if f.reads++; f.reads == f.fail {
		return decide.ThreadOptions{}
	}
	return f.effortAdapter.ThreadOptions(ctx)
}

func TestOneFailedReadDoesNotLowerTheEffort(t *testing.T) {
	_, e, _ := stepEffortWorld(t, "high")
	f := &flakyReads{effortAdapter: e, fail: 1}
	tk := &tick{ctx: context.Background(), now: t0, deadline: time.Now().Add(time.Minute), opts: Options{Clock: time.Now}}
	got, err := tk.changeModel(f, strongModel, weakModel, "high", "high")
	if err != nil || got != "high" || e.effort != "high" || len(e.models) != 1 {
		t.Fatalf("%q %v at %s after %d changes", got, err, e.effort, len(e.models))
	}
}

func TestAFailedSecondStepStillGoesBackToTheFirstModel(t *testing.T) {
	w, e, tick := stepEffortWorld(t, "low")
	tick(t0)
	e.obs = modelLimit("seven_day_sonnet", t0.Add(40*time.Hour))
	e.obs.TurnModel = weakModel
	e.moves = map[string]string{thirdModel + " low": "high", thirdModel + " minimal": "high", thirdModel + " none": "high"}
	if res := tick(t0.Add(time.Hour)); res.ModelStep != "step_failed" || e.model != weakModel || e.effort != "low" {
		t.Fatalf("%+v on %s at %s", res, e.model, e.effort)
	}
	tries := len(e.models)
	tick(t0.Add(2 * time.Hour))
	if rec := stepRecord(t, w); len(e.models) != tries || rec == nil || rec.To != weakModel || rec.Failed {
		t.Fatalf("%d changes, %+v", len(e.models)-tries, rec)
	}
	e.obs = worked(weakModel)
	if res := tick(t0.Add(41 * time.Hour)); res.ModelStep != "stepped_back" || e.model != strongModel || e.effort != "low" {
		t.Fatalf("%+v on %s at %s", res, e.model, e.effort)
	}
}

func TestAChangeBackThatStopsHalfwayIsUndoneBeforeItIsTriedAgain(t *testing.T) {
	w, e, tick := stepEffortWorld(t, "low")
	tick(t0)
	e.obs = worked(weakModel)
	raised := map[string]string{strongModel + " low": "high", strongModel + " minimal": "high", strongModel + " none": "high"}
	e.moves = raised
	e.onStep = func(what string) {
		if what == "model" && e.models[len(e.models)-1] == weakModel {
			e.setErr = errors.New("fictional")
		}
	}
	tick(t0.Add(31 * time.Hour))
	rec := stepRecord(t, w)
	if rec == nil || rec.SetBack == nil || rec.SetBack.On != strongModel || rec.SetBack.OnEffort != "high" || rec.SetBack.Model != weakModel {
		t.Fatalf("%+v", rec)
	}
	e.onStep, e.setErr, e.moves = nil, nil, map[string]string{}
	tick(t0.Add(33 * time.Hour))
	if e.model != strongModel || e.effort != "low" || stepRecord(t, w) != nil {
		t.Fatalf("on %s at %s: %+v", e.model, e.effort, stepRecord(t, w))
	}
}

func TestARetryAPersonScheduledIsNotHeldBeforeItsOwnTime(t *testing.T) {
	const patience = 90 * time.Minute
	for name, resets := range map[string]time.Time{"no reset": {}, "a reset that has passed": t0.Add(-time.Hour)} {
		w, q := queuedOwnRetry(t)
		sendAt := t0.Add(5 * time.Hour)
		q.obs.ResetsAt, q.obs.Queued = resets, 1
		q.own = adapter.OwnRetry{Owner: decide.RetryUnproven, Queued: 1, SendAt: sendAt}
		var held time.Duration
		for d := time.Duration(0); d <= 24*time.Hour && held == 0; d += 10 * time.Minute {
			res, err := Tick(context.Background(), w.cfg, w.queuedOpts(q, t0.Add(d)))
			if err != nil {
				t.Fatal(err)
			}
			if res.Action == "await_user" {
				held = d
			}
		}
		if held < 5*time.Hour || held > 5*time.Hour+patience || q.cancels != 0 || len(q.sent) != 0 {
			t.Errorf("%s: held after %s", name, held)
		}
	}
}

func TestAStepChosenByTimingWaitsForTheFirstRouteInsteadOfAPerson(t *testing.T) {
	for name, resets := range map[string]time.Time{"no reset": {}, "a reported reset": t0.Add(48 * time.Hour)} {
		t.Run(name, func(t *testing.T) {
			w, last := lastStepWorld(t)
			last.obs.ResetsAt, last.obs.ResetUnknown = resets, resets.IsZero()
			editState(t, w, func(s *state.File) { s.TargetSetBy = state.SetByTiming })
			w.probeOK["primary"] = true
			w.adapters["primary"].obs = decide.Observation{State: decide.Idle}
			for i := range 24 {
				res := runTick(t, w, t0.Add(time.Duration(i)*10*time.Minute))
				if heldForAPerson(t, w) {
					t.Fatalf("held after %d checks although the first route works", i)
				}
				if res.Target == "primary" {
					return
				}
			}
			t.Fatal("the loop never went back to the first route")
		})
	}
}
