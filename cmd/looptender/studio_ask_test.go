package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/ask"
)

type studioAskStub struct{}

func (studioAskStub) Provider() string { return "claude-code" }

func (studioAskStub) Run(context.Context, ask.EngineTurn) ask.EngineResult {
	return ask.EngineResult{Outcome: ask.Answered, Text: `{"parts":[{"t":"Nothing needs you."}],"cites":[{"call":"call_7"}]}`}
}

func studioAskWorld(t *testing.T, person bool) (studioWorld, string) {
	t.Helper()
	w, _ := newStudioWorld(t, "")
	if person {
		w.session, _ = w.h.state.newSessionFor(true)
	}
	dir := filepath.Join(t.TempDir(), "ask")
	accounts := func(id string) (ask.Account, error) {
		if id != "acct-example" {
			return ask.Account{}, errors.New("no such account")
		}
		return ask.Account{ID: id, Label: "Example A", Provider: "claude-code"}, nil
	}
	w.h.studio.ask = &studioAsk{resolve: accounts, svc: ask.NewService(dir, ask.Engines{"claude-code": studioAskStub{}}, studioAskReader{api: w.h.studio}, accounts, "/example/looptender", func() time.Time { return dockNow })}
	return w, dir
}

func studioAskInfoOf(t *testing.T, w studioWorld) studioInfo {
	t.Helper()
	var info studioInfo
	rec := w.request(http.MethodGet, studioAPIPrefix, "", nil)
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &info) != nil {
		t.Fatalf("info: %d %s", rec.Code, rec.Body)
	}
	return info
}

func TestStudioAskAnswersAPersonsSessionOnly(t *testing.T) {
	agent, _ := studioAskWorld(t, false)
	info := studioAskInfoOf(t, agent)
	if info.Ask != nil {
		t.Fatalf("info.ask shown to a session no person opened: %+v", info.Ask)
	}
	if info.Person || !strings.Contains(info.NonPersonReason, "BB thread") || !strings.Contains(info.AskUnavailableReason, "BB thread") || !strings.Contains(info.AskUnavailableReason, "Finder") {
		t.Fatalf("expected clear non-person and askUnavailableReason: %+v", info)
	}
	if rec := agent.request(http.MethodGet, studioAskPath, "", nil); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "BB thread") || !strings.Contains(rec.Body.String(), "Finder") {
		t.Fatalf("status for a non-person session: %d %q", rec.Code, rec.Body.String())
	}
	form := info.Form
	if rec := agent.request(http.MethodPost, studioAskPath, `{"question":"q"}`, func(r *http.Request) { r.Header.Set(panelFormHeader, form) }); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "BB thread") {
		t.Fatalf("question from a non-person session: %d %q", rec.Code, rec.Body.String())
	}
	bb, _ := studioAskWorld(t, true)
	secretThread := "thr_example_secret"
	bb.h.changes.caller = secretThread
	bbInfo := studioAskInfoOf(t, bb)
	if bbInfo.Ask != nil || bbInfo.Person {
		t.Fatalf("info for BB thread panel must hide Ask and person=false: %+v", bbInfo)
	}
	if !strings.Contains(bbInfo.AskUnavailableReason, "BB thread") || !strings.Contains(bbInfo.AskUnavailableReason, "Finder") || strings.Contains(bbInfo.AskUnavailableReason, secretThread) || strings.Contains(bbInfo.NonPersonReason, secretThread) {
		t.Fatalf("BB thread info reason leaked or unclear: %+v", bbInfo)
	}
	if rec := bb.request(http.MethodGet, studioAskPath, "", nil); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "BB thread") || strings.Contains(rec.Body.String(), secretThread) {
		t.Fatalf("status for a panel a BB thread opened: %d %q", rec.Code, rec.Body.String())
	}

	sup, _ := studioAskWorld(t, true)
	sup.h.changes.supervised = true
	supInfo := studioAskInfoOf(t, sup)
	if supInfo.Ask != nil || supInfo.Person || !strings.Contains(supInfo.AskUnavailableReason, "supervised loop") {
		t.Fatalf("supervised info = %+v", supInfo)
	}

	dir, _ := studioAskWorld(t, true)
	dir.h.state.filesServed = true
	dirInfo := studioAskInfoOf(t, dir)
	if dirInfo.Ask != nil || dirInfo.Person || !strings.Contains(dirInfo.AskUnavailableReason, "directory") {
		t.Fatalf("filesServed info = %+v", dirInfo)
	}

	person, _ := studioAskWorld(t, true)
	personInfo := studioAskInfoOf(t, person)
	if personInfo.Ask == nil || !personInfo.Person || personInfo.NonPersonReason != "" || personInfo.AskUnavailableReason != "" {
		t.Fatalf("person info should not report unavailable reasons: %+v", personInfo)
	}
}

