package supervise

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

type steppingAdapter struct {
	*retryingAdapter
	models  []string
	setErr  error
	queue   adapter.OwnRetry
	readErr error
	gone    bool
	cancels int
	order   []string
	onStep  func(what string)
}

func (s *steppingAdapter) OwnRetry(context.Context) (adapter.OwnRetry, error) {
	s.did("read")
	return s.queue, s.readErr
}

func (s *steppingAdapter) CancelOwnRetry(_ context.Context, read adapter.OwnRetry) (bool, error) {
	s.cancels++
	s.did("cancel")
	return !s.gone && read == s.queue, nil
}

func (s *steppingAdapter) Send(ctx context.Context, text string, mode adapter.Mode) error {
	s.order = append(s.order, "send")
	return s.retryingAdapter.Send(ctx, text, mode)
}

func (s *steppingAdapter) SetModel(_ context.Context, m, _ string) error {
	s.models = append(s.models, m)
	s.did("model")
	return s.setErr
}

func (s *steppingAdapter) did(what string) {
	s.order = append(s.order, what)
	if s.onStep != nil {
		s.onStep(what)
	}
}

func steppingWorld(t *testing.T, obs decide.Observation) (*world, *steppingAdapter) {
	w := newWorld(t, true, false)
	f := &fakeAdapter{obs: obs}
	s := &steppingAdapter{retryingAdapter: &retryingAdapter{fakeAdapter: f}}
	w.adapters[state.Primary] = f
	return w, s
}

func stepTick(t *testing.T, w *world, s *steppingAdapter, now time.Time) Result {
	t.Helper()
	o := w.opts(now)
	o.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return s, nil }
	res, err := Tick(context.Background(), w.cfg, o)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func modelLimit(key string, reset time.Time) decide.Observation {
	o := limited
	o.ResetsAt = reset
	o.LimitWindow = decide.CleanLimitWindow(key, "", key)
	return o
}

func TestModelStepDownAndBack(t *testing.T) {
	reset := t0.Add(30 * time.Hour)
	w, s := steppingWorld(t, modelLimit("seven_day_opus", reset))
	if err := state.SaveModelStepSetting(w.dir, &state.ModelStepSetting{Models: []string{"claude-opus-example", "claude-sonnet-example"}, SetAt: t0}); err != nil {
		t.Fatal(err)
	}
	res := stepTick(t, w, s, t0)
	if res.ModelStep != "stepped_down" || res.Action != "reprompt" || len(s.models) != 1 || s.models[0] != "claude-sonnet-example" || s.retries != 0 || len(s.sent) != 1 || !strings.Contains(s.sent[0], "[keepgoing:model-step to=claude-sonnet-example from=claude-opus-example") {
		t.Fatalf("%+v models %v retries %d sent %q", res, s.models, s.retries, s.sent)
	}
	rec, err := state.LoadModelStep(w.dir)
	if err != nil || rec == nil || rec.From != "claude-opus-example" || rec.To != "claude-sonnet-example" || !rec.ResetsAt.Equal(reset) {
		t.Fatalf("%+v %v", rec, err)
	}
	s.obs = decide.Observation{State: decide.Active}
	if res := stepTick(t, w, s, t0.Add(time.Hour)); res.ModelStep != "" || len(s.models) != 1 {
		t.Fatalf("%+v %v", res, s.models)
	}
	if res := stepTick(t, w, s, reset.Add(time.Minute)); res.ModelStep != "" || len(s.models) != 1 {
		t.Fatalf("stepped back mid-turn: %+v", res)
	}
	s.obs = decide.Observation{State: decide.Idle, TurnModel: "claude-sonnet-example"}
	if res := stepTick(t, w, s, t0.Add(2*time.Hour)); res.Action != "wake" || len(s.sent) != 2 || strings.Contains(s.sent[1], "[keepgoing:model-step") {
		t.Fatalf("%+v %q", res, s.sent)
	}
	if n, _ := state.LoadModelStepNote(w.dir); n != nil {
		t.Fatal("the line was kept after it was sent")
	}
	if res := stepTick(t, w, s, reset.Add(2*time.Minute)); res.ModelStep != "stepped_back" || len(s.models) != 2 || s.models[1] != "claude-opus-example" {
		t.Fatalf("%+v %v", res, s.models)
	}
	if rec, _ := state.LoadModelStep(w.dir); rec != nil {
		t.Fatalf("record kept: %+v", rec)
	}
}

