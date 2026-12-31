package supervise

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

const (
	strongModel = "claude-opus-example"
	weakModel   = "claude-sonnet-example"
	thirdModel  = "claude-haiku-example"
)

type effortAdapter struct {
	*steppingAdapter
	model, effort string
	levels        map[string][]string
	moves         map[string]string
	unread        bool
	highest       int
}

func (e *effortAdapter) ThreadOptions(context.Context) decide.ThreadOptions {
	if e.unread {
		return decide.ThreadOptions{}
	}
	return decide.ThreadOptions{Read: true, OptionsKnown: true, Model: e.model, Reasoning: e.effort}
}

func (e *effortAdapter) SetModel(ctx context.Context, model, effort string) error {
	if err := e.steppingAdapter.SetModel(ctx, model, effort); err != nil {
		return err
	}
	if to, ok := e.moves[model+" "+effort]; ok {
		effort = to
	} else if l := e.levels[model]; l != nil && !slices.Contains(l, effort) {
		return errors.New("fictional: no such level")
	}
	e.model, e.effort = model, effort
	return nil
}

func stepEffortWorld(t *testing.T, effort string) (*world, *effortAdapter, func(time.Time) Result) {
	t.Helper()
	obs := modelLimit("seven_day_opus", t0.Add(30*time.Hour))
	obs.TurnModel = strongModel
	w, s := steppingWorld(t, obs)
	e := &effortAdapter{steppingAdapter: s, model: strongModel, effort: effort, levels: map[string][]string{}, moves: map[string]string{}}
	if err := state.SaveModelStepSetting(w.dir, &state.ModelStepSetting{Models: []string{strongModel, weakModel, thirdModel}, SetAt: t0}); err != nil {
		t.Fatal(err)
	}
	return w, e, func(at time.Time) Result {
		t.Helper()
		o := w.opts(at)
		o.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return e, nil }
		res, err := Tick(context.Background(), w.cfg, o)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
}