func TestStudioAskOffThenAnswered(t *testing.T) {
	w, dir := studioAskWorld(t, true)
	info := studioAskInfoOf(t, w)
	if info.Ask == nil || info.Ask.State != "off" || info.SchemaVersion != studioSchemaVersion {
		t.Fatalf("info = %+v", info)
	}
	withForm := func(v string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(panelFormHeader, v) }
	}
	if rec := w.request(http.MethodPost, studioAskPath, `{"question":"what needs me?"}`, withForm("wrong")); rec.Code != http.StatusForbidden {
		t.Fatalf("wrong form: %d", rec.Code)
	}
	if rec := w.request(http.MethodPost, studioAskPath, `{"question":"what needs me?"}`, withForm(info.Form)); rec.Code != http.StatusConflict {
		t.Fatalf("question while off: %d %s", rec.Code, rec.Body)
	}
	if rec := w.request(http.MethodPost, studioAskPrefix+"settings", `{"config":{"routes":[{"account":"acct-missing","model":"claude-haiku-5-5"}],"caps":{"toolCalls":8,"seconds":120,"perDay":60},"retention":{"days":30,"conversations":500}}}`, withForm(info.Form)); rec.Code != http.StatusBadRequest {
		t.Fatalf("route on an unknown account: %d", rec.Code)
	}
	if rec := w.request(http.MethodPost, studioAskPrefix+"settings", `{"config":{"routes":[{"account":"acct-example","model":"claude-haiku-5-5","effort":"low"}],"caps":{"toolCalls":8,"seconds":120,"perDay":60},"retention":{"days":30,"conversations":500}}}`, withForm(info.Form)); rec.Code != 200 {
		t.Fatalf("settings: %d %s", rec.Code, rec.Body)
	}
	if info := studioAskInfoOf(t, w); info.Ask.State != "ready" || info.Ask.Route != "Haiku 5.5 · Example A" {
		t.Fatalf("info after a route = %+v", info.Ask)
	}
	rec := w.request(http.MethodPost, studioAskPath, `{"question":"what needs me?"}`, withForm(info.Form))
	var started struct{ Conversation, Exchange string }
	if rec.Code != http.StatusAccepted || json.Unmarshal(rec.Body.Bytes(), &started) != nil {
		t.Fatalf("ask: %d %s", rec.Code, rec.Body)
	}
	w.h.studio.ask.svc.Wait(started.Conversation)
	rec = w.request(http.MethodGet, studioAskPrefix+started.Conversation, "", nil)
	var conv ask.Conversation
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &conv) != nil || conv.Exchanges[0].Outcome != ask.Answered {
		t.Fatalf("conversation: %d %s", rec.Code, rec.Body)
	}
	if src := conv.Exchanges[0].Answer.Sources; len(src) != 0 {
		t.Fatalf("a cite of a call that never happened became a source: %+v", src)
	}
	if rec := w.request(http.MethodPost, studioAskPath, `{"question":"q","prepare":{"kind":"loop"}}`, withForm(info.Form)); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown request field accepted: %d", rec.Code)
	}
	rec = w.request(http.MethodPost, studioAskPrefix+"clear", `{}`, withForm(info.Form))
	if rec.Code != 200 {
		t.Fatalf("clear: %d", rec.Code)
	}
	if _, err := ask.NewStore(dir).Load(started.Conversation); !errors.Is(err, ask.ErrNoSuchThread) {
		t.Fatalf("transcript survived clear: %v", err)
	}
}

func TestStudioAskSuggestsMostWeeklyRoom(t *testing.T) {
	a, b := 39.0, 82.0
	got := studioAskSuggestion([]studioAskChoice{
		{Account: "acct-a", Provider: "claude-code", Supported: true, Weekly: &a},
		{Account: "acct-b", Provider: "claude-code", Supported: true, Weekly: &b},
		{Account: "acct-c", Provider: "antigravity", Supported: false},
	})
	if got == nil || got.Account != "acct-b" || got.Model != "claude-haiku-5-5" || got.Effort != "low" {
		t.Fatalf("suggestion = %+v", got)
	}
	if studioAskSuggestion([]studioAskChoice{{Account: "x", Provider: "antigravity"}}) != nil {
		t.Fatal("suggested an account Ask cannot answer on")
	}
}