func TestModelStepOnlyForAModelWindowItCanLeave(t *testing.T) {
	reset := t0.Add(30 * time.Hour)
	order := &state.ModelStepSetting{Models: []string{"claude-opus-example", "claude-sonnet-example"}, SetAt: t0}
	for name, c := range map[string]struct {
		obs     decide.Observation
		setting *state.ModelStepSetting
		dry     bool
		paused  bool
	}{
		"all models":    {modelLimit("seven_day", reset), order, false, false},
		"five hours":    {modelLimit("five_hour", reset), order, false, false},
		"not in order":  {modelLimit("seven_day_haiku", reset), order, false, false},
		"last in order": {modelLimit("seven_day_sonnet", reset), order, false, false},
		"setting off":   {modelLimit("seven_day_opus", reset), nil, false, false},
		"dry run":       {modelLimit("seven_day_opus", reset), order, true, false},
		"paused":        {modelLimit("seven_day_opus", reset), order, false, true},
	} {
		w, s := steppingWorld(t, c.obs)
		if err := state.SaveModelStepSetting(w.dir, c.setting); err != nil {
			t.Fatal(err)
		}
		if c.paused {
			if _, err := control.Update(w.dir, func(f *control.File) { f.Paused = true }); err != nil {
				t.Fatal(err)
			}
		}
		o := w.opts(t0)
		o.DryRun = c.dry
		o.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return s, nil }
		res, err := Tick(context.Background(), w.cfg, o)
		if err != nil {
			t.Fatal(err)
		}
		if res.ModelStep != "" || len(s.models) != 0 || s.retries != 0 {
			t.Fatalf("%s: %+v %v", name, res, s.models)
		}
	}
}

func TestModelStepContinuesWithAMessageAndNotARetryOfTheOldModelsTurn(t *testing.T) {
	reset := t0.Add(30 * time.Hour)
	for name, c := range map[string]struct {
		queue   adapter.OwnRetry
		readErr error
		gone    bool
		order   string
	}{
		"nothing queued":              {adapter.OwnRetry{}, nil, false, "model send"},
		"BB queued its own retry":     {adapter.OwnRetry{Owner: decide.RetryOwn, ID: "qm_example1", Queued: 1}, nil, false, "read model cancel send"},
		"it went away meanwhile":      {adapter.OwnRetry{Owner: decide.RetryOwn, ID: "qm_example1", Queued: 1}, nil, true, "read model cancel send"},
		"only a person's message":     {adapter.OwnRetry{Owner: decide.RetryAbsent, Queued: 1}, nil, false, "read model send"},
		"a person's message too":      {adapter.OwnRetry{Owner: decide.RetryOwn, ID: "qm_example1", Queued: 2}, nil, false, "read"},
		"a message never delivered":   {adapter.OwnRetry{Owner: decide.RetryUndelivered, Queued: 1}, nil, false, "read"},
		"a retry a person scheduled":  {adapter.OwnRetry{Owner: decide.RetryUnproven, Queued: 1}, nil, false, "read"},
		"the queue could not be read": {adapter.OwnRetry{Owner: decide.RetryUnproven, Queued: 1}, errors.New("fictional"), false, "read"},
	} {
		t.Run(name, func(t *testing.T) {
			obs := modelLimit("seven_day_opus", reset)
			obs.Queued = c.queue.Queued
			w, s := steppingWorld(t, obs)
			s.queue, s.readErr, s.gone = c.queue, c.readErr, c.gone
			w.cfg.Loop.Limits.MaxSends = 5
			if err := state.SaveModelStepSetting(w.dir, &state.ModelStepSetting{Models: []string{"claude-opus-example", "claude-sonnet-example"}, SetAt: t0}); err != nil {
				t.Fatal(err)
			}
			res := stepTick(t, w, s, t0)
			sends, err := state.LoadSends(w.dir)
			waits := c.order == "read"
			if got := strings.Join(s.order, " "); got != c.order || s.retries != 0 || err != nil || (sends == 0) != waits || waits != (res.ModelStep == "") || !waits && res.Recovery != string(decide.RecoverByPrompt) {
				t.Fatalf("order %q retries %d sends %d %v %+v", got, s.retries, sends, err, res)
			}
			if rec, err := state.LoadModelStep(w.dir); err != nil || (rec == nil) != waits {
				t.Fatalf("record %+v %v", rec, err)
			}
		})
	}
}

