package supervise

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	w, _ := unfamiliarWorld(t)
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
	u.off = true
	ask(t0.Add(3 * time.Hour))
	if u.reads != 2 || openQuestion(t, w).Said("usage_not_read") != "usage_reads_off" {
		t.Fatalf("reads=%d %+v", u.reads, openQuestion(t, w))
	}
}

func answerLimit(t *testing.T, w *world, at time.Time) {
	t.Helper()
	q := openQuestion(t, w)
	if q == nil {
		t.Fatal("no question")
	}
	if err := state.SaveLimitAnswer(w.dir, state.LimitAnswer{Question: q.ID, Target: q.Said("route"), Turn: q.Said("error_turn"), At: at}); err != nil {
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
		"another turn":  func(_ *world, p *fakeAdapter) { p.obs.ErrorTurn = "thr_example/turn-2" },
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
