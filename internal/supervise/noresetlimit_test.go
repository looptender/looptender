package supervise

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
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
	largeModel  = "claude-example-large"
	mediumModel = "claude-sample-medium"
	smallModel  = "claude-specimen-small"
)

func noReset(model, turn string) decide.Observation {
	return decide.Observation{State: decide.Error, ErrorClass: decide.ErrRateLimit, NoResetLimit: true, TurnModel: model, ErrorTurn: turn}
}

func worked(model string) decide.Observation {
	return decide.Observation{State: decide.Idle, TurnModel: model}
}

func noResetWorld(t *testing.T, on bool) (*world, *steppingAdapter) {
	w, s := steppingWorld(t, noReset(largeModel, "turn-1"))
	w.cfg.Loop.Errors.Backoff = config.Duration{Duration: 10 * time.Minute}
	if on {
		if err := state.SaveModelStepSetting(w.dir, &state.ModelStepSetting{Models: []string{largeModel, mediumModel, smallModel}, SetAt: t0}); err != nil {
			t.Fatal(err)
		}
	}
	return w, s
}

func TestALimitWithNoResetStepsDownOnlyAfterOneSpacedRepromptFailsToo(t *testing.T) {
	w, s := noResetWorld(t, true)
	for _, m := range []int{0, 5, 9} {
		if res := stepTick(t, w, s, t0.Add(time.Duration(m)*time.Minute)); res.Action != "none" || res.Reason != decide.NoResetWaitReason || len(s.sent) != 0 {
			t.Fatalf("+%dm: %+v", m, res)
		}
	}
	if res := stepTick(t, w, s, t0.Add(10*time.Minute)); res.Action != "reprompt" || res.ModelStep != "" || len(s.sent) != 1 || len(s.models) != 0 {
		t.Fatalf("%+v %v", res, s.models)
	}
	s.obs = noReset(largeModel, "turn-2")
	at := t0.Add(15 * time.Minute)
	res := stepTick(t, w, s, at)
	if res.ModelStep != "stepped_down" || len(s.models) != 1 || s.models[0] != mediumModel || len(s.sent) != 2 || !strings.Contains(s.sent[1], "resets=unknown") || !strings.Contains(s.sent[1], "No reset was reported") {
		t.Fatalf("%+v %v %q", res, s.models, s.sent)
	}
	rec, err := state.LoadModelStep(w.dir)
	if err != nil || rec == nil || !rec.NoReset || rec.From != largeModel || !rec.ResetsAt.Equal(at.Add(5*time.Minute)) {
		t.Fatalf("%+v %v", rec, err)
	}
}

func TestWithoutTheOptInANoResetLimitIsRepromptedAsBefore(t *testing.T) {
	w, s := noResetWorld(t, false)
	if res := stepTick(t, w, s, t0); res.Action != "reprompt" || len(s.sent) != 1 {
		t.Fatalf("%+v", res)
	}
	s.obs = noReset(largeModel, "turn-2")
	stepTick(t, w, s, t0.Add(15*time.Minute))
	if l, _ := state.LoadModelLimit(w.dir); len(s.models) != 0 || l.Strike != nil {
		t.Fatalf("%v %+v", s.models, l)
	}
}

