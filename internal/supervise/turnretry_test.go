package supervise

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/rungraph"
	"github.com/looptender/looptender/internal/state"
)

type retryingAdapter struct {
	*fakeAdapter
	retries     int
	rechecks    int
	answer      func(n int) (adapter.TurnRetry, error)
	stillFailed func() (bool, error)
}

func (r *retryingAdapter) StillFailed(context.Context) (bool, error) {
	r.rechecks++
	if r.stillFailed != nil {
		return r.stillFailed()
	}
	return true, nil
}

func (r *retryingAdapter) RetryFailedTurn(context.Context) (adapter.TurnRetry, error) {
	r.retries++
	if r.answer != nil {
		return r.answer(r.retries)
	}
	return adapter.TurnRetry{Outcome: adapter.TurnRetried, Attempt: r.retries + 1}, nil
}

type retryWorld struct {
	*world
	a *retryingAdapter
}

func newRetryWorld(t *testing.T, class decide.ErrorClass) *retryWorld {
	t.Helper()
	w := newWorld(t, true, false)
	w.cfg.Loop.Report = &config.Report{Events: []string{"all"}}
	f := w.primary(decide.Observation{State: decide.Error, ErrorClass: class})
	return &retryWorld{world: w, a: &retryingAdapter{fakeAdapter: f}}
}

func (w *retryWorld) options(at time.Time) Options {
	opts := w.opts(at)
	opts.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return w.a, nil }
	return opts
}

func (w *retryWorld) tick(t *testing.T, at time.Time) (Result, error) {
	t.Helper()
	return Tick(context.Background(), w.cfg, w.options(at))
}

func (w *retryWorld) mustTick(t *testing.T, at time.Time) Result {
	t.Helper()
	res, err := w.tick(t, at)
	if err != nil {
		t.Fatalf("tick: %v", err)
	}
	return res
}

