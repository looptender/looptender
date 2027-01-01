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
	"github.com/looptender/looptender/internal/evidence"
	"github.com/looptender/looptender/internal/state"
)

type routeUsageFake struct {
	windows []decide.UsageWindow
	err     error
	off     bool
	reads   int
}

func (u *routeUsageFake) tick(t *testing.T, w *world, now time.Time) Result {
	t.Helper()
	o := w.opts(now)
	o.UsageReadsOff = func(string) bool { return u.off }
	o.RouteUsage = func(context.Context, config.Agent, string) ([]decide.UsageWindow, error) {
		u.reads++
		return u.windows, u.err
	}
	res, err := Tick(context.Background(), w.cfg, o)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func unfamiliarWorld(t *testing.T) (*world, *fakeAdapter) {
	t.Helper()
	w, p := declinedWorld(t, decide.ErrUnknown)
	if err := state.SaveUnfamiliarTry(w.dir, decide.UnfamiliarTry{Target: state.Primary, Error: errorTurnKey("\x00example_new_code"), Since: t0.Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	w.cfg.Loop.Errors.MaxReprompts = 3
	p.obs.ErrorTurn = "thr_example/turn-1"
	p.obs.Unfamiliar = decide.UnfamiliarError{Code: "example_new_code"}
	p.obs.Evidence = evidence.Clean(evidence.Detail{Source: "bb_provider_error", Code: "example_new_code", HTTPStatus: evidence.Number(429)})
	return w, p
}

func openQuestion(t *testing.T, w *world) *control.Question {
	t.Helper()
	c, err := control.Load(w.dir)
	if err != nil {
		t.Fatal(err)
	}
	return c.Question
}

func answers(q *control.Question) string {
	var ids []string
	for _, o := range q.Options {
		ids = append(ids, o.ID)
	}
	return strings.Join(ids, ",")
}

func TestAnUnfamiliarErrorIsAskedAboutAfterOneTry(t *testing.T) {
	w, p := unfamiliarWorld(t)
	u := &routeUsageFake{windows: []decide.UsageWindow{{Name: "seven_day", UsedPercent: 100, ResetsAt: t0.Add(72 * time.Hour)}}}
	if res := u.tick(t, w, t0); res.Action != "reprompt" || len(p.sent) != 1 || u.reads != 0 {
		t.Fatalf("%+v sent=%d reads=%d", res, len(p.sent), u.reads)
	}
	res := u.tick(t, w, t0.Add(time.Hour))
	if res.Action != "await_user" || res.Reason != decide.ErrorPersistedReason || res.Handoff != nil || res.ErrorClass != "unknown" || len(p.sent) != 1 || u.reads != 1 {
		t.Fatalf("%+v sent=%d reads=%d", res, len(p.sent), u.reads)
	}
	touched(t, w)
	q := openQuestion(t, w)
	if q == nil || q.Kind != control.QuestionUnknownError || answers(q) != "as_limit,try_again,leave_held" {
		t.Fatalf("%+v", q)
	}
	for key, want := range map[string]string{"error_code": "example_new_code", "http_status": "429", "usage_window": "seven_day", "usage_percent": "100", "looks_like_a_limit": "true", "route": "primary"} {
		if got := q.Said(key); got != want {
			t.Errorf("%s = %q", key, got)
		}
	}
	last := w.reports[len(w.reports)-1]
	if last.Data["hold"] != "unknown_error" || !strings.Contains(last.Text, "It looks like a limit") || strings.Contains(last.Text, "example_new_code") {
		t.Fatalf("%+v", last)
	}
	if res := u.tick(t, w, t0.Add(3*time.Hour)); res.Action != "none" || len(p.sent) != 1 || u.reads != 1 {
		t.Fatalf("a full reading moved or sent: %+v", res)
	}
	touched(t, w)
}

func TestErrorsWithoutACodeKeepThreeTries(t *testing.T) {
	w, p := unfamiliarWorld(t)
	p.obs.Unfamiliar = decide.UnfamiliarError{}
	u := &routeUsageFake{err: errors.New("timed out reading person@example.com")}
	for i := range 3 {
		if res := u.tick(t, w, t0.Add(time.Duration(i)*time.Hour)); res.Action != "reprompt" {
			t.Fatalf("try %d: %+v", i+1, res)
		}
	}
	if res := u.tick(t, w, t0.Add(4*time.Hour)); res.Action != "await_user" {
		t.Fatalf("%+v", res)
	}
	if q := openQuestion(t, w); q == nil || q.Said("usage_not_read") != "usage_unavailable" || q.Said("looks_like_a_limit") != "" {
		t.Fatalf("%+v", q)
	}
}

func TestTheQuestionOffersALimitOnlyWhenThatCouldHelp(t *testing.T) {
	stay := func(w *world) { w.cfg.Loop.Errors.FailoverOn = nil }
	for name, c := range map[string]struct {
		change func(*world)
		used   float64
		want   string
	}{
		"a fallback":                     {func(*world) {}, 10, "as_limit,try_again,leave_held"},
		"limits do not move this loop":   {stay, 98, "try_again,leave_held"},
		"a full window without failover": {stay, 99, "as_limit,try_again,leave_held"},
	} {
		w, _ := unfamiliarWorld(t)
		c.change(w)
		u := &routeUsageFake{windows: []decide.UsageWindow{{Name: "five_hour", UsedPercent: c.used, ResetsAt: t0.Add(5 * time.Hour)}}}
		u.tick(t, w, t0)
		u.tick(t, w, t0.Add(time.Hour))
		if q := openQuestion(t, w); q == nil || answers(q) != c.want {
			t.Errorf("%s: %+v", name, q)
		}
	}
}

func TestUsageAfterAnErrorIsReadAtMostOnceAnHour(t *testing.T) {
	w, p := unfamiliarWorld(t)
	u := &routeUsageFake{windows: []decide.UsageWindow{{Name: "five_hour", UsedPercent: 20, ResetsAt: t0.Add(48 * time.Hour)}}}
	ask := func(at time.Time) {
		t.Helper()
		f, err := state.Load(w.dir)
		if err != nil {
			t.Fatal(err)
		}
		f.Reprompts = 1
		if err := state.Save(w.dir, f); err != nil {
			t.Fatal(err)
		}
		if err := state.SaveUnfamiliarTry(w.dir, decide.UnfamiliarTry{Target: state.Primary, Error: errorTurnKey("\x00example_new_code"), Since: t0.Add(-time.Hour)}); err != nil {
			t.Fatal(err)
		}
		resume(t, w)
		if res := u.tick(t, w, at); res.Action != "await_user" {
			t.Fatalf("%+v", res)
		}
	}
	ask(t0)
	ask(t0.Add(30 * time.Minute))
	if u.reads != 1 || openQuestion(t, w).Said("usage_percent") != "20" {
		t.Fatalf("reads=%d", u.reads)
	}
	ask(t0.Add(61 * time.Minute))
	if u.reads != 2 {
		t.Fatalf("reads=%d", u.reads)
	}
	p.obs.TurnModel = "claude-example-small"
	ask(t0.Add(62 * time.Minute))
	if u.reads != 3 {
		t.Fatalf("another model's reading was shown: reads=%d", u.reads)
	}
	u.off = true
	ask(t0.Add(3 * time.Hour))
	if u.reads != 3 || openQuestion(t, w).Said("usage_not_read") != "usage_reads_off" {
		t.Fatalf("reads=%d %+v", u.reads, openQuestion(t, w))
	}
}

func answerLimit(t *testing.T, w *world, at time.Time) {
	t.Helper()
	q := openQuestion(t, w)
	if q == nil {
		t.Fatal("no question")
	}
	if err := state.SaveLimitAnswer(w.dir, state.LimitAnswer{Question: q.ID, Target: q.Said("route"), Model: q.Said("model"), Account: q.Said("account_key"), Turn: q.Said("error_turn"), At: at, Error: state.ErrorSaid{Category: q.Said("error_category"), Code: q.Said("error_code"), HTTPStatus: q.Said("http_status"), ExitCode: q.Said("exit_code")}}); err != nil {
		t.Fatal(err)
	}
	resume(t, w)
}

func TestAnAnswerTreatsOneErrorAsALimitOnce(t *testing.T) {
	w, _ := unfamiliarWorld(t)
	u := &routeUsageFake{}
	u.tick(t, w, t0)
	u.tick(t, w, t0.Add(time.Hour))
	answerLimit(t, w, t0.Add(2*time.Hour))
	res := u.tick(t, w, t0.Add(2*time.Hour+time.Minute))
	if res.Action != "handoff" || !res.LimitAnswered || res.Handoff == nil || res.Handoff.To == "" {
		t.Fatalf("%+v", res)
	}
	u.tick(t, w, t0.Add(3*time.Hour))
	if a, err := state.LoadLimitAnswer(w.dir); a != nil || err != nil {
		t.Fatalf("the answer outlived its use: %+v %v", a, err)
	}
}

func TestAnAnswerNeverCoversAnythingElse(t *testing.T) {
	gate := func(set func(*control.File)) func(*world, *fakeAdapter) {
		return func(w *world, _ *fakeAdapter) { _, _ = control.Update(w.dir, set) }
	}
	for name, change := range map[string]func(*world, *fakeAdapter){
		"another account": func(w *world, _ *fakeAdapter) { w.cfg.Loop.Agent.Account = "example-other" },
		"another model":   func(_ *world, p *fakeAdapter) { p.obs.TurnModel = "claude-example-small" },
		"another status with an unreadable code": func(_ *world, p *fakeAdapter) {
			p.obs.Unfamiliar.Code = adapter.CodeNotRead
			p.obs.Evidence = evidence.Clean(evidence.Detail{Source: "bb_provider_error", Code: "example_new_code", HTTPStatus: evidence.Number(400)})
		},
		"another turn":     func(_ *world, p *fakeAdapter) { p.obs.ErrorTurn = "thr_example/turn-2" },
		"another code":     func(_ *world, p *fakeAdapter) { p.obs.Unfamiliar.Code = "disk_full" },
		"another category": func(_ *world, p *fakeAdapter) { p.obs.Unfamiliar.Category = "example-new" },
		"another status": func(_ *world, p *fakeAdapter) {
			p.obs.Evidence = evidence.Clean(evidence.Detail{Source: "bb_provider_error", Code: "example_new_code", HTTPStatus: evidence.Number(400)})
		},
		"a refusal":     func(_ *world, p *fakeAdapter) { p.obs.ErrorClass = decide.ErrRefused },
		"a restriction": func(_ *world, p *fakeAdapter) { p.obs.ErrorClass = decide.ErrRestricted },
		"a pause":       gate(func(f *control.File) { f.Paused = true }),
		"a stop":        gate(func(f *control.File) { f.Stop = true }),
	} {
		t.Run(name, func(t *testing.T) {
			w, p := unfamiliarWorld(t)
			u := &routeUsageFake{}
			u.tick(t, w, t0)
			u.tick(t, w, t0.Add(time.Hour))
			answerLimit(t, w, t0.Add(2*time.Hour))
			change(w, p)
			if res := u.tick(t, w, t0.Add(2*time.Hour+time.Minute)); res.Handoff != nil || res.Action == "handoff" {
				t.Fatalf("%+v", res)
			}
			touched(t, w)
		})
	}
}

func TestAnAnswerStartsNoNewConversation(t *testing.T) {
	c := config.Candidate{ID: "example-new", Agent: config.Agent{Adapter: "bb", BB: &config.BB{NewThread: true}}}
	if got := (&tick{limitAnswered: true, loop: config.Loop{}}).newThreadGate(c, "rate_limit"); got != limitAnswerNoConversation {
		t.Fatalf("%q", got)
	}
}

func TestDamagedUnknownErrorRecordsMoveNothingAndAreKept(t *testing.T) {
	w, _ := unfamiliarWorld(t)
	u := &routeUsageFake{windows: []decide.UsageWindow{{Name: "five_hour", UsedPercent: 100, ResetsAt: t0.Add(48 * time.Hour)}}}
	for _, name := range []string{state.UsageAfterErrorName, state.LimitAnswerName} {
		if err := os.WriteFile(filepath.Join(w.dir, name), []byte("{damaged"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	u.tick(t, w, t0)
	res := u.tick(t, w, t0.Add(time.Hour))
	if q := openQuestion(t, w); res.Action != "await_user" || res.LimitAnswered || u.reads != 0 || q.Said("usage_not_read") != "record_unreadable" || len(res.Warnings) < 2 {
		t.Fatalf("%+v reads=%d", res, u.reads)
	}
	touched(t, w)
	for _, name := range []string{state.UsageAfterErrorName, state.LimitAnswerName} {
		if b, err := os.ReadFile(filepath.Join(w.dir, name)); err != nil || string(b) != "{damaged" {
			t.Errorf("%s was replaced: %q %v", name, b, err)
		}
	}
}

func TestTheOneTryWaitsOutTheSpacingAndIsTheErrorsOwn(t *testing.T) {
	w, p := unfamiliarWorld(t)
	if err := state.DropUnfamiliarTry(w.dir); err != nil {
		t.Fatal(err)
	}
	u := &routeUsageFake{}
	named, code := p.obs, p.obs.Unfamiliar
	p.obs = decide.Observation{State: decide.Error, ErrorClass: decide.ErrNetwork, ErrorTurn: "thr_example/turn-0"}
	w.cfg.Loop.Errors.FailoverOn = nil
	for i := range 3 {
		if res := u.tick(t, w, t0.Add(time.Duration(i)*time.Hour)); res.Action != "reprompt" {
			t.Fatalf("network try %d: %+v", i+1, res)
		}
	}
	p.obs = named
	at := t0.Add(5 * time.Hour)
	if res := u.tick(t, w, at); res.Action != "none" || len(p.sent) != 3 {
		t.Fatalf("sent at once: %+v", res)
	}
	p.obs.Unfamiliar = decide.UnfamiliarError{Code: adapter.CodeNotRead}
	if res := u.tick(t, w, at.Add(9*time.Minute)); res.Action != "none" || len(p.sent) != 3 {
		t.Fatalf("before the spacing: %+v", res)
	}
	p.obs.Unfamiliar = code
	if res := u.tick(t, w, at.Add(10*time.Minute)); res.Action != "reprompt" || len(p.sent) != 4 {
		t.Fatalf("no try of its own: %+v", res)
	}
	if b, err := os.ReadFile(filepath.Join(w.dir, state.UnfamiliarTryName)); err != nil || strings.Contains(string(b), "example_new_code") {
		t.Fatalf("the code was kept: %s %v", b, err)
	}
	if res := u.tick(t, w, at.Add(time.Hour)); res.Action != "await_user" || len(p.sent) != 4 {
		t.Fatalf("%+v", res)
	}
	resume(t, w)
	p.obs = decide.Observation{State: decide.Idle}
	u.tick(t, w, at.Add(2*time.Hour))
	if rec, err := state.LoadUnfamiliarTry(w.dir); rec != nil || err != nil {
		t.Fatalf("the record outlived the episode: %+v %v", rec, err)
	}
}

func TestADamagedTryRecordCountsEveryReprompt(t *testing.T) {
	w, p := unfamiliarWorld(t)
	path := filepath.Join(w.dir, state.UnfamiliarTryName)
	if err := os.WriteFile(path, []byte("{damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	u := &routeUsageFake{}
	if res := u.tick(t, w, t0); res.Action != "reprompt" || len(res.Warnings) == 0 {
		t.Fatalf("%+v", res)
	}
	if res := u.tick(t, w, t0.Add(time.Hour)); res.Action != "await_user" || len(p.sent) != 1 {
		t.Fatalf("%+v", res)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "{damaged" {
		t.Fatalf("%q %v", b, err)
	}
}

func TestAnAnswerWithNothingToGoToWaitsForTheShownReset(t *testing.T) {
	w, p := unfamiliarWorld(t)
	w.cfg.Loop.Errors.FailoverOn = nil
	u := &routeUsageFake{}
	u.tick(t, w, t0)
	u.tick(t, w, t0.Add(time.Hour))
	reset := t0.Add(5 * time.Hour)
	q := openQuestion(t, w)
	a := state.LimitAnswer{Question: q.ID, Target: q.Said("route"), Model: q.Said("model"), Account: q.Said("account_key"), Turn: q.Said("error_turn"), At: t0.Add(2 * time.Hour), ResetsAt: reset, Window: "five_hour", AllModels: true, Error: state.ErrorSaid{Code: "example_new_code", HTTPStatus: "429"}}
	if err := state.SaveLimitAnswer(w.dir, a); err != nil {
		t.Fatal(err)
	}
	resume(t, w)
	f, _ := state.Load(w.dir)
	f.Reprompts, f.LastRepromptAt = 0, time.Time{}
	if err := state.Save(w.dir, f); err != nil {
		t.Fatal(err)
	}
	if err := state.StartUnfamiliarTryOver(w.dir); err != nil {
		t.Fatal(err)
	}
	res := u.tick(t, w, t0.Add(3*time.Hour))
	if res.Action != "none" || !res.LimitAnswered || res.ResetsAt == nil || !res.ResetsAt.Equal(reset) || len(p.sent) != 1 {
		t.Fatalf("%+v", res)
	}
	if latest, others, err := state.LoadUsageLimits(w.dir); latest != nil || len(others) != 0 || err != nil {
		t.Fatalf("a person's answer was recorded as a limit the provider reported: %+v %+v %v", latest, others, err)
	}
	res = u.tick(t, w, reset)
	if res.LimitAnswered || res.Action != "reprompt" || len(p.sent) != 2 {
		t.Fatalf("at the reset: %+v", res)
	}
	if left, err := state.LoadLimitAnswer(w.dir); left != nil || err != nil {
		t.Fatalf("%+v %v", left, err)
	}
}

func TestTheAnswerIsNotOfferedForANewThreadOnly(t *testing.T) {
	w, _ := unfamiliarWorld(t)
	u := &routeUsageFake{}
	w.cfg.FallbackSet.Candidates = []config.Candidate{{ID: "example-new", Agent: config.Agent{Adapter: "bb", BB: &config.BB{NewThread: true}}}}
	u.tick(t, w, t0)
	u.tick(t, w, t0.Add(time.Hour))
	if q := openQuestion(t, w); q == nil || answers(q) != "try_again,leave_held" {
		t.Fatalf("%+v", q)
	}
}

func TestAMeteredRouteIsNotRead(t *testing.T) {
	w, _ := unfamiliarWorld(t)
	u := &routeUsageFake{windows: []decide.UsageWindow{{Name: "five_hour", UsedPercent: 100, ResetsAt: t0.Add(5 * time.Hour)}}}
	x := &tick{ctx: t.Context(), loop: w.cfg.Loop, now: t0, opts: Options{UsageReadsOff: func(string) bool { return false }, RouteUsage: func(context.Context, config.Agent, string) ([]decide.UsageWindow, error) {
		u.reads++
		return u.windows, nil
	}}}
	if _, err := x.routeUsage(nil, config.Agent{Adapter: "claude", Billing: "metered", Claude: &config.Claude{}}, ""); err == nil || err.Error() != "metered_route" || u.reads != 0 {
		t.Fatalf("%v reads=%d", err, u.reads)
	}
}

func TestAnAnswerStepsTheModelDown(t *testing.T) {
	reset := t0.Add(48 * time.Hour)
	for name, c := range map[string]struct {
		answer  bool
		model   string
		window  decide.UsageWindow
		noReset bool
		steps   bool
	}{
		"below 99%":                       {true, largeModel, decide.UsageWindow{Name: "five_hour", AllModels: true, UsedPercent: 40, ResetsAt: reset}, true, true},
		"this model's window is full":     {true, largeModel, decide.UsageWindow{Name: "seven_day_example", UsedPercent: 100, ResetsAt: reset}, false, true},
		"a window for all models is full": {true, largeModel, decide.UsageWindow{Name: "Weekly limit", AllModels: true, UsedPercent: 100, ResetsAt: reset}, false, false},
		"no weaker model":                 {false, smallModel, decide.UsageWindow{Name: "five_hour", AllModels: true, UsedPercent: 40, ResetsAt: reset}, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			w, s := noResetWorld(t, true)
			s.obs = decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown, TurnModel: c.model, ErrorTurn: "turn-1", Unfamiliar: decide.UnfamiliarError{Code: "example_new_code"}}
			tick := func(now time.Time) Result {
				t.Helper()
				o := w.opts(now)
				o.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return s, nil }
				o.UsageReadsOff = func(string) bool { return false }
				o.RouteUsage = func(context.Context, config.Agent, string) ([]decide.UsageWindow, error) {
					return []decide.UsageWindow{c.window}, nil
				}
				res, err := Tick(context.Background(), w.cfg, o)
				if err != nil {
					t.Fatal(err)
				}
				return res
			}
			tick(t0)
			tick(t0.Add(10 * time.Minute))
			if res := tick(t0.Add(time.Hour)); res.Action != "await_user" || len(s.sent)+s.retries != 1 || len(s.models) != 0 {
				t.Fatalf("%+v", res)
			}
			q := openQuestion(t, w)
			if q.Offers(control.AnswerAsLimit) != c.answer {
				t.Fatalf("%+v", q.Options)
			}
			if to := q.Said("step_to"); (to == mediumModel) != c.answer || (q.Said("step_from") == largeModel) != c.answer {
				t.Fatalf("the question names the wrong step: %+v", q.Evidence)
			}
			if !c.answer {
				return
			}
			a := state.LimitAnswer{Question: q.ID, Target: q.Said("route"), Model: q.Said("model"), Account: q.Said("account_key"), Turn: q.Said("error_turn"), At: t0.Add(2 * time.Hour), Error: state.ErrorSaid{Code: "example_new_code"}}
			if !c.noReset {
				a.ResetsAt, a.Window, a.AllModels = reset, q.Said("usage_window"), q.Said("usage_all_models") == "true"
			}
			if err := state.SaveLimitAnswer(w.dir, a); err != nil {
				t.Fatal(err)
			}
			resume(t, w)
			at := t0.Add(2*time.Hour + time.Minute)
			res := tick(at)
			if !c.steps {
				if res.Action != "none" || len(s.models) != 0 || len(s.sent)+s.retries != 1 {
					t.Fatalf("%+v %v", res, s.models)
				}
				return
			}
			if res.ModelStep != "stepped_down" || len(s.models) != 1 || s.models[0] != mediumModel || len(s.sent) != 1 || s.retries != 1 {
				t.Fatalf("%+v %v", res, s.models)
			}
			rec, err := state.LoadModelStep(w.dir)
			if err != nil || rec == nil || rec.NoReset != c.noReset || !c.noReset && !rec.ResetsAt.Equal(reset) {
				t.Fatalf("%+v %v", rec, err)
			}
			tick(at.Add(time.Minute))
			if left, err := state.LoadLimitAnswer(w.dir); left != nil || err != nil {
				t.Fatalf("the answer outlived the step: %+v %v", left, err)
			}
		})
	}
}

func TestTheAnswerEndsWhenAHeadlessRoutesModelOrLoginChanges(t *testing.T) {
	claude := func(model, home string) config.Agent {
		return config.Agent{Adapter: "claude", Provider: "claude-code", Claude: &config.Claude{Model: model, Env: map[string]string{"CLAUDE_CONFIG_DIR": home}}}
	}
	asked := claude("claude-opus-example", "/example/a")
	obs := decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown, Unfamiliar: decide.UnfamiliarError{Code: "example_new_code"}}
	for name, c := range map[string]struct {
		now     config.Agent
		applies bool
	}{
		"the same route": {asked, true},
		"another model":  {claude("claude-haiku-example", "/example/a"), false},
		"another login":  {claude("claude-opus-example", "/example/b"), false},
	} {
		dir := t.TempDir()
		if err := state.SaveLimitAnswer(dir, state.LimitAnswer{Question: "q_example", Target: state.Primary, Model: "claude-opus-example", Account: accountKey(asked), Error: state.ErrorSaid{Code: "example_new_code"}, At: t0}); err != nil {
			t.Fatal(err)
		}
		x := &tick{ctx: t.Context(), loop: config.Loop{StateDir: dir, Agent: c.now}, now: t0.Add(time.Minute), res: &Result{}}
		if got := x.answeredLimit(state.Primary, obs); x.limitAnswered != c.applies || (got.ErrorClass == decide.ErrRateLimit) != c.applies {
			t.Errorf("%s: %+v", name, got)
		}
		if left, err := state.LoadLimitAnswer(dir); err != nil || (left != nil) != c.applies {
			t.Errorf("%s: %+v %v", name, left, err)
		}
	}
}

func TestARouteThatCannotTakeOverIsNoReasonToOfferTheAnswer(t *testing.T) {
	for name, change := range map[string]func(*config.Candidate, config.Agent){
		"disabled":       func(c *config.Candidate, _ config.Agent) { c.Disabled = true },
		"the same limit": func(c *config.Candidate, own config.Agent) { c.Group = own.Group },
	} {
		w, _ := unfamiliarWorld(t)
		w.cfg.Loop.Agent.Group = "example-group"
		for i := range w.cfg.FallbackSet.Candidates {
			change(&w.cfg.FallbackSet.Candidates[i], w.cfg.Loop.Agent)
		}
		u := &routeUsageFake{}
		u.tick(t, w, t0)
		u.tick(t, w, t0.Add(time.Hour))
		if q := openQuestion(t, w); q == nil || answers(q) != "try_again,leave_held" {
			t.Errorf("%s: %+v", name, q)
		}
	}
}
