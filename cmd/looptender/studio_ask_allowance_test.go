package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/ask"
	"github.com/looptender/looptender/internal/config"
)

func TestStudioAskLowersASendAllowanceAndNeverRaisesIt(t *testing.T) {
	fx := setupStudioRoutesFixture(t, true, false, true)
	stub := &studioAskScriptStub{}
	attachStudioAskStub(t, &fx.w, true, stub)
	info := studioAskInfoOf(t, fx.w)
	allowance := func() int64 {
		t.Helper()
		cfg, err := config.Load(fx.stdCfgPath)
		if err != nil {
			t.Fatal(err)
		}
		return cfg.Loop.Limits.MaxSends
	}
	answer := func(number string) *ask.Proposal {
		t.Helper()
		stub.text = fmt.Sprintf(`{"parts":[{"t":"example"}],"cites":[],"prepare":{"kind":"loop","action":"set_send_allowance","key":%q,"allowance":%s}}`, fx.stdLoopKey, number)
		return runStudioAsk(t, fx.w, info.Form, "set the send allowance of "+fx.stdLoopKey+" to "+number).Answer.Prepare
	}
	for _, question := range []string{"what is the send allowance?", "lower the send allowance to 60", "lower the send allowance of " + fx.stdLoopKey} {
		stub.text = fmt.Sprintf(`{"parts":[{"t":"example"}],"cites":[],"prepare":{"kind":"loop","action":"set_send_allowance","key":%q,"allowance":60}}`, fx.stdLoopKey)
		if p := runStudioAsk(t, fx.w, info.Form, question).Answer.Prepare; p != nil {
			t.Fatalf("%q named no loop or no number and became a card: %+v", question, p)
		}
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
	if got := allowance(); got != 100 {
		t.Fatalf("the fixture's allowance is %d", got)
	}
	for _, number := range []string{"500", "101", "100", "0", "-5"} {
		if p := answer(number); p != nil {
			t.Fatalf("a request for %s became a card: %+v", number, p)
		}
	}

	p := answer("60")
	if p == nil || p.Allowance == nil || *p.Allowance != 60 || p.Key != fx.stdLoopKey {
		t.Fatalf("proposal %+v", p)
	}
	if got := allowance(); got != 100 {
		t.Fatalf("the answer changed the allowance to %d", got)
	}

	direct := fmt.Sprintf(`{"action":"set_send_allowance","loop":%q,"allowance":40}`, fx.stdLoopKey)
	code, lowered := post(studioRoutesPrefix+"prepare", direct, info.Form)
	if code != http.StatusOK || lowered.Preview == nil {
		t.Fatalf("the Routes page's own review: %d %+v", code, lowered)
	}
	if code, done := post(studioRoutesPrefix+"confirm", fmt.Sprintf(`{"action":"set_send_allowance","loop":%q}`, fx.stdLoopKey), lowered.Preview.Form); code != http.StatusOK || done.Result == nil || done.Result.Outcome != "done" || allowance() != 40 {
		t.Fatalf("the Routes page's own confirm: %d %+v, allowance %d", code, done.Result, allowance())
	}
	code, stale := post(p.PreparePath, bodyOf(p.PrepareBody), info.Form)
	if code != http.StatusOK || stale.Preview != nil || stale.Result == nil || stale.Result.Outcome != "refused" || !strings.Contains(stale.Result.Text, "would raise it") || allowance() != 40 {
		t.Fatalf("a card that would now raise the allowance: %d %+v, allowance %d", code, stale, allowance())
	}
	if code, _ := post(studioRoutesPrefix+"prepare", fmt.Sprintf(`{"action":"set_send_allowance","loop":%q,"allowance":30,"lowerOnly":false}`, fx.stdLoopKey), info.Form); code != http.StatusBadRequest {
		t.Fatalf("lowerOnly false = %d, want 400", code)
	}
	if code, _ := post(studioRoutesPrefix+"prepare", `{"action":"timing_off","lowerOnly":true}`, info.Form); code != http.StatusBadRequest {
		t.Fatalf("lowerOnly on another action = %d, want 400", code)
	}

	p = answer("25")
	if p == nil {
		t.Fatal("a lower number gave no card")
	}
	code, review := post(p.PreparePath, bodyOf(p.PrepareBody), info.Form)
	if code != http.StatusOK || review.Preview == nil || len(review.Preview.Lines) == 0 || allowance() != 40 {
		t.Fatalf("review: %d %+v, allowance %d", code, review, allowance())
	}
	code, done := post(p.ConfirmPath, bodyOf(p.ConfirmBody), review.Preview.Form)
	if code != http.StatusOK || done.Result == nil || done.Result.Outcome != "done" || allowance() != 25 {
		t.Fatalf("confirm: %d %+v, allowance %d", code, done.Result, allowance())
	}
	if _, again := post(p.ConfirmPath, bodyOf(p.ConfirmBody), review.Preview.Form); again.Result == nil || again.Result.Outcome != "review_again" || allowance() != 25 {
		t.Fatalf("a used review was taken again: %+v", again.Result)
	}
	if p := answer("40"); p != nil {
		t.Fatalf("going back up became a card: %+v", p)
	}
}
