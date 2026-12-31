//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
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
	for _, not := range []string{"error episode", "does not turn supervision on", "own ticket", "Ends the wait"} {
		if strings.Contains(string(said), not) {
			t.Errorf("the review still has %q: %s", not, said)
		}
	}
	if !strings.Contains(string(said), "The counts of re-prompts and nudges start over.") {
		t.Errorf("the review does not say that the counts start over: %s", said)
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

func TestBothReviewsOfAnAnswerSayTheSame(t *testing.T) {
	x := newAsLimitWorld(t)
	q := askUnknownError(t, x.held.StateDir, "").Question.ID
	now := time.Now().UTC()
	r, refused := panelReviewForCaller(context.Background(), x.h.changes.registry, x.h.changes.reader, dockKey(x.held.ID), "resume", "", now)
	if refused != nil {
		t.Fatalf("%+v", refused)
	}
	if refused := asLimitReview(&r, q, now); refused != nil {
		t.Fatalf("%+v", refused)
	}
	_, reply := x.send(t, x.person, "prepare", "", asLimitBody(q))
	if reply.Preview == nil {
		t.Fatalf("%+v", reply.Result)
	}
	for name, lines := range map[string][]dockText{"the panel's": r.preview.Lines, "Studio's": r.studio.Lines, "the one Studio is sent": reply.Preview.Lines} {
		seen := map[string]int{}
		for _, line := range lines {
			said := line.render(now)
			seen[said]++
			if strings.TrimSpace(said) == "" || seen[said] > 1 {
				t.Errorf("%s review has an empty or repeated line %q", name, said)
			}
		}
		if seen["It counts as a usage limit once, for this error only. The counts of re-prompts and nudges start over."] != 1 {
			t.Errorf("%s review does not say that the counts start over: %v", name, seen)
		}
		for _, general := range []string{resumeAnswerLine, resumeNewEpisodeLine, resumeSendsNothingLine, resumeTicketLine} {
			if seen[general] != 0 {
				t.Errorf("%s review still has %q", name, general)
			}
		}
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
	reason := ""
	row := func(identifiers bool) *studioUnknownError {
		t.Helper()
		x.reader.forget()
		for _, l := range buildStudioSnapshot(x.reader.read(context.Background(), identifiers), "v0").Loops {
			if l.Key == dockKey(x.held.ID) {
				reason = l.Reason
				return l.UnknownError
			}
		}
		return nil
	}
	masked, full := row(false), row(true)
	if masked == nil || masked.Question != q.ID || masked.Route != "" || masked.Code != "" || masked.Category != "" || masked.UsageWindow != "" || masked.RouteText == "" || !strings.HasPrefix(masked.UsageText, "100% used in the weekly window") || !masked.LooksLikeALimit || len(masked.Answers) != 3 {
		t.Fatalf("%+v", masked)
	}
	if reason != "Looptender does not recognise this error." {
		t.Fatalf("the reason repeats the block: %q", reason)
	}
	if full == nil || full.Route != "primary" || full.Code != "example_new_code" || full.UsageWindow != "seven_day" {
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
	full := map[string]string{"route": "primary", "step_from": "claude-opus-example", "step_to": "claude-sonnet-example", "looks_like_a_limit": "true", "usage_all_models": "true", "usage_resets_at": reset}
	past := map[string]string{"route": "primary", "step_from": "claude-opus-example", "step_to": "claude-sonnet-example", "looks_like_a_limit": "true", "usage_all_models": "true", "usage_resets_at": now.Add(-time.Hour).Format(time.RFC3339)}
	metered := decide.LimitRoute{ID: "codex-metered", Provider: "codex", Model: "gpt-example"}
	for name, c := range map[string]struct {
		said   map[string]string
		at     *atLimitFacts
		models []string
		want   string
	}{
		"steps down":                   {step, with(ready), []string{"claude-opus-example", "claude-sonnet-example"}, "steps down from claude-opus-example to claude-sonnet-example, on the same account."},
		"the order changed":            {step, with(ready), []string{"claude-opus-example", "claude-haiku-example", "claude-sonnet-example"}, asLimitAnyEffect},
		"step-down is off now":         {step, with(ready), nil, asLimitAnyEffect},
		"a full window for all models": {full, with(ready), []string{"claude-opus-example", "claude-sonnet-example"}, "moves the loop to gpt-example on team-b"},
		"that window has reset":        {past, with(ready), []string{"claude-opus-example", "claude-sonnet-example"}, "steps down from claude-opus-example to claude-sonnet-example"},
		"moves":                        {limit, with(ready), nil, "moves the loop to gpt-example on team-b, if that route passes its check."},
		"moves with no reset":          {map[string]string{"route": "primary"}, with(ready), nil, "moves the loop to gpt-example on team-b"},
		"moves to a metered route": {limit, with(func(f *decide.LimitFacts) {
			f.Routes, f.Healthy, f.Meets = []decide.LimitRoute{metered}, []string{"codex-metered"}, true
		}), nil, "moves the loop to gpt-example on team-paid (billed per use), if"},
		"the reset is near": {limit, with(func(f *decide.LimitFacts) { ready(f); f.WaitIfResetWithin = 72 * time.Hour }), nil, "waits for the limit to reset at "},
		"handoff is off":    {limit, with(func(f *decide.LimitFacts) { ready(f); f.FailoverOn = nil }), nil, "waits for the limit to reset at "},
		"no other route":    {limit, with(func(*decide.LimitFacts) {}), nil, "waits for the limit to reset at "},
		"only a new BB thread": {limit, with(func(f *decide.LimitFacts) {
			f.Routes, f.Healthy, f.Meets = []decide.LimitRoute{thread}, []string{"claude-a"}, true
		}), nil, "waits for the limit to reset at "},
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
			cfg := &config.Config{Loop: config.Loop{StateDir: dir}, FallbackSet: &config.Fallbacks{Candidates: []config.Candidate{
				{ID: "codex-b", Agent: config.Agent{Adapter: "codex", Provider: "codex", Group: "team-b", Codex: &config.Codex{Model: "gpt-example"}}},
				{ID: "codex-metered", Agent: config.Agent{Adapter: "codex", Provider: "codex", Group: "team-paid", Billing: "metered", Codex: &config.Codex{Model: "gpt-example"}}}}}}
			effect := asLimitEffect(cfg, c.at, q, now)
			for _, p := range effect {
				if strings.Contains(p.T, reset) {
					t.Fatal("the time is inside the text")
				}
			}
			if got := effect.render(now); !strings.Contains(got, c.want) {
				t.Fatalf("%q lacks %q", got, c.want)
			}
		})
	}
}

func TestTheReviewSaysWhatTheAnswerEndsAndWhenNothingHappens(t *testing.T) {
	x := newAsLimitWorld(t)
	q := askUnknownError(t, x.held.StateDir, "").Question.ID
	first := func() string {
		t.Helper()
		_, reply := x.send(t, x.person, "prepare", "", asLimitBody(q))
		if reply.Preview == nil {
			t.Fatalf("%+v", reply.Result)
		}
		return reply.Preview.Lines[0].render(time.Now())
	}
	for want, set := range map[string]func(*control.File){
		"This also ends the stop. ":  func(c *control.File) { c.Stop, c.Paused, c.Enabled = true, false, true },
		"This also ends the pause. ": func(c *control.File) { c.Stop, c.Paused, c.Enabled = false, true, true },
		"Supervision is off for this loop, so nothing happens until it is enabled.": func(c *control.File) { c.Stop, c.Paused, c.Enabled = false, false, false },
	} {
		setControl(t, x.held.StateDir, set)
		if got := first(); !strings.HasPrefix(got, want) || !strings.Contains(got, "next check") {
			t.Errorf("%q does not start with %q", got, want)
		}
	}
}

func TestAnAnswerThatCannotBeSavedChangesNothing(t *testing.T) {
	x := newAsLimitWorld(t)
	dir := x.held.StateDir
	q := askUnknownError(t, dir, "").Question.ID
	st, err := state.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	st.Reprompts, st.Nudges = 3, 2
	if err := state.Save(dir, st); err != nil {
		t.Fatal(err)
	}
	_, reply := x.send(t, x.person, "prepare", "", asLimitBody(q))
	if reply.Preview == nil {
		t.Fatalf("%+v", reply.Result)
	}
	if err := os.MkdirAll(filepath.Join(dir, state.LimitAnswerName, "example"), 0o700); err != nil {
		t.Fatal(err)
	}
	_, done := x.send(t, x.person, "confirm", reply.Preview.Form, `{"action":"resume"}`)
	if done.Result == nil || done.Result.Outcome != "refused" || done.Result.Code != "as_limit_unsaved" || !strings.Contains(done.Result.Text, "Nothing was changed") {
		t.Fatalf("%+v", done.Result)
	}
	after, err := state.Load(dir)
	if err != nil || after.Reprompts != 3 || after.Nudges != 2 || !loadControl(t, dir).AwaitingUser {
		t.Fatalf("the counts started over: %+v %v", after, err)
	}
}

func TestAnAnswerIsDroppedWhenTheResumeAfterItFails(t *testing.T) {
	x := newAsLimitWorld(t)
	dir := x.held.StateDir
	q := askUnknownError(t, dir, "").Question.ID
	prepared, _ := clientResumeAnswering(context.Background(), x.reader.directory, x.held.ID, "prepare-resume", "", false, "", panelChangeOrigin, "", time.Now, nil, false, q)
	if prepared.Ticket == "" {
		t.Fatalf("%+v", prepared)
	}
	spoil := func() error {
		if err := os.Remove(filepath.Join(dir, state.UnfamiliarTryName)); err != nil && !os.IsNotExist(err) {
			return err
		}
		return os.MkdirAll(filepath.Join(dir, state.SendsName), 0o700)
	}
	if done, code := clientResumeAnswering(context.Background(), x.reader.directory, x.held.ID, "resume", prepared.Ticket, false, "", panelChangeOrigin, "", time.Now, spoil, true, q); code == exitOK {
		t.Fatalf("%+v", done)
	}
	x.unanswered(t, "a resume that failed after the answer")
}

func TestAPassedResetIsRefusedInStudioAndNotOfferedElsewhere(t *testing.T) {
	x := newAsLimitWorld(t)
	q := askUnknownError(t, x.held.StateDir, "").Question.ID
	_, reply := x.send(t, x.person, "prepare", "", asLimitBody(q))
	if reply.Preview == nil {
		t.Fatalf("%+v", reply.Result)
	}
	remote, err := x.h.studio.snapshot(t.Context())
	if err != nil || strings.Contains(string(remote), "as_limit") || !strings.Contains(string(remote), "try_again") {
		t.Fatalf("a remote session is offered an answer it cannot give: %v", err)
	}
	cloud, err := cloudSnapshotJSON(x.reader.read(t.Context(), false))
	if err != nil || strings.Contains(string(cloud), "as_limit") || strings.Contains(string(cloud), "example_new_code") {
		t.Fatalf("the cloud snapshot holds the code or an answer it cannot give: %v", err)
	}
	setControl(t, x.held.StateDir, func(c *control.File) {
		for i, e := range c.Question.Evidence {
			if e.Key == "usage_resets_at" {
				c.Question.Evidence[i].Value = time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
			}
		}
	})
	if _, reply := x.send(t, x.person, "prepare", "", asLimitBody(q)); reply.Preview != nil || reply.Result.Code != "window_reset" {
		t.Fatalf("%+v", reply.Result)
	}
	x.unanswered(t, "after the reset")
}

func TestAPlainResumeOfTheQuestionReadsAsTryAgain(t *testing.T) {
	x := newAsLimitWorld(t)
	askUnknownError(t, x.held.StateDir, "")
	_, reply := x.send(t, x.person, "prepare", "", `{"action":"resume"}`)
	if reply.Preview == nil || reply.Preview.Confirm != "Try again" {
		t.Fatalf("%+v", reply)
	}
	said, _ := json.Marshal(reply.Preview.Lines)
	if !strings.Contains(string(said), "Ends the wait for your answer.") || strings.Contains(string(said), "Resume clears") || strings.Contains(string(said), "await-user-only") {
		t.Fatalf("%s", said)
	}
	setControl(t, x.held.StateDir, func(c *control.File) { c.Question = nil })
	if _, reply := x.send(t, x.person, "prepare", "", `{"action":"resume"}`); reply.Preview == nil || reply.Preview.Confirm == "Try again" {
		t.Fatalf("%+v", reply)
	}
}