func savedState(t *testing.T, dir string) state.File {
	t.Helper()
	st, err := state.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestFailedTurnIsRetriedByReferenceNotPromptedAgain(t *testing.T) {
	for _, class := range []decide.ErrorClass{decide.ErrNetwork, decide.ErrOverloaded, decide.ErrUnknown} {
		w := newRetryWorld(t, class)
		var actions []string
		for i := 0; i < 5; i++ {
			res := w.mustTick(t, t0.Add(time.Duration(i)*11*time.Minute))
			actions = append(actions, res.Action+"/"+res.Recovery)
		}
		if got := strings.Join(actions, " "); got != "reprompt/turn_retry reprompt/turn_retry await_user/ none/ none/" {
			t.Fatalf("%s: %s", class, got)
		}
		if w.a.retries != 2 || len(w.a.sent) != 0 {
			t.Fatalf("%s: %d retries, %d prompts sent", class, w.a.retries, len(w.a.sent))
		}
		if got := w.reportTypes(); got != "reprompt,reprompt,await_user" {
			t.Fatalf("%s: reports %s", class, got)
		}
		e := w.reports[0]
		if e.Data["recovery"] != "turn_retry" || e.Data["delivery"] != "retried" || e.Data["attempt"] != 2 || !strings.Contains(e.Text, "retried the failed turn on primary without a new prompt") {
			t.Fatalf("%+v", e)
		}
		st := savedState(t, w.dir)
		if st.LastTurnRetry == nil || st.LastTurnRetry.Outcome != "retried" || st.LastTurnRetry.Target != state.Primary || st.LastTurnRetry.Attempt != 3 || !st.LastTurnRetry.CheckAt.Equal(t0.Add(11*time.Minute)) || st.LastPromptSend != nil {
			t.Fatalf("%+v %+v", st.LastTurnRetry, st.LastPromptSend)
		}
		j, err := incident.Load(w.dir)
		records := checkRecords(j)
		if err != nil || records[0].TurnRetry != "retried" || records[0].Action != "reprompt" || records[2].TurnRetry != "none" || records[2].Action != "await_user" {
			t.Fatalf("%v %+v", err, j.Records)
		}
	}
}

func TestTurnRetryHonoursBackoffAcrossRestarts(t *testing.T) {
	w := newRetryWorld(t, decide.ErrNetwork)
	for minute := 0; minute < 10; minute++ {
		w.mustTick(t, t0.Add(time.Duration(minute)*time.Minute))
	}
	st := savedState(t, w.dir)
	if w.a.retries != 1 || st.Reprompts != 1 || !st.LastRepromptAt.Equal(t0) {
		t.Fatalf("%d retries inside the backoff, state %+v", w.a.retries, st)
	}
	w.mustTick(t, t0.Add(10*time.Minute+time.Second))
	if w.a.retries != 2 || savedState(t, w.dir).Reprompts != 2 {
		t.Fatalf("%d retries", w.a.retries)
	}
}

func TestTurnRetryOutcomes(t *testing.T) {
	refused := errors.New("bb thread retry: refused (thread_host_offline)")
	nothing := adapter.TurnRetry{Outcome: adapter.TurnRetryNothing}
	for name, tc := range map[string]struct {
		answer      adapter.TurnRetry
		err         error
		stillFailed func() (bool, error)
		prompts     int
		counted     int
		tickFails   bool
		recovery    string
		marker      string
		reports     string
	}{
		"queued behind a busy thread":        {adapter.TurnRetry{Outcome: adapter.TurnRetryQueued, Attempt: 2}, nil, nil, 0, 1, false, "turn_retry", "queued", "reprompt"},
		"no failed turn, still in error":     {nothing, nil, nil, 1, 1, false, "prompt", "nothing_to_retry", "reprompt"},
		"no failed turn, no longer in error": {nothing, nil, func() (bool, error) { return false, nil }, 0, 0, false, "turn_retry", "not_in_error", ""},
		"no failed turn, status unreadable":  {nothing, nil, func() (bool, error) { return false, errors.New("bb thread show: exit 1") }, 0, 0, false, "turn_retry", "not_in_error", ""},
		"a retry is already waiting":         {adapter.TurnRetry{Outcome: adapter.TurnRetryAlreadyQueued}, nil, nil, 0, 0, false, "turn_retry", "already_queued", ""},
		"refused":                            {adapter.TurnRetry{}, refused, nil, 0, 1, true, "turn_retry", "refused", "error"},
		"a BB without thread retry":          {adapter.TurnRetry{}, adapter.ErrUnsupported{Op: "turn retry"}, nil, 1, 1, false, "prompt", "unsupported", "reprompt"},
	} {
		w := newRetryWorld(t, decide.ErrNetwork)
		w.cfg.Loop.Limits.MaxSends = 5
		w.a.answer = func(int) (adapter.TurnRetry, error) { return tc.answer, tc.err }
		w.a.stillFailed = tc.stillFailed
		res, err := w.tick(t, t0)
		if (err != nil) != tc.tickFails || res.Action != "reprompt" || res.Recovery != tc.recovery {
			t.Fatalf("%s: %+v %v", name, res, err)
		}
		st := savedState(t, w.dir)
		used, _ := state.LoadSends(w.dir)
		if w.a.retries != 1 || len(w.a.sent) != tc.prompts || st.Reprompts != tc.counted || used != int64(tc.counted) || (tc.counted == 1) != st.LastRepromptAt.Equal(t0) {
			t.Fatalf("%s: retries %d prompts %d reprompts %d sends used %d", name, w.a.retries, len(w.a.sent), st.Reprompts, used)
		}
		if (w.a.rechecks == 1) != (tc.answer.Outcome == adapter.TurnRetryNothing) {
			t.Fatalf("%s: %d status re-reads", name, w.a.rechecks)
		}
		if st.LastTurnRetry == nil || st.LastTurnRetry.Outcome != tc.marker || w.reportTypes() != tc.reports {
			t.Fatalf("%s: %+v reports %q", name, st.LastTurnRetry, w.reportTypes())
		}
		if (st.LastPromptSend != nil) != (tc.prompts == 1) {
			t.Fatalf("%s: prompt record %+v", name, st.LastPromptSend)
		}
		if j, _ := incident.Load(w.dir); j.Records[0].TurnRetry != tc.marker {
			t.Fatalf("%s: incident marker %s", name, j.Records[0].TurnRetry)
		}
		if tc.counted == 1 {
			w.mustTick(t, t0.Add(5*time.Minute))
			if w.a.retries != 1 || len(w.a.sent) != tc.prompts {
				t.Fatalf("%s: repeated inside the backoff", name)
			}
		}
	}
	w := newRetryWorld(t, decide.ErrUnknown)
	w.a.answer = func(int) (adapter.TurnRetry, error) { return adapter.TurnRetry{}, refused }
	var last Result
	for i := 0; i < 4; i++ {
		last, _ = w.tick(t, t0.Add(time.Duration(i)*11*time.Minute))
	}
	ctl, _ := control.Load(w.dir)
	if w.a.retries != 2 || len(w.a.sent) != 0 || !ctl.AwaitingUser || last.Reason != "awaiting user" {
		t.Fatalf("retries %d prompts %d control %+v last %+v", w.a.retries, len(w.a.sent), ctl, last)
	}
}

func TestNoFailedTurnOnARecoveredSessionSendsNothing(t *testing.T) {
	w := newRetryWorld(t, decide.ErrNetwork)
	w.cfg.Loop.Limits.MaxSends = 3
	w.a.answer = func(int) (adapter.TurnRetry, error) { return adapter.TurnRetry{Outcome: adapter.TurnRetryNothing}, nil }
	w.a.stillFailed = func() (bool, error) { return false, nil }
	for i := 0; i < 6; i++ {
		res := w.mustTick(t, t0.Add(time.Duration(i)*time.Minute))
		if res.Action != "reprompt" || !strings.Contains(strings.Join(res.Warnings, ";"), "no longer in error; nothing was sent") {
			t.Fatalf("check %d: %+v", i, res)
		}
	}
	st := savedState(t, w.dir)
	used, _ := state.LoadSends(w.dir)
	ctl, _ := control.Load(w.dir)
	if len(w.a.sent) != 0 || st.Reprompts != 0 || !st.LastRepromptAt.IsZero() || used != 0 || ctl.AwaitingUser || len(w.reports) != 0 {
		t.Fatalf("prompts %d reprompts %d used %d held %t reports %s", len(w.a.sent), st.Reprompts, used, ctl.AwaitingUser, w.reportTypes())
	}
}

func TestTurnRetryIsFollowedByTheChildErrorNotice(t *testing.T) {
	errored := decide.Observation{State: decide.Error, ErrorClass: decide.ErrNetwork, ErroredChildren: []string{"thr_child_one", "thr_child_two"}}

	w := newRetryWorld(t, decide.ErrNetwork)
	w.cfg.Loop.Limits.MaxSends = 5
	w.a.obs = errored
	res := w.mustTick(t, t0)
	used, _ := state.LoadSends(w.dir)
	if res.Action != "reprompt" || res.Recovery != "turn_retry" || w.a.retries != 1 || len(w.a.sent) != 1 || used != 2 {
		t.Fatalf("%+v retries %d sent %d used %d", res, w.a.retries, len(w.a.sent), used)
	}
	notice := w.a.sent[0]
	if !strings.HasPrefix(notice, "[keepgoing:child-errors count=2 running=0]") || strings.Contains(notice, "keep going") || strings.Contains(notice, "thr_child") {
		t.Fatalf("not the notice-only message: %q", notice)
	}
	st := savedState(t, w.dir)
	if len(st.ChildErrorsAnnounced) == 0 || st.ChildErrorNoticeAttempts != 0 || st.Reprompts != 1 {
		t.Fatalf("announced %v attempts %d reprompts %d", st.ChildErrorsAnnounced, st.ChildErrorNoticeAttempts, st.Reprompts)
	}

	w = newRetryWorld(t, decide.ErrNetwork)
	w.a.obs = errored
	w.a.sendErr = errors.New("send failed")
	if res := w.mustTick(t, t0); res.Action != "reprompt" || len(w.a.sent) != 1 {
		t.Fatalf("%+v", res)
	}
	if st = savedState(t, w.dir); len(st.ChildErrorsAnnounced) != 0 || st.ChildErrorNoticeAttempts != 1 {
		t.Fatalf("announced %v attempts %d", st.ChildErrorsAnnounced, st.ChildErrorNoticeAttempts)
	}

	for name, answer := range map[string]func(int) (adapter.TurnRetry, error){
		"refused": func(int) (adapter.TurnRetry, error) { return adapter.TurnRetry{}, errors.New("refused") },
		"already queued": func(int) (adapter.TurnRetry, error) {
			return adapter.TurnRetry{Outcome: adapter.TurnRetryAlreadyQueued}, nil
		},
	} {
		w = newRetryWorld(t, decide.ErrNetwork)
		w.a.obs, w.a.answer = errored, answer
		w.tick(t, t0)
		if len(w.a.sent) != 0 || len(savedState(t, w.dir).ChildErrorsAnnounced) != 0 {
			t.Fatalf("%s: sent %v", name, w.a.sent)
		}
	}
	w = newRetryWorld(t, decide.ErrNetwork)
	w.cfg.Loop.Limits.MaxSends = 1
	w.a.obs = errored
	if res := w.mustTick(t, t0); w.a.retries != 1 || len(w.a.sent) != 0 || !strings.Contains(strings.Join(res.Warnings, ";"), "errored-children notice not sent") {
		t.Fatalf("%+v retries %d sent %d", res, w.a.retries, len(w.a.sent))
	}

	w = newRetryWorld(t, decide.ErrNetwork)
	w.cfg.Loop.Limits.MaxSends = 5
	w.a.obs = errored
	w.mustTick(t, t0)
	if res := w.mustTick(t, t0.Add(11*time.Minute)); res.Action != "reprompt" || w.a.retries != 2 || len(w.a.sent) != 1 || res.ChildErrorNote {
		t.Fatalf("%+v retries %d sent %v", res, w.a.retries, w.a.sent)
	}
	w = newRetryWorld(t, decide.ErrNetwork)
	if res := w.mustTick(t, t0); w.a.retries != 1 || len(w.a.sent) != 0 || res.ChildErrorNote {
		t.Fatalf("%+v sent %v", res, w.a.sent)
	}
}

func TestTurnRetryIsRecordedInTheRunGraph(t *testing.T) {
	w := newRetryWorld(t, decide.ErrNetwork)
	w.mustTick(t, t0)
	g, availability := rungraph.Load(w.dir)
	if len(g.Attempts) != 1 {
		t.Fatalf("%s: %d attempts", availability, len(g.Attempts))
	}
	if a := g.Attempts[0]; a.Action != "reprompt" || a.Mode != "turn_retry" || a.Target != state.Primary || string(a.Outcome) != "adapter_returned" || a.GoalID != "" {
		t.Fatalf("%+v", a)
	}
	w = newRetryWorld(t, decide.ErrNetwork)
	w.a.answer = func(int) (adapter.TurnRetry, error) { return adapter.TurnRetry{}, errors.New("refused") }
	w.tick(t, t0)
	if g, _ = rungraph.Load(w.dir); len(g.Attempts) != 1 || string(g.Attempts[0].Outcome) != "adapter_error" || g.Attempts[0].Mode != "turn_retry" {
		t.Fatalf("%+v", g.Attempts)
	}
}

func TestTurnRetryIsNotUsedWhereItCannotHelp(t *testing.T) {
	w := newRetryWorld(t, decide.ErrRateLimit)
	w.cfg.Loop.Errors.FailoverOn = []string{}
	if res := w.mustTick(t, t0); res.Action != "reprompt" || res.Recovery != "prompt" || w.a.retries != 0 || len(w.a.sent) != 1 {
		t.Fatalf("rate limit: %+v retries %d prompts %d", res, w.a.retries, len(w.a.sent))
	}
	w = newRetryWorld(t, decide.ErrAuth)
	if res := w.mustTick(t, t0); res.Action != "await_user" || w.a.retries != 0 || len(w.a.sent) != 0 {
		t.Fatalf("auth: %+v", res)
	}
	w = newRetryWorld(t, decide.ErrNetwork)
	w.a.obs = decide.Observation{State: decide.Idle}
	if res := w.mustTick(t, t0); res.Action != "wake" || res.Recovery != "" || w.a.retries != 0 || len(w.a.sent) != 1 {
		t.Fatalf("idle: %+v", res)
	}
	plain := newWorld(t, true, false)
	p := plain.primary(decide.Observation{State: decide.Error, ErrorClass: decide.ErrNetwork})
	if res := runTick(t, plain, t0); res.Action != "reprompt" || res.Recovery != "prompt" || len(p.sent) != 1 {
		t.Fatalf("plain adapter: %+v", res)
	}
	if st := savedState(t, plain.dir); st.LastTurnRetry != nil {
		t.Fatalf("%+v", st.LastTurnRetry)
	}
}

func TestStopHoldsDryRunAndSendLimitWinOverTurnRetry(t *testing.T) {
	for _, hold := range []string{"paused", "disabled", "awaiting user", "completed"} {
		w := newRetryWorld(t, decide.ErrNetwork)
		if _, err := control.Update(w.dir, func(f *control.File) {
			switch hold {
			case "paused":
				f.Paused = true
			case "disabled":
				f.Enabled = false
			case "awaiting user":
				f.AwaitingUser = true
			default:
				f.Completed = true
			}
		}); err != nil {
			t.Fatal(err)
		}
		if res := w.mustTick(t, t0); res.Reason != hold || w.a.retries != 0 || len(w.a.sent) != 0 || savedState(t, w.dir).LastTurnRetry != nil {
			t.Fatalf("%s: %+v retries %d", hold, res, w.a.retries)
		}
	}
	w := newRetryWorld(t, decide.ErrNetwork)
	if _, err := control.Update(w.dir, func(f *control.File) { f.Stop = true }); err != nil {
		t.Fatal(err)
	}
	if res := w.mustTick(t, t0); w.a.retries != 0 || len(w.a.sent) != 0 || !strings.HasPrefix(res.Reason, "stop") {
		t.Fatalf("stop: %+v retries %d", res, w.a.retries)
	}
	w = newRetryWorld(t, decide.ErrNetwork)
	opts := w.options(t0)
	opts.DryRun = true
	res, err := Tick(context.Background(), w.cfg, opts)
	if err != nil || res.Action != "reprompt" || res.Recovery != "turn_retry" || w.a.retries != 0 || len(w.a.sent) != 0 || savedState(t, w.dir).Reprompts != 0 {
		t.Fatalf("dry run: %+v %v", res, err)
	}
	w = newRetryWorld(t, decide.ErrNetwork)
	w.cfg.Loop.Limits.MaxSends = 1
	if err := spendSends(w.dir, 1); err != nil {
		t.Fatal(err)
	}
	if res := w.mustTick(t, t0); res.Action != "await_user" || w.a.retries != 0 || len(w.a.sent) != 0 {
		t.Fatalf("send limit: %+v retries %d", res, w.a.retries)
	}
}

func TestTurnRetryAfterAnOutageOfAnyLength(t *testing.T) {
	for _, gap := range []time.Duration{20 * time.Minute, 4 * time.Hour, 72 * time.Hour, 21 * 24 * time.Hour} {
		for name, tc := range map[string]struct {
			answer  adapter.TurnRetry
			prompts int
			marker  string
		}{
			"still retryable":                 {adapter.TurnRetry{Outcome: adapter.TurnRetried, Attempt: 2}, 0, "retried"},
			"queued":                          {adapter.TurnRetry{Outcome: adapter.TurnRetryQueued, Attempt: 2}, 0, "queued"},
			"the provider has no failed turn": {adapter.TurnRetry{Outcome: adapter.TurnRetryNothing}, 1, "nothing_to_retry"},
		} {
			label := fmt.Sprintf("%s after %s", name, gap)
			w := newRetryWorld(t, decide.ErrUnknown)
			w.cfg.Loop.Limits.MaxSends = 10
			w.a.obs = decide.Observation{State: decide.Active}
			w.mustTick(t, t0)
			w.a.obs = decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown}
			w.a.answer = func(int) (adapter.TurnRetry, error) { return tc.answer, nil }
			back := t0.Add(gap)
			res := w.mustTick(t, back)
			st := savedState(t, w.dir)
			ctl, _ := control.Load(w.dir)
			used, _ := state.LoadSends(w.dir)
			if res.Action != "reprompt" || w.a.retries != 1 || len(w.a.sent) != tc.prompts || st.Reprompts != 1 || used != 1 || ctl.AwaitingUser || st.LastTurnRetry.Outcome != tc.marker || !st.LastTurnRetry.CheckAt.Equal(back) {
				t.Fatalf("%s: %+v retries %d prompts %d reprompts %d used %d held %t", label, res, w.a.retries, len(w.a.sent), st.Reprompts, used, ctl.AwaitingUser)
			}
			w.mustTick(t, back.Add(time.Minute))
			if w.a.retries != 1 || len(w.a.sent) != tc.prompts {
				t.Fatalf("%s: a second action followed", label)
			}
			w.a.obs = decide.Observation{State: decide.Active}
			w.mustTick(t, back.Add(2*time.Minute))
			if w.a.retries != 1 || len(w.a.sent) != tc.prompts {
				t.Fatalf("%s: acted on a running turn", label)
			}
			w.a.obs = decide.Observation{State: decide.Idle}
			w.mustTick(t, back.Add(3*time.Minute))
			if st = savedState(t, w.dir); st.Reprompts != 0 {
				t.Fatalf("%s: reprompts %d after recovery", label, st.Reprompts)
			}
		}
	}
}

