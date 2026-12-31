//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
)

type asLimitWorld struct {
	studioWorld
	reader        *dockReader
	held          registry.Entry
	person, agent string
}

func newAsLimitWorld(t *testing.T) *asLimitWorld {
	t.Helper()
	w, d := newStudioWorld(t, "")
	asPerson(t)
	f, err := registry.Load(d.directory)
	if err != nil {
		t.Fatal(err)
	}
	x := &asLimitWorld{studioWorld: w, reader: d, agent: w.session}
	for _, e := range f.Entries {
		if e.Loop == "search-indexer" {
			x.held = e
		}
	}
	if x.held.ID == "" {
		t.Fatal("fixture loop missing")
	}
	setControl(t, x.held.StateDir, func(c *control.File) {
		c.Paused, c.Stop, c.Completed, c.AwaitingOrigin = false, false, false, nil
	})
	if x.person, err = w.h.state.newSessionFor(true); err != nil {
		t.Fatal(err)
	}
	return x
}

func (x *asLimitWorld) send(t *testing.T, session, step, form, body string) (int, panelChangeReply) {
	t.Helper()
	x.session = session
	if form == "" {
		rec := x.request(http.MethodGet, studioAPIPrefix, "", nil)
		var info studioInfo
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &info) != nil {
			t.Fatalf("info: %d %s", rec.Code, rec.Body)
		}
		form = info.Form
	}
	rec := x.request(http.MethodPost, studioLoopsPrefix+dockKey(x.held.ID)+"/"+step, body, func(r *http.Request) { r.Header.Set(panelFormHeader, form) })
	var reply panelChangeReply
	_ = json.Unmarshal(rec.Body.Bytes(), &reply)
	return rec.Code, reply
}

func asLimitBody(question string) string { return `{"action":"resume","asLimit":"` + question + `"}` }

func (x *asLimitWorld) unanswered(t *testing.T, name string) {
	t.Helper()
	if a, err := state.LoadLimitAnswer(x.held.StateDir); a != nil || err != nil || !loadControl(t, x.held.StateDir).AwaitingUser {
		t.Fatalf("%s: the loop was answered: %+v %v", name, a, err)
	}
}

func TestStudioTreatsAnErrorAsALimit(t *testing.T) {
	x := newAsLimitWorld(t)
	q := askUnknownError(t, x.held.StateDir, "").Question
	code, reply := x.send(t, x.person, "prepare", "", asLimitBody(q.ID))
	if code != 200 || reply.Preview == nil {
		t.Fatalf("prepare: %d %+v", code, reply.Result)
	}
	said, _ := json.Marshal(reply.Preview)
	for _, want := range []string{"as a limit?", "counts as a usage limit once, for this error only", "creates no new BB thread", "The next check"} {
		if !strings.Contains(string(said), want) {
			t.Errorf("the review lacks %q: %s", want, said)
		}
	}
	x.unanswered(t, "a review")
	code, reply = x.send(t, x.person, "confirm", reply.Preview.Form, `{"action":"resume"}`)
	if code != 200 || reply.Result == nil || reply.Result.Outcome != "done" || !strings.Contains(reply.Result.Text, "as a usage limit, once") {
		t.Fatalf("confirm: %d %+v", code, reply.Result)
	}
	a, err := state.LoadLimitAnswer(x.held.StateDir)
	if err != nil || a == nil || a.Question != q.ID || a.Target != "primary" || a.Error.Code != "example_new_code" {
		t.Fatalf("%+v %v", a, err)
	}
	if c := loadControl(t, x.held.StateDir); c.AwaitingUser || c.Question != nil {
		t.Fatalf("%+v", c)
	}
}