func TestModelStepLeavesTheSessionToAPersonWhoStepsIn(t *testing.T) {
	models := []string{"claude-opus-example", "claude-sonnet-example"}
	controls := func(change func(*control.File)) func(*testing.T, *world) {
		return func(t *testing.T, w *world) {
			if _, err := control.Update(w.dir, change); err != nil {
				t.Fatal(err)
			}
		}
	}
	claimed := func(t *testing.T, w *world) { setClaim(t, w.dir, t0, t0.Add(time.Hour)) }
	paused := controls(func(f *control.File) { f.Paused = true })
	for name, c := range map[string]struct {
		at     string
		step   func(*testing.T, *world)
		setErr bool
		order  string
		kept   bool
	}{
		"claimed before the model changes":   {"read", claimed, false, "read", false},
		"paused before the model changes":    {"read", paused, false, "read", false},
		"claimed before the cancel":          {"model", claimed, false, "read model model", false},
		"paused before the cancel":           {"model", paused, false, "read model model", false},
		"claimed, and it cannot be set back": {"model", claimed, true, "read model model", true},
	} {
		t.Run(name, func(t *testing.T) {
			obs := modelLimit("seven_day_opus", t0.Add(30*time.Hour))
			obs.Queued = 1
			w, s := steppingWorld(t, obs)
			s.queue = adapter.OwnRetry{Owner: decide.RetryOwn, ID: "qm_example1", Queued: 1}
			if err := state.SaveModelStepSetting(w.dir, &state.ModelStepSetting{Models: models, SetAt: t0}); err != nil {
				t.Fatal(err)
			}
			done := false
			s.onStep = func(what string) {
				if what == c.at && !done {
					done = true
					c.step(t, w)
				} else if what == "model" && c.setErr {
					s.setErr = errors.New("fictional")
				}
			}
			res := stepTick(t, w, s, t0)
			sends, err := state.LoadSends(w.dir)
			if got := strings.Join(s.order, " "); got != c.order || s.cancels != 0 || sends != 0 || err != nil {
				t.Fatalf("order %q cancels %d sends %d %v %+v", got, s.cancels, sends, err, res)
			}
			if n := len(s.models); n == 2 && s.models[1] != models[0] {
				t.Fatalf("set back to %v", s.models)
			}
			if rec, err := state.LoadModelStep(w.dir); err != nil || (rec != nil) != c.kept || (res.ModelStep != "") != c.kept {
				t.Fatalf("record %+v %v %q", rec, err, res.ModelStep)
			}
		})
	}
}

func TestModelStepAtALimitThatNamesNoModel(t *testing.T) {
	reset := t0.Add(40 * time.Hour)
	order := []string{"claude-example-large", "claude-sample-medium", "claude-specimen-small"}
	for name, c := range map[string]struct {
		key, limit, turn string
		class            decide.ErrorClass
		steps            []string
		want             string
	}{
		"the reported key":                {"seven_day_overage_included", order[0], order[0], decide.ErrRateLimit, order, order[1]},
		"a key nobody has seen":           {"example_monthly_requests", order[1], order[1], decide.ErrRateLimit, order, order[2]},
		"no key at all":                   {"", order[0], order[0], decide.ErrRateLimit, order, order[1]},
		"the word in the key is no model": {"seven_day_sample", order[0], order[0], decide.ErrRateLimit, order, order[1]},
		"control: all models":             {"seven_day", order[0], order[0], decide.ErrRateLimit, order, ""},
		"control: five hours":             {"five_hour", order[0], order[0], decide.ErrRateLimit, order, ""},
		"control: Codex windows":          {"secondary", order[0], order[0], decide.ErrRateLimit, order, ""},
		"control: last in order":          {"seven_day_overage_included", order[2], order[2], decide.ErrRateLimit, order, ""},
		"control: not in order":           {"seven_day_overage_included", "claude-other-one", "claude-other-one", decide.ErrRateLimit, order, ""},
		"control: no model reported":      {"seven_day_overage_included", "", "", decide.ErrRateLimit, order, ""},
		"control: a later turn moved on":  {"seven_day_overage_included", order[0], order[1], decide.ErrRateLimit, order, ""},
		"control: an unknown error":       {"seven_day_overage_included", order[0], order[0], decide.ErrUnknown, order, ""},
		"control: a refusal":              {"seven_day_overage_included", order[0], order[0], decide.ErrRefused, order, ""},
		"control: a restriction":          {"seven_day_overage_included", order[0], order[0], decide.ErrRestricted, order, ""},
	} {
		t.Run(name, func(t *testing.T) {
			obs := modelLimit(c.key, reset)
			obs.LimitModel, obs.TurnModel, obs.ErrorClass = c.limit, c.turn, c.class
			w, s := steppingWorld(t, obs)
			if err := state.SaveModelStepSetting(w.dir, &state.ModelStepSetting{Models: c.steps, SetAt: t0}); err != nil {
				t.Fatal(err)
			}
			res := stepTick(t, w, s, t0)
			if c.want == "" {
				if res.ModelStep != "" || len(s.models) != 0 {
					t.Fatalf("%+v models %v", res, s.models)
				}
				return
			}
			rec, err := state.LoadModelStep(w.dir)
			if res.ModelStep != "stepped_down" || len(s.models) != 1 || s.models[0] != c.want || err != nil || rec == nil || rec.From != c.turn || rec.Window == "" || !rec.ResetsAt.Equal(reset) {
				t.Fatalf("%+v models %v record %+v %v", res, s.models, rec, err)
			}
		})
	}
}

