package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/ask"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/testpath"
)

type studioAskStub struct{}

func (studioAskStub) Provider() string { return "claude-code" }

func (studioAskStub) Run(context.Context, ask.EngineTurn) ask.EngineResult {
	return ask.EngineResult{Outcome: ask.Answered, Text: `{"parts":[{"t":"Nothing needs you."}],"cites":[{"call":"call_7"}]}`}
}

func studioAskWorld(t *testing.T, person bool) (studioWorld, string) {
	t.Helper()
	accountsDir, _ := isolateAccountUseTestUserDir(t, t.TempDir())
	w, _ := newStudioWorld(t, "")
	if person {
		w.session, _ = w.h.state.newSessionFor(true)
	}
	dir := filepath.Join(t.TempDir(), "ask")
	resolve := func(id string) (ask.Account, error) {
		if id != "acct-example" {
			return ask.Account{}, errors.New("no such account")
		}
		return ask.Account{ID: id, Label: "Example A", Provider: "claude-code"}, nil
	}
	w.h.studio.ask = &studioAsk{accountsDir: accountsDir, resolve: resolve, svc: ask.NewService(dir, ask.Engines{"claude-code": studioAskStub{}}, studioAskReader{api: w.h.studio}, resolve, "/example/looptender", func() time.Time { return dockNow })}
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

func TestStudioAskOffersTheCurrentClaudeModels(t *testing.T) {
	w, _ := studioAskWorld(t, true)
	if err := accounts.Update(w.h.studio.ask.accountsDir, func(f *accounts.File) error {
		e := accounts.Entry{Label: "Example A", Provider: "claude-code", Mode: "inherited", CLI: testpath.Abs("/example/bin/claude"), Workdir: testpath.Abs("/example/work")}
		f.Entries = append(f.Entries, accounts.NewEntry(*f, e, "test", dockNow, nil))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	rec := w.request(http.MethodGet, studioAskPrefix+"settings", "", nil)
	var got studioAskSettings
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil || len(got.Choices) != 1 || got.Choices[0].Label != "Example A" {
		t.Fatalf("settings: %d %s", rec.Code, rec.Body)
	}
	models := got.Choices[0].Models
	for _, id := range []string{"claude-haiku-5-5", "claude-sonnet-5-5", "claude-sonnet-5-6", "claude-fable-5-2", "claude-opus-5-5", "claude-opus-5-6"} {
		if !slices.Contains(models, id) {
			t.Errorf("%s is not offered: %v", id, models)
		}
	}
	if got.Suggested == nil || got.Suggested.Model != "claude-haiku-5-5" || got.Suggested.Effort != "low" || models[0] != got.Suggested.Model {
		t.Errorf("suggested %+v, first model %s", got.Suggested, models[0])
	}
	if last := models[len(models)-1]; last != "claude-opus-5-6" {
		t.Errorf("last model = %s", last)
	}
}

type studioAskScriptStub struct {
	text string
}

func (studioAskScriptStub) Provider() string { return "claude-code" }

func (s studioAskScriptStub) Run(context.Context, ask.EngineTurn) ask.EngineResult {
	return ask.EngineResult{Outcome: ask.Answered, Text: s.text}
}

func attachStudioAskStub(t *testing.T, w *studioWorld, person bool, stub *studioAskScriptStub) {
	t.Helper()
	if person {
		w.session, _ = w.h.state.newSessionFor(true)
	}
	dir := filepath.Join(t.TempDir(), "ask")
	cfg := ask.DefaultConfig()
	cfg.Routes = []ask.Route{{Account: "acct-example", Model: "claude-haiku-5-5", Effort: "low"}}
	if err := ask.SaveConfig(dir, cfg, dockNow); err != nil {
		t.Fatal(err)
	}
	resolve := func(id string) (ask.Account, error) {
		if id != "acct-example" {
			return ask.Account{}, errors.New("no such account")
		}
		return ask.Account{ID: id, Label: "Example A", Provider: "claude-code"}, nil
	}
	w.h.studio.ask = &studioAsk{
		resolve: resolve,
		svc:     ask.NewService(dir, ask.Engines{"claude-code": stub}, studioAskReader{api: w.h.studio}, resolve, "/example/looptender", func() time.Time { return dockNow }),
	}
}

func runStudioAsk(t *testing.T, w studioWorld, form, question string) ask.Exchange {
	t.Helper()
	rec := w.request(http.MethodPost, studioAskPath, fmt.Sprintf(`{"question":%q}`, question), func(r *http.Request) {
		r.Header.Set(panelFormHeader, form)
	})
	var started struct{ Conversation, Exchange string }
	if rec.Code != http.StatusAccepted || json.Unmarshal(rec.Body.Bytes(), &started) != nil {
		t.Fatalf("ask: %d %s", rec.Code, rec.Body)
	}
	w.h.studio.ask.svc.Wait(started.Conversation)
	rec = w.request(http.MethodGet, studioAskPrefix+started.Conversation, "", nil)
	var conv ask.Conversation
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &conv) != nil || len(conv.Exchanges) == 0 {
		t.Fatalf("conversation: %d %s", rec.Code, rec.Body)
	}
	return conv.Exchanges[len(conv.Exchanges)-1]
}

func TestStudioAskProposalEndToEndPrepareAndConfirm(t *testing.T) {
	w, acctDir, _, hA, _, cfgPath := setupStudioAccountsFixture(t, true, true)
	stub := &studioAskScriptStub{}
	attachStudioAskStub(t, &w, true, stub)

	info := studioAskInfoOf(t, w)
	withForm := func(v string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(panelFormHeader, v) }
	}

	snapRec := w.request(http.MethodGet, studioSnapshotPath, "", nil)
	var snap studioSnapshot
	if snapRec.Code != http.StatusOK || json.Unmarshal(snapRec.Body.Bytes(), &snap) != nil || len(snap.Loops) != 1 {
		t.Fatalf("snapshot: %d %s", snapRec.Code, snapRec.Body)
	}
	loopKey := snap.Loops[0].Key
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	stateDir := cfg.Loop.StateDir

	stub.text = fmt.Sprintf(`{"parts":[{"t":"Ready to pause."}],"cites":[],"prepare":{"kind":"loop","action":"pause","key":%q}}`, loopKey)
	ex := runStudioAsk(t, w, info.Form, "pause the loop "+loopKey)
	if ex.Answer == nil || ex.Answer.Prepare == nil {
		t.Fatalf("expected pause proposal, got %+v", ex.Answer)
	}
	prop := ex.Answer.Prepare
	if prop.PreparePath != studioLoopsPrefix+loopKey+"/prepare" || prop.ConfirmPath != studioLoopsPrefix+loopKey+"/confirm" {
		t.Fatalf("proposal paths = %+v", prop)
	}
	ctl, err := control.Load(stateDir)
	if err != nil || ctl.Paused {
		t.Fatalf("Ask turn must not mutate control.json: paused=%v err=%v", ctl.Paused, err)
	}

	prepBody, _ := json.Marshal(prop.PrepareBody)
	confBody, _ := json.Marshal(prop.ConfirmBody)
	prepRec := w.request(http.MethodPost, prop.PreparePath, string(prepBody), withForm(info.Form))
	var prepReply panelChangeReply
	if prepRec.Code != http.StatusOK || json.Unmarshal(prepRec.Body.Bytes(), &prepReply) != nil || prepReply.Preview == nil {
		t.Fatalf("prepare pause: %d %s", prepRec.Code, prepRec.Body)
	}

	if err := control.Save(stateDir, control.File{Enabled: true, Note: "changed externally"}); err != nil {
		t.Fatal(err)
	}
	staleRec := w.request(http.MethodPost, prop.ConfirmPath, string(confBody), withForm(prepReply.Preview.Form))
	var staleReply panelChangeReply
	if staleRec.Code != http.StatusOK || json.Unmarshal(staleRec.Body.Bytes(), &staleReply) != nil || staleReply.Result == nil || staleReply.Result.Outcome != "review_again" {
		t.Fatalf("stale review must be refused with review_again: %d %s", staleRec.Code, staleRec.Body)
	}

	prepRec = w.request(http.MethodPost, prop.PreparePath, string(prepBody), withForm(info.Form))
	prepReply = panelChangeReply{}
	if prepRec.Code != http.StatusOK || json.Unmarshal(prepRec.Body.Bytes(), &prepReply) != nil || prepReply.Preview == nil {
		t.Fatalf("re-prepare pause: %d %s", prepRec.Code, prepRec.Body)
	}
	confRec := w.request(http.MethodPost, prop.ConfirmPath, string(confBody), withForm(prepReply.Preview.Form))
	var confReply panelChangeReply
	if confRec.Code != http.StatusOK || json.Unmarshal(confRec.Body.Bytes(), &confReply) != nil || confReply.Result == nil || confReply.Result.Outcome != "done" {
		t.Fatalf("confirm pause: %d %s", confRec.Code, confRec.Body)
	}
	if ctl, err := control.Load(stateDir); err != nil || !ctl.Paused {
		t.Fatalf("loop not paused after person confirm: paused=%v err=%v", ctl.Paused, err)
	}

	w.h.studio.mu.Lock()
	w.h.studio.cache = map[studioSnapshotKind]studioSnapshotCached{}
	w.h.studio.mu.Unlock()

	stub.text = fmt.Sprintf(`{"parts":[{"t":"Ready to resume."}],"cites":[],"prepare":{"kind":"loop","action":"resume","key":%q}}`, loopKey)
	ex = runStudioAsk(t, w, info.Form, "resume the loop "+loopKey)
	if ex.Answer == nil || ex.Answer.Prepare == nil || ex.Answer.Prepare.Action != "resume" {
		t.Fatalf("expected resume proposal, got %+v", ex.Answer)
	}
	prepBody, _ = json.Marshal(ex.Answer.Prepare.PrepareBody)
	confBody, _ = json.Marshal(ex.Answer.Prepare.ConfirmBody)
	prepRec = w.request(http.MethodPost, ex.Answer.Prepare.PreparePath, string(prepBody), withForm(info.Form))
	prepReply = panelChangeReply{}
	if prepRec.Code != http.StatusOK || json.Unmarshal(prepRec.Body.Bytes(), &prepReply) != nil || prepReply.Preview == nil {
		t.Fatalf("prepare resume: %d %s", prepRec.Code, prepRec.Body)
	}
	confRec = w.request(http.MethodPost, ex.Answer.Prepare.ConfirmPath, string(confBody), withForm(prepReply.Preview.Form))
	confReply = panelChangeReply{}
	if confRec.Code != http.StatusOK || json.Unmarshal(confRec.Body.Bytes(), &confReply) != nil || confReply.Result == nil || confReply.Result.Outcome != "done" {
		t.Fatalf("confirm resume: %d %s", confRec.Code, confRec.Body)
	}
	if ctl, err := control.Load(stateDir); err != nil || ctl.Paused {
		t.Fatalf("loop still paused after resume confirm: paused=%v err=%v", ctl.Paused, err)
	}

	stub.text = fmt.Sprintf(`{"parts":[{"t":"Ready to set reserve."}],"cites":[],"prepare":{"kind":"account","action":"set_reserve","account":%q,"reservePercent":20}}`, hA)
	ex = runStudioAsk(t, w, info.Form, "set the reserve of "+hA+" to 20")
	if ex.Answer == nil || ex.Answer.Prepare == nil || ex.Answer.Prepare.Action != "set_account_reserve" {
		t.Fatalf("expected reserve proposal, got %+v", ex.Answer)
	}
	if res, err := accounts.LoadReserves(acctDir); err != nil || len(res.Reserves) != 0 {
		t.Fatalf("Ask turn must not mutate reserves: %+v err=%v", res, err)
	}
	prepBody, _ = json.Marshal(ex.Answer.Prepare.PrepareBody)
	confBody, _ = json.Marshal(ex.Answer.Prepare.ConfirmBody)
	prepRec = w.request(http.MethodPost, ex.Answer.Prepare.PreparePath, string(prepBody), withForm(info.Form))
	prepReply = panelChangeReply{}
	if prepRec.Code != http.StatusOK || json.Unmarshal(prepRec.Body.Bytes(), &prepReply) != nil || prepReply.Preview == nil {
		t.Fatalf("prepare reserve: %d %s", prepRec.Code, prepRec.Body)
	}
	confRec = w.request(http.MethodPost, ex.Answer.Prepare.ConfirmPath, string(confBody), withForm(prepReply.Preview.Form))
	confReply = panelChangeReply{}
	if confRec.Code != http.StatusOK || json.Unmarshal(confRec.Body.Bytes(), &confReply) != nil || confReply.Result == nil || confReply.Result.Outcome != "done" {
		t.Fatalf("confirm reserve: %d %s", confRec.Code, confRec.Body)
	}

	stub.text = `{"parts":[{"t":"Ready to link default route order."}],"cites":[],"prepare":{"kind":"account","action":"set_default_route_order","enabled":true}}`
	ex = runStudioAsk(t, w, info.Form, "enable default route order")
	if ex.Answer == nil || ex.Answer.Prepare == nil || ex.Answer.Prepare.Action != "set_default_route_order" {
		t.Fatalf("expected default route order proposal, got %+v", ex.Answer)
	}
	if rt, err := accounts.LoadRouting(acctDir); err != nil || rt.DefaultRouteOrder {
		t.Fatalf("Ask turn must not mutate account routing: %+v err=%v", rt, err)
	}
	prepBody, _ = json.Marshal(ex.Answer.Prepare.PrepareBody)
	confBody, _ = json.Marshal(ex.Answer.Prepare.ConfirmBody)
	prepRec = w.request(http.MethodPost, ex.Answer.Prepare.PreparePath, string(prepBody), withForm(info.Form))
	prepReply = panelChangeReply{}
	if prepRec.Code != http.StatusOK || json.Unmarshal(prepRec.Body.Bytes(), &prepReply) != nil || prepReply.Preview == nil {
		t.Fatalf("prepare default route order: %d %s", prepRec.Code, prepRec.Body)
	}
	confRec = w.request(http.MethodPost, ex.Answer.Prepare.ConfirmPath, string(confBody), withForm(prepReply.Preview.Form))
	confReply = panelChangeReply{}
	if confRec.Code != http.StatusOK || json.Unmarshal(confRec.Body.Bytes(), &confReply) != nil || confReply.Result == nil || confReply.Result.Outcome != "done" {
		t.Fatalf("confirm default route order: %d %s", confRec.Code, confRec.Body)
	}
	if rt, err := accounts.LoadRouting(acctDir); err != nil || !rt.DefaultRouteOrder {
		t.Fatalf("default route order not enabled after confirm: %+v err=%v", rt, err)
	}

	stub.text = fmt.Sprintf(`{"parts":[{"t":"Ready to pin loop to own routes."}],"cites":[],"prepare":{"kind":"loop","action":"set_route_pin","key":%q,"mode":"own"}}`, loopKey)
	ex = runStudioAsk(t, w, info.Form, "pin the loop "+loopKey+" to its own routes")
	if ex.Answer == nil || ex.Answer.Prepare == nil || ex.Answer.Prepare.Action != "own" {
		t.Fatalf("expected own route-pin proposal, got %+v", ex.Answer)
	}
	prepBody, _ = json.Marshal(ex.Answer.Prepare.PrepareBody)
	confBody, _ = json.Marshal(ex.Answer.Prepare.ConfirmBody)
	prepRec = w.request(http.MethodPost, ex.Answer.Prepare.PreparePath, string(prepBody), withForm(info.Form))
	prepReply = panelChangeReply{}
	if prepRec.Code != http.StatusOK || json.Unmarshal(prepRec.Body.Bytes(), &prepReply) != nil || prepReply.Preview == nil {
		t.Fatalf("prepare own: %d %s", prepRec.Code, prepRec.Body)
	}
	confRec = w.request(http.MethodPost, ex.Answer.Prepare.ConfirmPath, string(confBody), withForm(prepReply.Preview.Form))
	confReply = panelChangeReply{}
	if confRec.Code != http.StatusOK || json.Unmarshal(confRec.Body.Bytes(), &confReply) != nil || confReply.Result == nil || confReply.Result.Outcome != "done" {
		t.Fatalf("confirm own: %d %s", confRec.Code, confRec.Body)
	}
	if cfgAfter, err := config.Load(cfgPath); err != nil || cfgAfter.Loop.FollowsStandard() {
		t.Fatalf("loop still follows standard after own confirm: follows=%v err=%v", cfgAfter != nil && cfgAfter.Loop.FollowsStandard(), err)
	}
}

func TestStudioAskDropsInvalidProposalsAndBlocksRemote(t *testing.T) {
	w, _, _, _, _, _ := setupStudioAccountsFixture(t, true, true)
	stub := &studioAskScriptStub{}
	attachStudioAskStub(t, &w, true, stub)
	info := studioAskInfoOf(t, w)

	for _, tc := range []struct {
		name string
		raw  string
	}{
		{"unknown loop", `{"parts":[{"t":"Cannot pause."}],"cites":[],"prepare":{"kind":"loop","action":"pause","key":"l999999999999"}}`},
		{"unknown account", `{"parts":[{"t":"Cannot set reserve."}],"cites":[],"prepare":{"kind":"account","action":"set_account_reserve","account":"acct-missing","reservePercent":15}}`},
		{"disallowed grant", `{"parts":[{"t":"No card."}],"cites":[],"prepare":{"kind":"grant","action":"enroll"}}`},
		{"disallowed batch", `{"parts":[{"t":"No batch."}],"cites":[],"prepare":[{"kind":"account","action":"set_default_route_order","enabled":true}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stub.text = tc.raw
			ex := runStudioAsk(t, w, info.Form, "do "+tc.name)
			if ex.Answer == nil || ex.Answer.Prepare != nil {
				t.Fatalf("proposal must be dropped for %s: %+v", tc.name, ex.Answer)
			}
		})
	}

	dirWorld, _ := newStudioWorld(t, t.TempDir())
	attachStudioAskStub(t, &dirWorld, false, stub)
	if dirInfo := studioAskInfoOf(t, dirWorld); dirInfo.Ask != nil {
		t.Fatalf("studio-dir panel must not expose Ask: %+v", dirInfo.Ask)
	}
	if rec := dirWorld.request(http.MethodGet, studioAskPath, "", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("studio-dir panel Ask GET: %d, want 403", rec.Code)
	}

	rh := newRemoteHarness(t)
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		req := httptest.NewRequest(method, "https://"+remoteTestHost+"/api/v2/ask", nil)
		req.Host = remoteTestHost
		rec := httptest.NewRecorder()
		rh.rs.ServeHTTP(rec, req)
		if rec.Code != http.StatusSeeOther && rec.Code != http.StatusNotFound && rec.Code != http.StatusForbidden && rec.Code != http.StatusUnauthorized && rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("remote server %s /api/v2/ask = %d %s", method, rec.Code, rec.Body)
		}
	}
}

func TestStudioWeeklyRoomCountsOnlyTheAccountWideWeek(t *testing.T) {
	pct := func(v float64) *float64 { return &v }
	var snap studioSnapshot
	snap.Accounts.Items = []studioAccount{
		{ID: "claude-a", Windows: []studioWindow{
			{Name: "5h", Kind: "five_hour", RemainingPercent: pct(10)},
			{Name: "Week", Kind: "weekly", RemainingPercent: pct(60)},
			{Name: "Opus week", Kind: "other", RemainingPercent: pct(5)},
			{Name: "Sonnet week", Kind: "other", RemainingPercent: pct(4)},
			{Name: "Apps week", Kind: "other", RemainingPercent: pct(3)},
		}},
		{ID: "antigravity-a", Windows: []studioWindow{
			{Name: "Gemini week", Kind: "weekly", RemainingPercent: pct(70)},
			{Name: "Other week", Kind: "weekly", RemainingPercent: pct(2)},
		}},
		{ID: "claude-b", Windows: []studioWindow{{Name: "Opus week", Kind: "other", RemainingPercent: pct(1)}}},
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	room := studioWeeklyRoom(raw)
	if v := room["claude-a"]; v == nil || *v != 60 {
		t.Errorf("claude-a weekly room = %v, want 60 from the account-wide Week only", v)
	}
	if v := room["antigravity-a"]; v == nil || *v != 70 {
		t.Errorf("antigravity-a weekly room = %v, want 70 from Gemini week, not Other week", v)
	}
	if v, ok := room["claude-b"]; ok {
		t.Errorf("claude-b weekly room = %v, want none from a per-model week", *v)
	}
}