func TestStudioRefusesAnAnswerToAnotherQuestion(t *testing.T) {
	x := newAsLimitWorld(t)
	dir := x.held.StateDir
	first := askUnknownError(t, dir, "").Question.ID
	_, reply := x.send(t, x.person, "prepare", "", asLimitBody(first))
	if reply.Preview == nil {
		t.Fatalf("%+v", reply.Result)
	}
	second := askUnknownError(t, dir, "").Question.ID
	_, done := x.send(t, x.person, "confirm", reply.Preview.Form, `{"action":"resume"}`)
	if done.Result == nil || done.Result.Outcome != "refused" || done.Result.Code != "question_changed" || !done.Result.Retry {
		t.Fatalf("%+v", done.Result)
	}
	x.unanswered(t, "another question at confirm")
	if _, reply := x.send(t, x.person, "prepare", "", asLimitBody(first)); reply.Preview != nil || reply.Result.Code != "question_changed" {
		t.Fatalf("%+v", reply.Result)
	}
	_, reply = x.send(t, x.person, "prepare", "", asLimitBody(second))
	if reply.Preview == nil {
		t.Fatalf("%+v", reply.Result)
	}
	setControl(t, dir, func(c *control.File) { c.Question = nil })
	if _, done := x.send(t, x.person, "confirm", reply.Preview.Form, `{"action":"resume"}`); done.Result == nil || done.Result.Code != "question_changed" {
		t.Fatalf("a closed question: %+v", done.Result)
	}
	x.unanswered(t, "a closed question")
	without := askUnknownError(t, dir, "as_limit").Question.ID
	if _, reply := x.send(t, x.person, "prepare", "", asLimitBody(without)); reply.Preview != nil || reply.Result.Code != "as_limit_not_offered" {
		t.Fatalf("a question that does not offer it: %+v", reply.Result)
	}
	x.unanswered(t, "a question that does not offer it")
}

func TestStudioAsLimitIsForAPersonsLocalSession(t *testing.T) {
	x := newAsLimitWorld(t)
	q := askUnknownError(t, x.held.StateDir, "").Question.ID
	if code, _ := x.send(t, x.agent, "prepare", "", asLimitBody(q)); code != http.StatusForbidden {
		t.Fatalf("a session no person opened: %d", code)
	}
	x.h.changes.caller = "thr_example_other"
	if code, _ := x.send(t, x.person, "prepare", "", asLimitBody(q)); code != http.StatusForbidden {
		t.Fatalf("Studio started from a BB thread: %d", code)
	}
	x.h.changes.caller = ""
	for name, body := range map[string]string{"another action": `{"action":"pause","asLimit":"` + q + `"}`, "not a question": asLimitBody("yes"), "not text": `{"action":"resume","asLimit":true}`} {
		if code, _ := x.send(t, x.person, "prepare", "", body); code != http.StatusBadRequest {
			t.Errorf("%s: %d", name, code)
		}
	}
	if code, _ := x.send(t, x.person, "confirm", "example", asLimitBody(q)); code != http.StatusBadRequest {
		t.Errorf("at confirm: %d", code)
	}
	for _, origin := range []string{remoteOrigin, "telegram", ""} {
		r, code := clientResumeAnswering(context.Background(), x.reader.directory, x.held.ID, "prepare-resume", "", false, "", origin, "", time.Now, nil, false, q)
		if code == exitOK || r.Ticket != "" {
			t.Errorf("origin %q: %+v", origin, r)
		}
	}
	x.unanswered(t, "refusals")
}

