package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/ask"
)

func TestStudioAskTurnsANamedStepOfALoopsOwnListOffAndOn(t *testing.T) {
	fx := setupStudioRoutesFixture(t, true, false, true)
	stub := &studioAskScriptStub{}
	attachStudioAskStub(t, &fx.w, true, stub)
	info := studioAskInfoOf(t, fx.w)
	const model = "gpt-5-codex"
	disabled := func() bool {
		t.Helper()
		doc, err := fx.w.h.studio.buildRoutes(false)
		if err != nil {
			t.Fatal(err)
		}
		for _, loop := range doc.Loops {
			if loop.Key != fx.ownLoopKey {
				continue
			}
			for _, row := range loop.Routes {
				if row.Rank == 2 && row.Model == model {
					return row.Disabled
				}
			}
		}
		t.Fatalf("the fixture's own loop has no %s step at place 2", model)
		return false
	}
	answer := func(question, action, key, name string) *ask.Proposal {
		t.Helper()
		stub.text = fmt.Sprintf(`{"parts":[{"t":"example"}],"cites":[],"prepare":{"kind":"loop","action":%q,"key":%q,"name":%q}}`, action, key, name)
		return runStudioAsk(t, fx.w, info.Form, question).Answer.Prepare
	}
	post := func(path, body, form string) (int, panelChangeReply) {
		t.Helper()
		rec := fx.w.request(http.MethodPost, path, body, func(r *http.Request) { r.Header.Set(panelFormHeader, form) })
		var reply panelChangeReply
		_ = json.Unmarshal(rec.Body.Bytes(), &reply)
		return rec.Code, reply
	}
	bodyOf := func(v map[string]any) string {
		t.Helper()
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	named := "the " + model + " step of " + fx.ownLoopKey
	for _, tc := range []struct{ name, question, action, key, step string }{
		{"no step named", "turn a step of " + fx.ownLoopKey + " off", "step_off", fx.ownLoopKey, model},
		{"no loop named", "turn the " + model + " step off", "step_off", fx.ownLoopKey, model},
		{"on, for a step that is on", "turn on " + named, "step_on", fx.ownLoopKey, model},
		{"a loop that follows the standard list", "turn off the " + model + " step of " + fx.stdLoopKey, "step_off", fx.stdLoopKey, model},
		{"removing a step", "remove " + named, "step_remove", fx.ownLoopKey, model},
	} {
		if p := answer(tc.question, tc.action, tc.key, tc.step); p != nil {
			t.Fatalf("%s became a card: %+v", tc.name, p)
		}
	}
	if disabled() {
		t.Fatal("a refused request turned the step off")
	}

	routes := studioRoutesPrefix
	for name, body := range map[string]string{
		"a place with a route id":     fmt.Sprintf(`{"action":"off","loop":%q,"rank":2,"model":%q,"id":"own-backup-secret"}`, fx.ownLoopKey, model),
		"a place on a removal":        fmt.Sprintf(`{"action":"remove","loop":%q,"rank":2,"model":%q}`, fx.ownLoopKey, model),
		"a place with no model":       fmt.Sprintf(`{"action":"off","loop":%q,"rank":2}`, fx.ownLoopKey),
		"a place with no loop":        fmt.Sprintf(`{"action":"off","rank":2,"model":%q}`, model),
		"the first place":             fmt.Sprintf(`{"action":"off","loop":%q,"rank":1,"model":%q}`, fx.ownLoopKey, model),
		"a place on a send allowance": fmt.Sprintf(`{"action":"set_send_allowance","loop":%q,"allowance":10,"rank":2}`, fx.ownLoopKey),
	} {
		if code, _ := post(routes+"prepare", body, info.Form); code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", name, code)
		}
	}
	for name, body := range map[string]string{
		"another model at that place":      fmt.Sprintf(`{"action":"off","loop":%q,"rank":2,"model":"claude-opus-4-5"}`, fx.ownLoopKey),
		"a place past the list":            fmt.Sprintf(`{"action":"off","loop":%q,"rank":9,"model":%q}`, fx.ownLoopKey, model),
		"a loop that follows the standard": fmt.Sprintf(`{"action":"off","loop":%q,"rank":2,"model":%q}`, fx.stdLoopKey, model),
	} {
		if code, reply := post(routes+"prepare", body, info.Form); code != http.StatusOK || reply.Preview != nil || reply.Result == nil || reply.Result.Outcome != "review_again" {
			t.Errorf("%s: %d %+v %+v", name, code, reply.Preview, reply.Result)
		}
	}
	if disabled() {
		t.Fatal("a refused review turned the step off")
	}

	for _, turn := range []struct {
		question, action, title string
		after                   bool
	}{
		{"turn off " + named, "step_off", "Turn off the step Codex " + model + " for example-pinned", true},
		{"turn " + named + " back on", "step_on", "Turn on the step Codex " + model + " for example-pinned", false},
	} {
		p := answer(turn.question, turn.action, fx.ownLoopKey, model)
		if p == nil || p.Key != fx.ownLoopKey || p.Title != turn.title || p.ID != "" || !p.RequiresAllowChanges {
			t.Fatalf("%s: proposal %+v", turn.action, p)
		}
		raw, _ := json.Marshal(p)
		if strings.Contains(string(raw), "own-backup-secret") || strings.Contains(string(raw), "grp-own") {
			t.Fatalf("the answer carries a route identifier: %s", raw)
		}
		if disabled() == turn.after {
			t.Fatalf("%s: the answer changed the step", turn.action)
		}
		code, review := post(p.PreparePath, bodyOf(p.PrepareBody), info.Form)
		if code != http.StatusOK || review.Preview == nil {
			t.Fatalf("%s: review %d %+v", turn.action, code, review.Result)
		}
		if disabled() == turn.after {
			t.Fatalf("%s: the review changed the step", turn.action)
		}
		code, done := post(p.ConfirmPath, bodyOf(p.ConfirmBody), review.Preview.Form)
		if code != http.StatusOK || done.Result == nil || done.Result.Outcome != "done" {
			t.Fatalf("%s: confirm %d %+v", turn.action, code, done.Result)
		}
		if disabled() != turn.after {
			t.Fatalf("%s: after the confirm the step's off state is %v", turn.action, disabled())
		}
		if _, again := post(p.ConfirmPath, bodyOf(p.ConfirmBody), review.Preview.Form); again.Result == nil || again.Result.Outcome != "review_again" {
			t.Fatalf("%s: a used review was taken again: %+v", turn.action, again.Result)
		}
	}
}