func TestModelStepBackStandsDownForAPersonsChoice(t *testing.T) {
	reset := t0.Add(30 * time.Hour)
	for name, c := range map[string]struct {
		model string
		off   bool
	}{"another model": {"claude-haiku-example", false}, "step-down off": {"claude-sonnet-example", true}} {
		w, s := steppingWorld(t, decide.Observation{State: decide.Idle, TurnModel: c.model})
		setting := &state.ModelStepSetting{Models: []string{"claude-opus-example", "claude-sonnet-example"}, SetAt: t0}
		if c.off {
			setting = nil
		}
		if err := state.SaveModelStepSetting(w.dir, setting); err != nil {
			t.Fatal(err)
		}
		if err := state.SaveModelStep(w.dir, &state.ModelStep{From: "claude-opus-example", To: "claude-sonnet-example", Window: "seven_day_opus", ResetsAt: reset}); err != nil {
			t.Fatal(err)
		}
		res := stepTick(t, w, s, reset.Add(time.Minute))
		if res.ModelStep != "stood_down" || len(s.models) != 0 || !strings.Contains(strings.Join(res.Warnings, " "), "stays on the model it is on") {
			t.Fatalf("%s: %+v %v", name, res, s.models)
		}
		if rec, _ := state.LoadModelStep(w.dir); rec == nil || !rec.StoodDown {
			t.Fatalf("%s: %+v", name, rec)
		}
	}
}

func TestFailedModelStepIsNotRetriedEachCheck(t *testing.T) {
	reset := t0.Add(30 * time.Hour)
	w, s := steppingWorld(t, modelLimit("seven_day_opus", reset))
	s.setErr = errors.New("model not available")
	w.cfg.Loop.Limits.MaxSends = 5
	if err := state.SaveModelStepSetting(w.dir, &state.ModelStepSetting{Models: []string{"claude-opus-example", "claude-sonnet-example"}, SetAt: t0}); err != nil {
		t.Fatal(err)
	}
	res := stepTick(t, w, s, t0)
	if res.ModelStep != "step_failed" || res.Action == "reprompt" || s.retries != 0 {
		t.Fatalf("%+v retries %d", res, s.retries)
	}
	if sends, _ := state.LoadSends(w.dir); sends != 0 {
		t.Fatalf("a send was spent: %d", sends)
	}
	rec, _ := state.LoadModelStep(w.dir)
	if rec == nil || !rec.Failed {
		t.Fatalf("%+v", rec)
	}
	if res := stepTick(t, w, s, t0.Add(time.Hour)); res.ModelStep != "" || len(s.models) != 1 {
		t.Fatalf("tried again: %+v %v", res, s.models)
	}
}

func TestModelStepOrderHasOneModelPerFamily(t *testing.T) {
	for _, bad := range [][]string{{"claude-opus-5-5", "claude-opus-4"}, {"claude-opus-example"}, {"claude-sonnet-x", "5-5"}} {
		if (state.ModelStepSetting{Models: bad}).Valid() {
			t.Fatalf("accepted %v", bad)
		}
	}
	if !(state.ModelStepSetting{Models: []string{"claude-opus-5-5", "claude-sonnet-5-5", "claude-haiku-5-5"}}).Valid() {
		t.Fatal("refused a good order")
	}
	if state.ModelFamily("claude-opus-5-5") != "opus" || state.ModelFamily("sonnet-4") != "sonnet" {
		t.Fatal("family")
	}
}