func TestARemoteSessionCannotTreatAnErrorAsALimit(t *testing.T) {
	h := newRemoteHarness(t)
	h.pairAndSignIn()
	w := h.do(http.MethodPost, "/api/loops/example-loop/prepare", map[string]string{"action": "resume", "asLimit": "q_00112233445566778899aabbccddeeff"}, nil)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestStudioServesTheOpenQuestion(t *testing.T) {
	x := newAsLimitWorld(t)
	q := askUnknownError(t, x.held.StateDir, "").Question
	row := func(identifiers bool) *studioUnknownError {
		t.Helper()
		x.reader.forget()
		for _, l := range buildStudioSnapshot(x.reader.read(context.Background(), identifiers), "v0").Loops {
			if l.Key == dockKey(x.held.ID) {
				return l.UnknownError
			}
		}
		return nil
	}
	masked, full := row(false), row(true)
	if masked == nil || masked.Question != q.ID || masked.Route != "" || masked.UsageWindow != "" || masked.RouteText == "" || !strings.HasPrefix(masked.UsageText, "100% used in the weekly window") || !masked.LooksLikeALimit || len(masked.Answers) != 3 {
		t.Fatalf("%+v", masked)
	}
	if full == nil || full.Route != "primary" || full.UsageWindow != "seven_day" {
		t.Fatalf("%+v", full)
	}
	if body, _ := json.Marshal(masked); strings.Contains(string(body), `"route"`) || strings.Contains(string(body), "seven_day") {
		t.Fatalf("%s", body)
	}
	setControl(t, x.held.StateDir, func(c *control.File) { c.AwaitingUser = false })
	if got := row(true); got != nil {
		t.Fatalf("served while the loop does not wait: %+v", got)
	}
}

func TestTheReviewSaysWhatHappensNow(t *testing.T) {
	now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	reset := now.Add(48 * time.Hour).Format(time.RFC3339)
	codex := decide.LimitRoute{ID: "codex-b", Provider: "codex", Model: "gpt-example"}
	thread := decide.LimitRoute{ID: "claude-a", Provider: "claude-code", Model: "claude-opus-example", NewThread: true}
	base := decide.LimitFacts{Control: decide.Control{Enabled: true, AwaitingUser: true}, List: "own", FailoverOn: []string{"rate_limit"}, WaitIfResetWithin: 30 * time.Minute}
	with := func(edit func(*decide.LimitFacts)) *atLimitFacts {
		f := base
		edit(&f)
		return &atLimitFacts{facts: f}
	}
	ready := func(f *decide.LimitFacts) {
		f.Routes, f.Healthy, f.Meets = []decide.LimitRoute{codex}, []string{"codex-b"}, true
	}
	limit := map[string]string{"route": "primary", "looks_like_a_limit": "true", "usage_resets_at": reset}
	step := map[string]string{"route": "primary", "step_from": "claude-opus-example", "step_to": "claude-sonnet-example"}
	for name, c := range map[string]struct {
		said   map[string]string
		at     *atLimitFacts
		models []string
		want   string
	}{
		"steps down":           {step, with(ready), []string{"claude-opus-example", "claude-sonnet-example"}, "steps down from claude-opus-example to claude-sonnet-example, on the same account."},
		"the order changed":    {step, with(ready), []string{"claude-opus-example", "claude-haiku-example", "claude-sonnet-example"}, asLimitAnyEffect},
		"step-down is off now": {step, with(ready), nil, asLimitAnyEffect},
		"moves":                {limit, with(ready), nil, "moves the loop to Codex · gpt-example, if that route passes its check."},
		"moves with no reset":  {map[string]string{"route": "primary"}, with(ready), nil, "moves the loop to Codex · gpt-example"},
		"the reset is near":    {limit, with(func(f *decide.LimitFacts) { ready(f); f.WaitIfResetWithin = 72 * time.Hour }), nil, "waits for the limit to reset at " + reset},
		"handoff is off":       {limit, with(func(f *decide.LimitFacts) { ready(f); f.FailoverOn = nil }), nil, "waits for the limit to reset at " + reset},
		"no other route":       {limit, with(func(*decide.LimitFacts) {}), nil, "waits for the limit to reset at " + reset},
		"only a new BB thread": {limit, with(func(f *decide.LimitFacts) {
			f.Routes, f.Healthy, f.Meets = []decide.LimitRoute{thread}, []string{"claude-a"}, true
		}), nil, "waits for the limit to reset at " + reset},
		"no route passed its check": {limit, with(func(f *decide.LimitFacts) { ready(f); f.Healthy, f.Meets = nil, false }), nil, asLimitAnyEffect},
		"no reset and no route":     {map[string]string{"route": "primary"}, with(func(*decide.LimitFacts) {}), nil, asLimitAnyEffect},
		"facts cannot be read":      {limit, nil, nil, asLimitAnyEffect},
		"another route is in use":   {map[string]string{"route": "codex-b"}, with(ready), nil, asLimitAnyEffect},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if c.models != nil {
				if err := state.SaveModelStepSetting(dir, &state.ModelStepSetting{Models: c.models, SetAt: now}); err != nil {
					t.Fatal(err)
				}
			}
			q := &control.Question{Kind: control.QuestionUnknownError}
			for k, v := range c.said {
				q.Evidence = append(q.Evidence, control.Evidence{Key: k, Value: v})
			}
			cfg := &config.Config{Loop: config.Loop{StateDir: dir}}
			if got := asLimitEffect(cfg, c.at, q, now); !strings.Contains(got, c.want) {
				t.Fatalf("%q lacks %q", got, c.want)
			}
		})
	}
}