func TestTheTryOfTheStrongerModelComesLaterEachTimeItFails(t *testing.T) {
	w, s := noResetWorld(t, true)
	stepTick(t, w, s, t0)
	stepTick(t, w, s, t0.Add(10*time.Minute))
	at := t0.Add(15 * time.Minute)
	for i, after := range []time.Duration{5 * time.Minute, 15 * time.Minute, 45 * time.Minute, 2 * time.Hour, 6 * time.Hour, 6 * time.Hour} {
		s.obs = noReset(largeModel, "turn-large-"+string(rune('a'+i)))
		if res := stepTick(t, w, s, at); res.ModelStep != "stepped_down" {
			t.Fatalf("try %d: %+v", i, res)
		}
		s.obs = worked(mediumModel)
		if res := stepTick(t, w, s, at.Add(after-time.Minute)); res.ModelStep != "" {
			t.Fatalf("try %d came early: %+v", i, res)
		}
		at = at.Add(after)
		if res := stepTick(t, w, s, at); res.ModelStep != "stepped_back" {
			t.Fatalf("try %d did not come: %+v", i, res)
		}
		at = at.Add(time.Minute)
	}
	s.obs = worked(largeModel)
	stepTick(t, w, s, at)
	if l, err := state.LoadModelLimit(w.dir); l.Ladder != nil || l.Strike != nil || err != nil {
		t.Fatalf("kept after a turn worked: %+v %v", l, err)
	}
	changes := len(s.models)
	s.obs = noReset(largeModel, "turn-later")
	if res := stepTick(t, w, s, at.Add(time.Hour)); res.ModelStep != "" || len(s.models) != changes {
		t.Fatalf("one failure after a turn that worked changed the model: %+v", res)
	}
}

func TestOnlyASecondLimitOnTheSameModelSteps(t *testing.T) {
	other := func(class decide.ErrorClass) decide.Observation {
		return decide.Observation{State: decide.Error, ErrorClass: class, TurnModel: largeModel, ErrorTurn: "turn-2"}
	}
	allModels := modelLimit("seven_day", t0.Add(40*time.Hour))
	allModels.TurnModel, allModels.ErrorTurn = largeModel, "turn-2"
	for name, c := range map[string]struct {
		between *decide.Observation
		last    decide.Observation
		steps   bool
	}{
		"two limits":                           {nil, noReset(largeModel, "turn-3"), true},
		"control: overloaded between":          {ptr(other(decide.ErrOverloaded)), noReset(largeModel, "turn-3"), false},
		"control: unknown between":             {ptr(other(decide.ErrUnknown)), noReset(largeModel, "turn-3"), false},
		"control: a turn worked between":       {ptr(worked(largeModel)), noReset(largeModel, "turn-3"), false},
		"control: another model":               {nil, noReset(mediumModel, "turn-3"), false},
		"control: the same turn":               {nil, noReset(largeModel, "turn-1"), false},
		"control: then an unknown error":       {nil, other(decide.ErrUnknown), false},
		"control: then overloaded":             {nil, other(decide.ErrOverloaded), false},
		"control: then a refusal":              {nil, other(decide.ErrRefused), false},
		"control: then a restriction":          {nil, other(decide.ErrRestricted), false},
		"control: then the all-models limit":   {nil, allModels, false},
		"control: a model not in the order":    {nil, noReset("claude-other-one", "turn-3"), false},
		"control: no model reported":           {nil, noReset("", "turn-3"), false},
		"control: a limit not marked no-reset": {nil, other(decide.ErrRateLimit), false},
	} {
		t.Run(name, func(t *testing.T) {
			w, s := noResetWorld(t, true)
			stepTick(t, w, s, t0)
			stepTick(t, w, s, t0.Add(10*time.Minute))
			if c.between != nil {
				s.obs = *c.between
				stepTick(t, w, s, t0.Add(12*time.Minute))
			}
			s.obs = c.last
			res := stepTick(t, w, s, t0.Add(15*time.Minute))
			if (res.ModelStep == "stepped_down") != c.steps || (len(s.models) == 1) != c.steps {
				t.Fatalf("%+v %v", res, s.models)
			}
		})
	}
}

func ptr[T any](v T) *T { return &v }