func TestRepeatedAlreadyQueuedWithNothingQueuedFallsBackToTheErrorRules(t *testing.T) {
	w := newRetryWorld(t, decide.ErrUnknown)
	w.cfg.Loop.Limits.MaxSends = 10
	w.a.answer = func(int) (adapter.TurnRetry, error) {
		return adapter.TurnRetry{Outcome: adapter.TurnRetryAlreadyQueued}, nil
	}
	var got []string
	for i := 0; i < 14; i++ {
		res := w.mustTick(t, t0.Add(time.Duration(i)*11*time.Minute))
		st := savedState(t, w.dir)
		marker := ""
		if res.Action == "reprompt" {
			marker = st.LastTurnRetry.Outcome
		}
		got = append(got, fmt.Sprintf("%s/%s/%d", res.Action, marker, st.Reprompts))
	}
	want := "reprompt/already_queued/0 reprompt/already_queued/0 reprompt/already_queued/0 reprompt/queue_unconfirmed/1 " +
		"reprompt/already_queued/1 reprompt/already_queued/1 reprompt/already_queued/1 reprompt/queue_unconfirmed/2 " +
		"await_user//2 none//2 none//2 none//2 none//2 none//2"
	if strings.Join(got, " ") != want {
		t.Fatalf("\n got %s\nwant %s", strings.Join(got, " "), want)
	}
	used, _ := state.LoadSends(w.dir)
	if w.a.retries != 8 || len(w.a.sent) != 2 || used != 2 {
		t.Fatalf("retries %d prompts %d sends used %d", w.a.retries, len(w.a.sent), used)
	}
	j, _ := incident.Load(w.dir)
	seen := false
	for _, r := range j.Records {
		seen = seen || r.TurnRetry == "queue_unconfirmed"
	}
	if !seen {
		t.Fatal("the fallback is not in the incident history")
	}

	w = newRetryWorld(t, decide.ErrUnknown)
	answers := []adapter.TurnRetryOutcome{adapter.TurnRetryAlreadyQueued, adapter.TurnRetryAlreadyQueued, adapter.TurnRetryAlreadyQueued, adapter.TurnRetryQueued}
	w.a.answer = func(n int) (adapter.TurnRetry, error) {
		if n <= len(answers) {
			return adapter.TurnRetry{Outcome: answers[n-1]}, nil
		}
		return adapter.TurnRetry{Outcome: adapter.TurnRetryAlreadyQueued}, nil
	}
	for i := 0; i < 4; i++ {
		w.mustTick(t, t0.Add(time.Duration(i)*time.Minute))
	}
	if st := savedState(t, w.dir); st.TurnRetryNoOps != 0 || st.Reprompts != 1 || len(w.a.sent) != 0 {
		t.Fatalf("%+v prompts %d", st.TurnRetryNoOps, len(w.a.sent))
	}
	if st := (state.File{}); st.TurnRetryNoOps != 0 {
		t.Fatal(st.TurnRetryNoOps)
	}
}