func stepRecord(t *testing.T, w *world) *state.ModelStep {
	t.Helper()
	rec, err := state.LoadModelStep(w.dir)
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

func TestAStepKeepsTheEffortAndTheSetBackRestoresIt(t *testing.T) {
	back := t0.Add(31 * time.Hour)
	for name, c := range map[string]struct {
		effort, person   string
		levels           []string
		during, restored string
	}{
		"the weaker model has the level":     {"high", "", nil, "high", "high"},
		"the weaker model has a lower one":   {"max", "", []string{"low", "medium", "high"}, "high", "max"},
		"a person lowered it meanwhile":      {"high", "low", nil, "high", "low"},
		"a level Looptender does not know":   {"example", "", nil, "example", "example"},
		"a conversation without an effort":   {"", "", nil, "", ""},
		"a person raised it on the weak one": {"low", "medium", nil, "low", "medium"},
	} {
		t.Run(name, func(t *testing.T) {
			_, e, tick := stepEffortWorld(t, c.effort)
			if c.levels != nil {
				e.levels[weakModel] = c.levels
			}
			if res := tick(t0); res.ModelStep != "stepped_down" || e.model != weakModel || e.effort != c.during {
				t.Fatalf("%+v on %s at %s", res, e.model, e.effort)
			}
			if c.person != "" {
				e.effort = c.person
			}
			e.obs = worked(weakModel)
			if res := tick(back); res.ModelStep != "stepped_back" || e.model != strongModel || e.effort != c.restored {
				t.Fatalf("%+v on %s at %s", res, e.model, e.effort)
			}
		})
	}
}

func TestAStepThatWouldRaiseTheEffortIsNotMade(t *testing.T) {
	for name, c := range map[string]struct {
		effort string
		moves  map[string]string
	}{
		"none becomes low":                 {"none", map[string]string{weakModel + " none": "low"}},
		"max becomes a level above it":     {"max", map[string]string{weakModel + " max": "ultracode", weakModel + " xhigh": "ultracode", weakModel + " high": "ultracode"}},
		"a level it does not know changes": {"example", map[string]string{weakModel + " example": "high"}},
	} {
		t.Run(name, func(t *testing.T) {
			w, e, tick := stepEffortWorld(t, c.effort)
			e.moves = c.moves
			if res := tick(t0); res.ModelStep != "step_failed" || e.model != strongModel || e.effort != c.effort || len(e.sent) != 0 {
				t.Fatalf("%+v on %s at %s", res, e.model, e.effort)
			}
			if rec := stepRecord(t, w); rec == nil || !rec.Failed {
				t.Fatalf("%+v", rec)
			}
		})
	}
	_, e, tick := stepEffortWorld(t, "max")
	e.moves[weakModel+" max"] = "ultracode"
	if res := tick(t0); res.ModelStep != "stepped_down" || e.effort != "xhigh" {
		t.Fatalf("no lower level was tried: %+v at %s", res, e.effort)
	}
	w, e, tick := stepEffortWorld(t, "high")
	e.unread = true
	if res := tick(t0); res.ModelStep != "" || len(e.models) != 0 || stepRecord(t, w) != nil {
		t.Fatalf("the model was changed at an effort nobody could read: %+v %v", res, e.models)
	}
}

func TestASetBackThatWouldRaiseTheEffortLeavesTheWeakerModel(t *testing.T) {
	_, e, tick := stepEffortWorld(t, "none")
	tick(t0)
	e.obs, e.moves = worked(weakModel), map[string]string{strongModel + " none": "low"}
	if res := tick(t0.Add(31 * time.Hour)); res.ModelStep != "" || e.model != weakModel || e.effort != "none" || !strings.Contains(strings.Join(res.Warnings, " "), "stepping the model back") {
		t.Fatalf("%+v on %s at %s", res, e.model, e.effort)
	}
}

func failedSetBack(t *testing.T, queued int) (*world, *effortAdapter, func(time.Time) Result) {
	t.Helper()
	w, e, tick := stepEffortWorld(t, "high")
	e.obs.Queued = queued
	if queued > 0 {
		e.queue = adapter.OwnRetry{Owner: decide.RetryOwn, ID: "qm_example1", Queued: queued}
	}
	e.onStep = func(what string) {
		if what != "model" {
			return
		}
		if len(e.models) > 1 {
			e.setErr = errors.New("fictional")
			return
		}
		if _, err := control.Update(w.dir, func(f *control.File) { f.Paused = true }); err != nil {
			t.Fatal(err)
		}
	}
	res := tick(t0)
	rec := stepRecord(t, w)
	if res.ModelStep != "stepped_down" || len(e.sent) != 0 || e.model != weakModel || rec == nil || !rec.Unsent || rec.SetBackError == "" {
		t.Fatalf("%+v %+v", res, rec)
	}
	if res := tick(t0.Add(time.Hour)); res.Action != "none" || len(e.sent) != 0 {
		t.Fatalf("sent while paused: %+v", res)
	}
	e.onStep, e.setErr = nil, nil
	if _, err := control.Update(w.dir, func(f *control.File) { f.Paused = false }); err != nil {
		t.Fatal(err)
	}
	return w, e, tick
}

func TestAFailedSetBackIsFollowedByOneRepromptOnTheModelInUse(t *testing.T) {
	for _, queued := range []int{0, 1} {
		w, e, tick := failedSetBack(t, queued)
		changes := len(e.models)
		res := tick(t0.Add(2 * time.Hour))
		if res.Action != "reprompt" || len(e.sent) != 1 || e.cancels != queued || len(e.models) != changes || !strings.Contains(e.sent[0], "[keepgoing:model-step to="+weakModel) {
			t.Fatalf("queued %d: %+v sent %q cancels %d", queued, res, e.sent, e.cancels)
		}
		e.obs.Queued = 0
		tick(t0.Add(3 * time.Hour))
		if rec := stepRecord(t, w); len(e.sent) != 1 || rec == nil || rec.Unsent || rec.SetBackError == "" {
			t.Fatalf("queued %d: sent %d %+v", queued, len(e.sent), rec)
		}
	}
	for name, obs := range map[string]decide.Observation{"a person used it": worked(weakModel), "it hit a limit there": func() decide.Observation {
		o := modelLimit("seven_day_sonnet", t0.Add(30*time.Hour))
		o.TurnModel = weakModel
		return o
	}()} {
		w, e, tick := failedSetBack(t, 0)
		e.obs = obs
		res := tick(t0.Add(2 * time.Hour))
		if rec := stepRecord(t, w); strings.Contains(res.Reason, "nothing was sent on it yet") || rec == nil || rec.Unsent {
			t.Errorf("%s: %+v %+v", name, res, rec)
		}
	}
}

func TestAPauseDuringASecondStepKeepsTheRecordInForce(t *testing.T) {
	w, e, tick := stepEffortWorld(t, "high")
	tick(t0)
	before := stepRecord(t, w)
	e.obs = modelLimit("seven_day_sonnet", t0.Add(40*time.Hour))
	e.obs.TurnModel = weakModel
	changes := len(e.models)
	e.onStep = func(what string) {
		if what == "model" && len(e.models) == changes+1 {
			if _, err := control.Update(w.dir, func(f *control.File) { f.Paused = true }); err != nil {
				t.Fatal(err)
			}
		}
	}
	res := tick(t0.Add(time.Hour))
	if after := stepRecord(t, w); res.ModelStep != "" || e.model != weakModel || !reflect.DeepEqual(before, after) {
		t.Fatalf("%+v on %s: %+v, was %+v", res, e.model, after, before)
	}
}

func TestAStepThatDoesNotHappenKeepsTheLimitCounts(t *testing.T) {
	for name, stop := range map[string]func(*testing.T, *world, *effortAdapter){
		"the effort cannot be read": func(_ *testing.T, _ *world, e *effortAdapter) { e.unread = true },
		"paused at the model change": func(t *testing.T, w *world, e *effortAdapter) {
			e.onStep = func(what string) {
				if what == "model" && len(e.models) == 1 {
					if _, err := control.Update(w.dir, func(f *control.File) { f.Paused = true }); err != nil {
						t.Fatal(err)
					}
				}
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			w, e, tick := stepEffortWorld(t, "high")
			w.cfg.Loop.Errors.Backoff = config.Duration{Duration: 10 * time.Minute}
			e.obs = noReset(strongModel, "turn-1")
			tick(t0)
			tick(t0.Add(10 * time.Minute))
			before, err := state.LoadModelLimit(w.dir)
			if err != nil || before.Strike == nil {
				t.Fatalf("%+v %v", before, err)
			}
			e.obs = noReset(strongModel, "turn-2")
			stop(t, w, e)
			if res := tick(t0.Add(15 * time.Minute)); res.ModelStep != "" || e.model != strongModel {
				t.Fatalf("%+v", res)
			}
			if after, err := state.LoadModelLimit(w.dir); err != nil || !reflect.DeepEqual(before, after) {
				t.Fatalf("%+v, was %+v %v", after, before, err)
			}
		})
	}
}