func TestBBsOwnQuickRetryIsNotTheSecondTry(t *testing.T) {
	w, s := noResetWorld(t, true)
	s.obs.Queued = 1
	stepTick(t, w, s, t0)
	s.obs = noReset(largeModel, "turn-2")
	if res := stepTick(t, w, s, t0.Add(5*time.Minute)); res.ModelStep != "" || len(s.sent) != 0 {
		t.Fatalf("%+v", res)
	}
	if res := stepTick(t, w, s, t0.Add(10*time.Minute)); res.Action != "reprompt" || res.ModelStep != "" {
		t.Fatalf("%+v", res)
	}
	s.obs = noReset(largeModel, "turn-3")
	s.obs.Queued, s.queue = 1, adapter.OwnRetry{Owner: decide.RetryUndelivered, Queued: 1}
	for _, at := range []time.Duration{14 * time.Minute, 15 * time.Minute} {
		if res := stepTick(t, w, s, t0.Add(at)); res.ModelStep != "" || res.Action != "none" || len(s.models) != 0 || s.cancels != 0 {
			t.Fatalf("moved past a message that was never delivered: %+v %v", res, s.order)
		}
	}
	s.queue, s.order = adapter.OwnRetry{Owner: decide.RetryOwn, ID: "qm_example1", Queued: 1}, nil
	if res := stepTick(t, w, s, t0.Add(16*time.Minute)); res.ModelStep != "stepped_down" || strings.Join(s.order, " ") != "read model cancel send" {
		t.Fatalf("%+v %v", res, s.order)
	}
}

func TestTheNextModelAlsoAtALimitStepsFurtherAndKeepsTheFirstModel(t *testing.T) {
	w, s := noResetWorld(t, true)
	stepTick(t, w, s, t0)
	stepTick(t, w, s, t0.Add(10*time.Minute))
	s.obs = noReset(largeModel, "turn-2")
	stepTick(t, w, s, t0.Add(15*time.Minute))
	s.obs = noReset(mediumModel, "turn-3")
	stepTick(t, w, s, t0.Add(16*time.Minute))
	stepTick(t, w, s, t0.Add(27*time.Minute))
	s.obs = noReset(mediumModel, "turn-4")
	at := t0.Add(30 * time.Minute)
	res := stepTick(t, w, s, at)
	rec, _ := state.LoadModelStep(w.dir)
	if res.ModelStep != "stepped_down" || rec == nil || rec.From != largeModel || rec.To != smallModel || !rec.ResetsAt.After(at) {
		t.Fatalf("%+v %+v", res, rec)
	}
}

func TestADamagedModelLimitRecordStartsAgain(t *testing.T) {
	w, s := noResetWorld(t, true)
	if err := os.WriteFile(filepath.Join(w.dir, state.ModelLimitName), []byte(`{"strike":`), 0o600); err != nil {
		t.Fatal(err)
	}
	res := stepTick(t, w, s, t0)
	l, err := state.LoadModelLimit(w.dir)
	if err != nil || l.Strike == nil || !l.Strike.At.Equal(t0) || len(s.models) != 0 || !strings.Contains(strings.Join(res.Warnings, " "), "starts again") {
		t.Fatalf("%+v %v %+v", l, err, res)
	}
}

func TestAWeakerModelIsTriedBeforeAReadyFallback(t *testing.T) {
	order := []string{largeModel, mediumModel, smallModel}
	for name, c := range map[string]struct {
		models []string
		at     string
		setErr error
		steps  bool
	}{
		"step-down on, fallback ready":             {order, largeModel, nil, true},
		"step-down on, last model, fallback ready": {order, smallModel, nil, false},
		"step-down off, fallback ready":            {nil, largeModel, nil, false},
		"the model cannot be changed":              {order, largeModel, errors.New("fictional refusal"), false},
	} {
		t.Run(name, func(t *testing.T) {
			w, p := declinedWorld(t, decide.ErrRateLimit)
			p.obs = noReset(c.at, "turn-1")
			s := &steppingAdapter{retryingAdapter: &retryingAdapter{fakeAdapter: p}, setErr: c.setErr}
			if c.models != nil {
				if err := state.SaveModelStepSetting(w.dir, &state.ModelStepSetting{Models: c.models, SetAt: t0}); err != nil {
					t.Fatal(err)
				}
			}
			o := w.opts(t0)
			other := o.NewAdapter
			o.NewAdapter = func(a config.Agent, dir, target string) (adapter.Adapter, error) {
				if target == state.Primary {
					return s, nil
				}
				return other(a, dir, target)
			}
			res, err := Tick(context.Background(), w.cfg, o)
			if err != nil {
				t.Fatal(err)
			}
			if c.steps {
				if res.ModelStep != "stepped_down" || res.Handoff != nil || len(p.sent) != 1 || strings.Join(s.models, ",") != mediumModel {
					t.Fatalf("%+v %v", res, s.models)
				}
				touched(t, w)
				return
			}
			if res.Handoff == nil || res.Handoff.To != "claude-other" || res.ModelStep == "stepped_down" {
				t.Fatalf("%+v", res)
			}
		})
	}
}