func TestDeclinedRetryNoticeIsReportedAndRecovered(t *testing.T) {
	w := newRetryWorld(t, decide.ErrUnknown)
	w.a.obs = decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown, RetryExpired: true, RetryDeclined: true, RetryKnown: true}
	res := w.mustTick(t, t0)
	if res.RetrySignal != "declined" || res.Action != "reprompt" || res.Recovery != "turn_retry" || w.a.retries != 1 || len(w.a.sent) != 0 {
		t.Fatalf("%+v", res)
	}
	st := savedState(t, w.dir)
	j, err := incident.Load(w.dir)
	if err != nil || st.LastCheck.RetrySignal != "declined" || j.Records[0].Observation.Retry != "declined" {
		t.Fatalf("%+v %v", st.LastCheck, err)
	}
	w = newRetryWorld(t, decide.ErrUnknown)
	w.a.obs = decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown, RetryExpired: true, RetryKnown: true}
	if res = w.mustTick(t, t0); res.RetrySignal != "expired" {
		t.Fatalf("%+v", res)
	}
	if j, _ = incident.Load(w.dir); j.Records[0].Observation.Retry != "expired" {
		t.Fatal(j.Records[0].Observation.Retry)
	}
	w = newRetryWorld(t, decide.ErrUnknown)
	w.a.obs = decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown, Retrying: true, RetryKnown: true}
	if res = w.mustTick(t, t0); res.Action != "none" || res.RetrySignal != "" || w.a.retries != 0 {
		t.Fatalf("%+v", res)
	}
}