func TestModelStepBackComparesFamiliesAndWaitsWhenUnknown(t *testing.T) {
	reset := t0.Add(30 * time.Hour)
	for name, c := range map[string]struct {
		model string
		want  string
		back  bool
	}{
		"family name against a full BB id": {"claude-sonnet-5-5", "stepped_back", true},
		"no model reported":                {"", "step_back_unconfirmed", false},
	} {
		w, s := steppingWorld(t, decide.Observation{State: decide.Idle, TurnModel: c.model})
		if err := state.SaveModelStepSetting(w.dir, &state.ModelStepSetting{Models: []string{"opus", "sonnet"}, SetAt: t0}); err != nil {
			t.Fatal(err)
		}
		if err := state.SaveModelStep(w.dir, &state.ModelStep{From: "opus", To: "sonnet", Window: "seven_day_opus", ResetsAt: reset}); err != nil {
			t.Fatal(err)
		}
		res := stepTick(t, w, s, reset.Add(time.Minute))
		rec, _ := state.LoadModelStep(w.dir)
		if res.ModelStep != c.want || (len(s.models) == 1) != c.back || (rec == nil) != c.back || (rec != nil && rec.StoodDown) {
			t.Fatalf("%s: %+v models %v record %+v", name, res, s.models, rec)
		}
	}
}

func TestModelStepBackStandsDownADayWithoutAModel(t *testing.T) {
	reset := t0.Add(30 * time.Hour)
	w, s := steppingWorld(t, decide.Observation{State: decide.Idle})
	if err := state.SaveModelStepSetting(w.dir, &state.ModelStepSetting{Models: []string{"opus", "sonnet"}, SetAt: t0}); err != nil {
		t.Fatal(err)
	}
	if err := state.SaveModelStep(w.dir, &state.ModelStep{From: "opus", To: "sonnet", Window: "seven_day_opus", ResetsAt: reset}); err != nil {
		t.Fatal(err)
	}
	if res := stepTick(t, w, s, reset.Add(23*time.Hour)); res.ModelStep != "step_back_unconfirmed" {
		t.Fatalf("%+v", res)
	}
	res := stepTick(t, w, s, reset.Add(state.UnconfirmedFor+time.Minute))
	rec, _ := state.LoadModelStep(w.dir)
	if res.ModelStep != "stood_down" || len(s.models) != 0 || rec == nil || !rec.StoodDown || !strings.Contains(rec.StoodDownWhy, "could not confirm") {
		t.Fatalf("%+v %+v", res, rec)
	}
	if res := stepTick(t, w, s, reset.Add(state.UnconfirmedFor+time.Hour)); res.ModelStep != "" {
		t.Fatalf("%+v", res)
	}
}

func TestADamagedModelStepRecordChangesNoModel(t *testing.T) {
	reset := t0.Add(30 * time.Hour)
	setting := state.ModelStepSetting{Models: []string{"claude-opus-example", "claude-sonnet-example"}, SetAt: t0}
	step := state.ModelStep{From: "claude-opus-example", To: "claude-sonnet-example", Window: "seven_day_opus", ResetsAt: t0.Add(-time.Hour), At: t0.Add(-30 * time.Hour)}
	for name, obs := range map[string]decide.Observation{
		"at the limit":    modelLimit("seven_day_opus", reset),
		"after the reset": {State: decide.Idle, TurnModel: "claude-sonnet-example"},
	} {
		for _, file := range []string{state.ModelStepSettingName, state.ModelStepName} {
			for _, damaged := range []string{"", `{"models":["claude`, "not a record"} {
				t.Run(name+"/"+file+"/"+damaged, func(t *testing.T) {
					w, s := steppingWorld(t, obs)
					if err := state.SaveModelStepSetting(w.dir, &setting); err != nil {
						t.Fatal(err)
					}
					if name == "after the reset" {
						if err := state.SaveModelStep(w.dir, &step); err != nil {
							t.Fatal(err)
						}
					}
					path := filepath.Join(w.dir, file)
					if err := os.WriteFile(path, []byte(damaged), 0o600); err != nil {
						t.Fatal(err)
					}
					res := stepTick(t, w, s, t0)
					if len(s.models) != 0 || s.retries != 0 || res.ModelStep != "" || !strings.Contains(strings.Join(res.Warnings, "\n"), file) {
						t.Fatalf("%+v models %v retries %d", res, s.models, s.retries)
					}
					if b, err := os.ReadFile(path); err != nil || string(b) != damaged {
						t.Fatalf("the damaged record changed: %q %v", b, err)
					}
				})
			}
		}
	}
}