func TestTheMessagesAreBoundedWhenEveryModelIsAtALimit(t *testing.T) {
	for name, c := range map[string]struct{ maxSends, want int }{
		"three models, two re-prompts": {100, 5},
		"a lower send allowance":       {3, 3},
	} {
		t.Run(name, func(t *testing.T) {
			w, s := noResetWorld(t, true)
			w.cfg.Loop.Limits.MaxSends = int64(c.maxSends)
			model := largeModel
			for m := 0; m <= 3*24*60; m += 5 {
				if len(s.models) > 0 {
					model = s.models[len(s.models)-1]
				}
				s.obs = noReset(model, "turn-"+string(rune('a'+len(s.sent))))
				stepTick(t, w, s, t0.Add(time.Duration(m)*time.Minute))
			}
			sends, err := state.LoadSends(w.dir)
			ctl, cerr := control.Load(w.dir)
			if len(s.sent) != c.want || sends != int64(c.want) || len(s.models) > 2 || err != nil || cerr != nil || !ctl.AwaitingUser {
				t.Fatalf("sent %d, counted %d, models %v, control %+v, %v %v", len(s.sent), sends, s.models, ctl, err, cerr)
			}
		})
	}
}

func TestAPersonWhoStepsInDuringANoResetStepLosesNoCount(t *testing.T) {
	for _, at := range []string{"read", "model"} {
		t.Run("claimed after "+at, func(t *testing.T) {
			w, s := noResetWorld(t, true)
			stepTick(t, w, s, t0)
			stepTick(t, w, s, t0.Add(10*time.Minute))
			before, err := state.LoadModelLimit(w.dir)
			if err != nil || before.Strike == nil {
				t.Fatalf("%+v %v", before, err)
			}
			s.obs = noReset(largeModel, "turn-2")
			s.obs.Queued, s.queue, s.order = 1, adapter.OwnRetry{Owner: decide.RetryOwn, ID: "qm_example1", Queued: 1}, nil
			done, sent := false, len(s.sent)
			s.onStep = func(what string) {
				if what == at && !done {
					done = true
					setClaim(t, w.dir, t0.Add(15*time.Minute), t0.Add(time.Hour))
				}
			}
			res := stepTick(t, w, s, t0.Add(15*time.Minute))
			after, err := state.LoadModelLimit(w.dir)
			if err != nil || !reflect.DeepEqual(before, after) || res.ModelStep != "" || s.cancels != 0 || len(s.sent) != sent {
				t.Fatalf("%v %+v, was %+v; %+v %v", err, after, before, res, s.order)
			}
			if rec, err := state.LoadModelStep(w.dir); err != nil || rec != nil || at == "model" && s.models[len(s.models)-1] != largeModel {
				t.Fatalf("%+v %v %v", rec, err, s.models)
			}
			if res := stepTick(t, w, s, t0.Add(70*time.Minute)); res.ModelStep != "stepped_down" || s.cancels != 1 || s.models[len(s.models)-1] != mediumModel {
				t.Fatalf("not stepped down once the claim ended: %+v %v", res, s.order)
			}
		})
	}
}