func TestAlreadyQueuedCountIsBrokenByAnyOtherCheck(t *testing.T) {
	queued := func(int) (adapter.TurnRetry, error) {
		return adapter.TurnRetry{Outcome: adapter.TurnRetryAlreadyQueued}, nil
	}
	errored := decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown}
	for name, between := range map[string]func(w *retryWorld){
		"the retry shows in the queue count": func(w *retryWorld) {
			w.a.obs = decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown, Queued: 1}
		},
		"the retried turn is running":  func(w *retryWorld) { w.a.obs = decide.Observation{State: decide.Active} },
		"the status could not be read": func(w *retryWorld) { w.a.obsErr = errors.New("bb thread show: exit 1") },
		"the loop was paused": func(w *retryWorld) {
			if _, err := control.Update(w.dir, func(f *control.File) { f.Paused = true }); err != nil {
				t.Fatal(err)
			}
		},
	} {
		w := newRetryWorld(t, decide.ErrUnknown)
		w.a.answer = queued
		minute := 0
		for i := 0; i < 8; i++ {
			w.a.obs, w.a.obsErr = errored, nil
			if _, err := control.Update(w.dir, func(f *control.File) { f.Paused = false }); err != nil {
				t.Fatal(err)
			}
			w.mustTick(t, t0.Add(time.Duration(minute)*time.Minute))
			minute++
			if st := savedState(t, w.dir); st.TurnRetryNoOps != 1 || st.LastTurnRetry.Outcome != "already_queued" {
				t.Fatalf("%s, round %d: count %d outcome %s", name, i, st.TurnRetryNoOps, st.LastTurnRetry.Outcome)
			}
			between(w)
			w.tick(t, t0.Add(time.Duration(minute)*time.Minute))
			minute++
			if st := savedState(t, w.dir); st.TurnRetryNoOps != 0 {
				t.Fatalf("%s, round %d: count %d after another check", name, i, st.TurnRetryNoOps)
			}
		}
		if st := savedState(t, w.dir); len(w.a.sent) != 0 || st.Reprompts != 0 || w.a.retries != 8 {
			t.Fatalf("%s: prompts %d reprompts %d retries %d", name, len(w.a.sent), st.Reprompts, w.a.retries)
		}
	}
	w := newRetryWorld(t, decide.ErrUnknown)
	w.a.answer = queued
	w.mustTick(t, t0)
	opts := w.options(t0.Add(time.Minute))
	opts.DryRun = true
	if _, err := Tick(context.Background(), w.cfg, opts); err != nil {
		t.Fatal(err)
	}
	if st := savedState(t, w.dir); st.TurnRetryNoOps != 1 {
		t.Fatalf("count %d after a dry run", st.TurnRetryNoOps)
	}
}

