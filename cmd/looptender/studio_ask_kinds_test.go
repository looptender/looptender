package main

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/looptender/looptender/internal/ask"
	"github.com/looptender/looptender/internal/schedule"
)

func TestStudioAskDisablesAScheduleThroughTheSchedulesOwnReview(t *testing.T) {
	fx := setupStudioSchedulesFixture(t, true, false, true)
	stub := &studioAskScriptStub{}
	attachStudioAskStub(t, &fx.w, true, stub)
	info := studioAskInfoOf(t, fx.w)
	enabled := func(id string) bool {
		t.Helper()
		f, err := (schedule.Store{Dir: fx.dir}).Load()
		if err != nil {
			t.Fatal(err)
		}
		s, ok := f.Find(id)
		if !ok {
			t.Fatalf("no schedule %s", id)
		}
		return s.Enabled()
	}
	asked := func(question, request string) *ask.Proposal {
		t.Helper()
		stub.text = `{"parts":[{"t":"example"}],"cites":[],"prepare":` + request + `}`
		return runStudioAsk(t, fx.w, info.Form, question).Answer.Prepare
	}
	answer := func(request string) *ask.Proposal {
		t.Helper()
		return asked("disable nightly triage, the six-hour audit and the weekly report", request)
	}
	for _, question := range []string{"what runs tonight?", "summarise the record about the fictional deploy", "disable the six-hour audit"} {
		if p := asked(question, `{"kind":"schedule","action":"disable","name":"nightly triage"}`); p != nil {
			t.Fatalf("%q named no such schedule and became a card: %+v", question, p)
		}
	}

	for _, refused := range []string{
		`{"kind":"schedule","action":"enable","name":"Six-hour audit"}`,
		`{"kind":"schedule","action":"disable","name":"Six-hour audit"}`,
		`{"kind":"schedule","action":"disable","name":"Weekly report"}`,
		`{"kind":"schedule","action":"disable","id":"` + fx.cronID + `"}`,
	} {
		if p := answer(refused); p != nil {
			t.Fatalf("%s became a card: %+v", refused, p)
		}
	}
	if !enabled(fx.cronID) || enabled(fx.everyID) {
		t.Fatal("an answer changed a schedule")
	}

	p := answer(`{"kind":"schedule","action":"disable","name":"nightly triage"}`)
	if p == nil || p.ID != fx.cronID || p.Target != "Nightly triage" {
		t.Fatalf("proposal %+v", p)
	}
	if !enabled(fx.cronID) {
		t.Fatal("the answer disabled the schedule")
	}
	post := func(path string, body map[string]any, form string) panelChangeReply {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rec := fx.w.request(http.MethodPost, path, string(raw), func(r *http.Request) { r.Header.Set(panelFormHeader, form) })
		var reply panelChangeReply
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &reply) != nil {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
		}
		return reply
	}
	review := post(p.PreparePath, p.PrepareBody, info.Form)
	if review.Preview == nil || review.Preview.Form == "" || len(review.Preview.Lines) == 0 {
		t.Fatalf("review %+v", review)
	}
	if !enabled(fx.cronID) {
		t.Fatal("the review disabled the schedule")
	}
	done := post(p.ConfirmPath, p.ConfirmBody, review.Preview.Form)
	if done.Result == nil || done.Result.Outcome != "done" {
		t.Fatalf("confirm %+v", done.Result)
	}
	if enabled(fx.cronID) {
		t.Fatal("the confirmed review left the schedule enabled")
	}
	again := post(p.ConfirmPath, p.ConfirmBody, review.Preview.Form)
	if again.Result == nil || again.Result.Outcome != "review_again" {
		t.Fatalf("a used review was taken again: %+v", again.Result)
	}
	if p := answer(`{"kind":"schedule","action":"disable","name":"nightly triage"}`); p != nil {
		t.Fatalf("a schedule that is off became a card: %+v", p)
	}
}