func TestQueueUnconfirmedFallbackRereadsTheStatus(t *testing.T) {
	for name, still := range map[string]func() (bool, error){
		"a retry is queued after all, or the thread recovered": func() (bool, error) { return false, nil },
		"the status cannot be read":                            func() (bool, error) { return false, errors.New("bb thread show: exit 1") },
	} {
		w := newRetryWorld(t, decide.ErrUnknown)
		w.cfg.Loop.Limits.MaxSends = 5
		w.a.answer = func(int) (adapter.TurnRetry, error) {
			return adapter.TurnRetry{Outcome: adapter.TurnRetryAlreadyQueued}, nil
		}
		w.a.stillFailed = still
		for i := 0; i < 7; i++ {
			w.mustTick(t, t0.Add(time.Duration(i)*time.Minute))
		}
		st := savedState(t, w.dir)
		used, _ := state.LoadSends(w.dir)
		if len(w.a.sent) != 0 || st.Reprompts != 0 || used != 0 || st.LastTurnRetry.Outcome != "already_queued" || w.a.rechecks != 4 {
			t.Fatalf("%s: prompts %d reprompts %d used %d outcome %s re-reads %d", name, len(w.a.sent), st.Reprompts, used, st.LastTurnRetry.Outcome, w.a.rechecks)
		}
	}
	w := newRetryWorld(t, decide.ErrUnknown)
	w.a.answer = func(int) (adapter.TurnRetry, error) {
		return adapter.TurnRetry{Outcome: adapter.TurnRetryAlreadyQueued}, nil
	}
	for i := 0; i < 4; i++ {
		w.mustTick(t, t0.Add(time.Duration(i)*time.Minute))
	}
	if st := savedState(t, w.dir); len(w.a.sent) != 1 || st.Reprompts != 1 || w.a.rechecks != 1 || st.LastTurnRetry.Outcome != "queue_unconfirmed" || st.TurnRetryNoOps != 0 {
		t.Fatalf("prompts %d reprompts %d re-reads %d outcome %s count %d", len(w.a.sent), st.Reprompts, w.a.rechecks, st.LastTurnRetry.Outcome, st.TurnRetryNoOps)
	}
}

func TestTurnRetryWaitsForTheNetwork(t *testing.T) {
	for name, obs := range map[string]decide.Observation{
		"the notice aged out":   {State: decide.Error, ErrorClass: decide.ErrUnknown, RetryExpired: true, RetryKnown: true},
		"BB declined the retry": {State: decide.Error, ErrorClass: decide.ErrUnknown, RetryExpired: true, RetryDeclined: true, RetryKnown: true},
		"a plain network error": {State: decide.Error, ErrorClass: decide.ErrNetwork},
	} {
		for _, gap := range []time.Duration{20 * time.Minute, 4 * time.Hour, 72 * time.Hour, 21 * 24 * time.Hour} {
			w := newRetryWorld(t, decide.ErrUnknown)
			w.cfg.Loop.Limits.MaxSends = 5
			w.a.obs = obs
			online := false
			tick := func(at time.Time) Result {
				t.Helper()
				opts := w.options(at)
				opts.Online = func(context.Context) bool { return online }
				res, err := Tick(context.Background(), w.cfg, opts)
				if err != nil {
					t.Fatalf("%s after %s: %v", name, gap, err)
				}
				return res
			}
			for i := 0; i < 6; i++ {
				res := tick(t0.Add(gap * time.Duration(i) / 6))
				if res.Action != "none" || res.Reason != decide.NetworkDownReason {
					t.Fatalf("%s after %s, check %d: %+v", name, gap, i, res)
				}
			}
			st := savedState(t, w.dir)
			used, _ := state.LoadSends(w.dir)
			ctl, _ := control.Load(w.dir)
			if w.a.retries != 0 || len(w.a.sent) != 0 || st.Reprompts != 0 || used != 0 || ctl.AwaitingUser || st.LastTurnRetry != nil {
				t.Fatalf("%s after %s: spent while offline: retries %d prompts %d reprompts %d used %d held %t", name, gap, w.a.retries, len(w.a.sent), st.Reprompts, used, ctl.AwaitingUser)
			}
			online = true
			res := tick(t0.Add(gap))
			st = savedState(t, w.dir)
			if res.Action != "reprompt" || res.Recovery != "turn_retry" || w.a.retries != 1 || len(w.a.sent) != 0 || st.Reprompts != 1 || st.LastTurnRetry.Outcome != "retried" {
				t.Fatalf("%s after %s: first check online: %+v retries %d", name, gap, res, w.a.retries)
			}
		}
	}
}
