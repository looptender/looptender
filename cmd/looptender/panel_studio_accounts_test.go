package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/accountuse"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
)

func TestStudioSnapshotAccountsRoutingAndReserves(t *testing.T) {
	failedAt := dockNow.Add(-5 * time.Minute)
	endedReset := dockNow.Add(-2 * time.Hour)
	r := dockReport{
		ReadAt:                   dockNow,
		Complete:                 true,
		accountDefaultRouteOrder: true,
		accountOrder:             []string{"h2", "h1"},
		accountReserves:          map[string]int{"h1": 25, "h2": 10},
		Loops: []dockLoop{
			{
				Key: "l000000000001", Name: "example-std", State: "supervising", Phrase: "Supervising",
				Provider: "claude-code", Can: []string{"pause", "stop"},
				Chain: dockChain{Availability: "available", Standard: true, Entries: []dockChainEntry{{ID: "primary"}, {ID: "r1"}}},
			},
			{
				Key: "l000000000002", Name: "example-own", State: "supervising", Phrase: "Supervising",
				Provider: "codex", Can: []string{"pause", "stop"},
				Chain: dockChain{Availability: "available", Standard: false, Entries: []dockChainEntry{{ID: "primary"}, {ID: "fb1"}}},
			},
			{
				Key: "l000000000003", Name: "example-none", State: "supervising", Phrase: "Supervising",
				Provider: "claude-code", Can: []string{"pause", "stop"},
				Chain: dockChain{Availability: "available", Standard: false, Entries: []dockChainEntry{{ID: "primary"}}},
			},
		},
		AccountUse: []accountuse.AccountUse{
			{
				Handle: "h1", Label: "claude-a", Provider: "claude-code", QuotaState: "reported", Freshness: "stale",
				FailedRefreshAt: &failedAt, FailedRefreshText: "The saved sign-in needs attention.",
				Windows: []accountuse.WindowUse{{Name: "5-hour", Kind: "short", UsedPercent: 100, RemainingPercent: 0, ResetsAt: &endedReset, Ended: true}},
				Entries: []accountuse.AccountRef{{Handle: "h1", Label: "claude-a"}},
			},
			{Handle: "h2", Label: "codex-b", Provider: "codex", QuotaState: "unavailable", Entries: []accountuse.AccountRef{{Handle: "h2", Label: "codex-b"}}},
		},
	}
	s := buildStudioSnapshot(r, "v0.5.0")
	if !s.Accounts.DefaultRouteOrder {
		t.Fatalf("DefaultRouteOrder = false, want true")
	}
	if len(s.Accounts.Items) != 2 || s.Accounts.Items[0].ID != "h2" || s.Accounts.Items[1].ID != "h1" {
		t.Fatalf("account order = %+v, want [h2, h1]", s.Accounts.Items)
	}
	if s.Accounts.Items[0].ReservePercent != 10 || s.Accounts.Items[1].ReservePercent != 25 {
		t.Fatalf("reserves = [%d, %d], want [10, 25]", s.Accounts.Items[0].ReservePercent, s.Accounts.Items[1].ReservePercent)
	}
	h1 := s.Accounts.Items[1]
	if h1.FailedRefreshAt == nil || !h1.FailedRefreshAt.Equal(failedAt) || h1.FailedRefreshText != "The saved sign-in needs attention." {
		t.Fatalf("h1 failed refresh = %v %q", h1.FailedRefreshAt, h1.FailedRefreshText)
	}
	if len(h1.Windows) != 1 || !h1.Windows[0].Ended {
		t.Fatalf("h1 ended window = %+v", h1.Windows)
	}
	if s.Loops[0].RouteMode != "standard" || !slices.Equal(s.Loops[0].RouteCan, []string{"own"}) {
		t.Fatalf("std loop: mode=%q can=%v", s.Loops[0].RouteMode, s.Loops[0].RouteCan)
	}
	if s.Loops[1].RouteMode != "own" || !slices.Equal(s.Loops[1].RouteCan, []string{"follow_standard"}) {
		t.Fatalf("own loop: mode=%q can=%v", s.Loops[1].RouteMode, s.Loops[1].RouteCan)
	}
	if s.Loops[2].RouteMode != "none" || !slices.Equal(s.Loops[2].RouteCan, []string{"follow_standard"}) {
		t.Fatalf("none loop: mode=%q can=%v", s.Loops[2].RouteMode, s.Loops[2].RouteCan)
	}
	if strings.Join(s.Loops[0].Can, ",") != "pause,stop" {
		t.Fatalf("schema-1 can changed unexpectedly: %v", s.Loops[0].Can)
	}
}

func setupStudioAccountsFixture(t *testing.T, allowChanges, person bool) (studioWorld, string, string, string, string, string) {
	t.Helper()
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")
	w, _ := newStudioWorld(t, "")
	w.h.changes.controlsOnly = !allowChanges
	w.h.changes.caller = ""
	w.h.changes.supervised = false
	w.h.changes.personSession = func(string) bool { return person }
	if !person {
		w.h.changes.caller = "thr_example_agent"
	}

	root := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	acctDir := filepath.Join(root, "accounts")
	cliA := filepath.Join(root, "claude-cli")
	cliB := filepath.Join(root, "codex-cli")
	dirA := filepath.Join(root, "claude-a")
	dirB := filepath.Join(root, "codex-b")
	workDir := filepath.Join(root, "work")
	for _, d := range []string{dirA, dirB, workDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{cliA, cliB} {
		if err := os.WriteFile(f, []byte("#!/bin/sh\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	var idA, idB string
	err := accounts.Update(acctDir, func(f *accounts.File) error {
		eA := accounts.NewEntry(*f, accounts.Entry{Label: "claude-a", Provider: "claude-code", Mode: "explicit_directory", Directory: dirA, CLI: cliA, Workdir: workDir}, "person", dockNow, []string{"HOME=/example"})
		eB := accounts.NewEntry(*f, accounts.Entry{Label: "codex-b", Provider: "codex", Mode: "explicit_directory", Directory: dirB, CLI: cliB, Workdir: workDir}, "person", dockNow, []string{"HOME=/example"})
		f.Entries = append(f.Entries, eA, eB)
		idA, idB = eA.ID, eB.ID
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	w.h.changes.reader.accountsDir = acctDir

	routesPath := filepath.Join(root, "routes.yaml")
	routesYAML := fmt.Sprintf(`version: 1
redundancy: {min_healthy: 1, span: provider}
probe: {every: 4h, ttl: 6h}
routes:
  - id: claude-headless
    provider: claude-code
    model: example-large
    group: claude-a-limit
    enter: headless
    account_dir: %s
    account: %s
  - id: unbound-route
    provider: claude-code
    model: example-small
    group: unbound-limit
    enter: same_conversation
  - id: codex-headless
    provider: codex
    model: example-codex
    group: codex-b-limit
    enter: headless
    account_dir: %s
    account: %s
`, dirA, idA, dirB, idB)
	if err := os.WriteFile(routesPath, []byte(routesYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LOOPTENDER_ROUTES_FILE", routesPath)

	loopDir := filepath.Join(root, "loop-std")
	stateDir := filepath.Join(loopDir, "state")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(loopDir, "looptender.yaml")
	cfgYAML := fmt.Sprintf(`version: 1
loop:
  name: example-follower
  routes: standard
  adapter: claude
  provider: claude-code
  group: primary-limit
  state_dir: %s
  prompt: "Keep going."
  claude:
    cli: %s
    workdir: %s
    model: example-primary
`, stateDir, cliA, workDir)
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := config.Load(cfgPath); err != nil {
		t.Fatal(err)
	}
	if err := control.Save(stateDir, control.File{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := state.Save(stateDir, state.File{ActiveTarget: "primary"}); err != nil {
		t.Fatal(err)
	}
	regDir := filepath.Join(root, "registry")
	if _, err := registry.Add(regDir, "example-follower", cfgPath, stateDir); err != nil {
		t.Fatal(err)
	}
	w.h.changes.registry = regDir
	w.h.changes.reader.directory = regDir
	w.h.changes.reader.forget()

	f, err := accounts.Load(acctDir)
	if err != nil {
		t.Fatal(err)
	}
	return w, acctDir, routesPath, f.Handle(idA), f.Handle(idB), cfgPath
}

func TestStudioAccountsDefaultOrderAndReorder(t *testing.T) {
	w, acctDir, routesPath, hA, hB, _ := setupStudioAccountsFixture(t, true, true)
	infoRec := w.request(http.MethodGet, studioAPIPrefix, "", nil)
	var info studioInfo
	if infoRec.Code != 200 || json.Unmarshal(infoRec.Body.Bytes(), &info) != nil || info.Changes != "all" || !info.Person {
		t.Fatalf("info: %d %s", infoRec.Code, infoRec.Body)
	}
	withForm := func(v string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(panelFormHeader, v) }
	}

	prep := w.request(http.MethodPost, studioAccountsPrefix+"prepare", `{"action":"set_default_route_order","enabled":true}`, withForm(info.Form))
	var reply panelChangeReply
	if prep.Code != 200 || json.Unmarshal(prep.Body.Bytes(), &reply) != nil || reply.Preview == nil {
		t.Fatalf("enable prepare: %d %s", prep.Code, prep.Body)
	}
	conf := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"set_default_route_order"}`, withForm(reply.Preview.Form))
	reply = panelChangeReply{}
	if conf.Code != 200 || json.Unmarshal(conf.Body.Bytes(), &reply) != nil || reply.Result == nil || reply.Result.Outcome != "done" {
		t.Fatalf("enable confirm: %d %s", conf.Code, conf.Body)
	}
	routing, err := accounts.LoadRouting(acctDir)
	if err != nil || !routing.DefaultRouteOrder {
		t.Fatalf("routing after enable: %+v err=%v", routing, err)
	}

	body := fmt.Sprintf(`{"action":"set_account_order","ids":[%q,%q]}`, hB, hA)
	prep = w.request(http.MethodPost, studioAccountsPrefix+"prepare", body, withForm(info.Form))
	reply = panelChangeReply{}
	if prep.Code != 200 || json.Unmarshal(prep.Body.Bytes(), &reply) != nil || reply.Preview == nil {
		t.Fatalf("cross-provider reorder prepare: %d %s", prep.Code, prep.Body)
	}
	if previewText := fmt.Sprintf("%+v", reply.Preview.Lines); !strings.Contains(previewText, "Moving an account across providers changes no route.") {
		t.Fatalf("moving a Codex account above a Claude Code account should move no route: %s", previewText)
	}

	f, err := accounts.Load(acctDir)
	if err != nil {
		t.Fatal(err)
	}
	var cli, workDir string
	for _, e := range f.Entries {
		if e.Provider == "claude-code" {
			cli, workDir = e.CLI, e.Workdir
		}
	}
	dirC := filepath.Join(t.TempDir(), "claude-c")
	if err := os.MkdirAll(dirC, 0o700); err != nil {
		t.Fatal(err)
	}
	var idC string
	if err := accounts.Update(acctDir, func(f *accounts.File) error {
		eC := accounts.NewEntry(*f, accounts.Entry{Label: "claude-c", Provider: "claude-code", Mode: "explicit_directory", Directory: dirC, CLI: cli, Workdir: workDir}, "person", dockNow, []string{"HOME=/example"})
		f.Entries = append(f.Entries, eC)
		idC = eC.ID
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(routesPath)
	if err != nil {
		t.Fatal(err)
	}
	extra := fmt.Sprintf(`  - id: claude-c-headless
    provider: claude-code
    model: example-medium
    group: claude-c-limit
    enter: headless
    account_dir: %s
    account: %s
`, dirC, idC)
	if err := os.WriteFile(routesPath, append(raw, []byte(extra)...), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err = accounts.Load(acctDir)
	if err != nil {
		t.Fatal(err)
	}
	hC := f.Handle(idC)
	w.h.changes.reader.forget()

	body = fmt.Sprintf(`{"action":"set_account_order","ids":[%q,%q,%q]}`, hB, hC, hA)
	prep = w.request(http.MethodPost, studioAccountsPrefix+"prepare", body, withForm(info.Form))
	reply = panelChangeReply{}
	if prep.Code != 200 || json.Unmarshal(prep.Body.Bytes(), &reply) != nil || reply.Preview == nil {
		t.Fatalf("reorder prepare: %d %s", prep.Code, prep.Body)
	}
	previewText := fmt.Sprintf("%+v", reply.Preview.Lines)
	if !strings.Contains(previewText, "claude-c-headless → unbound-route → codex-headless → claude-headless") {
		t.Fatalf("preview missing projected order: %s", previewText)
	}
	if !strings.Contains(previewText, "example-follower") {
		t.Fatalf("preview missing affected loop: %s", previewText)
	}
	reorderForm := reply.Preview.Form
	conf = w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"set_account_order"}`, withForm(reorderForm))
	reply = panelChangeReply{}
	if conf.Code != 200 || json.Unmarshal(conf.Body.Bytes(), &reply) != nil || reply.Result == nil || reply.Result.Outcome != "done" {
		t.Fatalf("reorder confirm: %d %s", conf.Code, conf.Body)
	}

	std, err := config.LoadRoutes(routesPath)
	if err != nil {
		t.Fatalf("LoadRoutes: %v", err)
	}
	gotIDs := []string{std.Routes[0].ID, std.Routes[1].ID, std.Routes[2].ID, std.Routes[3].ID}
	wantIDs := []string{"claude-c-headless", "unbound-route", "codex-headless", "claude-headless"}
	if !slices.Equal(gotIDs, wantIDs) {
		t.Fatalf("routes.yaml order = %v, want %v", gotIDs, wantIDs)
	}

	replay := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"set_account_order"}`, withForm(reorderForm))
	reply = panelChangeReply{}
	if replay.Code != 200 || json.Unmarshal(replay.Body.Bytes(), &reply) != nil || reply.Result == nil || reply.Result.Outcome != "review_again" {
		t.Fatalf("replay should review_again: %d %s", replay.Code, replay.Body)
	}
}

func TestStudioAccountsReserveSliderAndFailingControls(t *testing.T) {
	wPerson, acctDir, _, hA, _, _ := setupStudioAccountsFixture(t, true, true)
	infoRec := wPerson.request(http.MethodGet, studioAPIPrefix, "", nil)
	var info studioInfo
	_ = json.Unmarshal(infoRec.Body.Bytes(), &info)
	withForm := func(v string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(panelFormHeader, v) }
	}

	badRec := wPerson.request(http.MethodPost, studioAccountsPrefix+"prepare", fmt.Sprintf(`{"action":"set_account_reserve","account":%q,"reservePercent":17}`, hA), withForm(info.Form))
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("non-5-step reserve should 400: got %d", badRec.Code)
	}
	badRec = wPerson.request(http.MethodPost, studioAccountsPrefix+"prepare", fmt.Sprintf(`{"action":"set_account_reserve","account":%q,"reservePercent":55}`, hA), withForm(info.Form))
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("over-50 reserve should 400: got %d", badRec.Code)
	}

	wPerson.h.changes.personSession = func(string) bool { return false }
	wPerson.h.changes.caller = "thr_example_agent"
	prepRaise := wPerson.request(http.MethodPost, studioAccountsPrefix+"prepare", fmt.Sprintf(`{"action":"set_account_reserve","account":%q,"reservePercent":20}`, hA), withForm(info.Form))
	var reply panelChangeReply
	if prepRaise.Code != 200 || json.Unmarshal(prepRaise.Body.Bytes(), &reply) != nil || reply.Preview == nil {
		t.Fatalf("raise by agent should prepare: %d %s", prepRaise.Code, prepRaise.Body)
	}
	confRaise := wPerson.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"set_account_reserve"}`, withForm(reply.Preview.Form))
	reply = panelChangeReply{}
	if confRaise.Code != 200 || json.Unmarshal(confRaise.Body.Bytes(), &reply) != nil || reply.Result == nil || reply.Result.Outcome != "done" {
		t.Fatalf("raise by agent confirm: %d %s", confRaise.Code, confRaise.Body)
	}

	prepLowerAgent := wPerson.request(http.MethodPost, studioAccountsPrefix+"prepare", fmt.Sprintf(`{"action":"set_account_reserve","account":%q,"reservePercent":10}`, hA), withForm(info.Form))
	reply = panelChangeReply{}
	if prepLowerAgent.Code != 200 || json.Unmarshal(prepLowerAgent.Body.Bytes(), &reply) != nil || reply.Result == nil || reply.Result.Outcome != "refused" {
		t.Fatalf("lowering by agent must be refused: %d %s", prepLowerAgent.Code, prepLowerAgent.Body)
	}

	wPerson.h.changes.personSession = func(string) bool { return true }
	wPerson.h.changes.caller = ""
	prepLowerPerson := wPerson.request(http.MethodPost, studioAccountsPrefix+"prepare", fmt.Sprintf(`{"action":"set_account_reserve","account":%q,"reservePercent":10}`, hA), withForm(info.Form))
	reply = panelChangeReply{}
	if prepLowerPerson.Code != 200 || json.Unmarshal(prepLowerPerson.Body.Bytes(), &reply) != nil || reply.Preview == nil {
		t.Fatalf("lowering by person prepare: %d %s", prepLowerPerson.Code, prepLowerPerson.Body)
	}
	confLowerPerson := wPerson.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"set_account_reserve"}`, withForm(reply.Preview.Form))
	reply = panelChangeReply{}
	if confLowerPerson.Code != 200 || json.Unmarshal(confLowerPerson.Body.Bytes(), &reply) != nil || reply.Result == nil || reply.Result.Outcome != "done" {
		t.Fatalf("lowering by person confirm: %d %s", confLowerPerson.Code, confLowerPerson.Body)
	}

	rf, err := accounts.LoadReserves(acctDir)
	if err != nil {
		t.Fatalf("LoadReserves: %v", err)
	}
	f, _ := accounts.Load(acctDir)
	idA, _ := f.ByHandle(hA)
	if rf.Reserves[idA] != 10 {
		t.Fatalf("reserve = %d, want 10", rf.Reserves[idA])
	}

	wControls, _, _, hCtrlA, _, _ := setupStudioAccountsFixture(t, false, true)
	infoCtrlRec := wControls.request(http.MethodGet, studioAPIPrefix, "", nil)
	var infoCtrl studioInfo
	_ = json.Unmarshal(infoCtrlRec.Body.Bytes(), &infoCtrl)
	ctrlRec := wControls.request(http.MethodPost, studioAccountsPrefix+"prepare", fmt.Sprintf(`{"action":"set_account_reserve","account":%q,"reservePercent":15}`, hCtrlA), withForm(infoCtrl.Form))
	if ctrlRec.Code != http.StatusForbidden {
		t.Fatalf("controls-only panel must forbid account reserve changes: got %d", ctrlRec.Code)
	}
}

func TestStudioLoopRouteOwnAndFollowStandard(t *testing.T) {
	w, _, _, _, _, cfgPath := setupStudioAccountsFixture(t, true, true)
	infoRec := w.request(http.MethodGet, studioAPIPrefix, "", nil)
	var info studioInfo
	_ = json.Unmarshal(infoRec.Body.Bytes(), &info)
	snapRec := w.request(http.MethodGet, studioSnapshotPath, "", nil)
	var snap studioSnapshot
	if snapRec.Code != 200 || json.Unmarshal(snapRec.Body.Bytes(), &snap) != nil || len(snap.Loops) != 1 {
		t.Fatalf("snapshot: %d %s", snapRec.Code, snapRec.Body)
	}
	loopKey := snap.Loops[0].Key
	if snap.Loops[0].RouteMode != "standard" {
		t.Fatalf("initial routeMode = %q, want standard (loop=%+v)", snap.Loops[0].RouteMode, snap.Loops[0])
	}
	withForm := func(v string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(panelFormHeader, v) }
	}

	prepOwn := w.request(http.MethodPost, studioLoopsPrefix+loopKey+"/prepare", `{"action":"own"}`, withForm(info.Form))
	var reply panelChangeReply
	if prepOwn.Code != 200 || json.Unmarshal(prepOwn.Body.Bytes(), &reply) != nil || reply.Preview == nil {
		t.Fatalf("own prepare: %d %s", prepOwn.Code, prepOwn.Body)
	}
	confOwn := w.request(http.MethodPost, studioLoopsPrefix+loopKey+"/confirm", `{"action":"own"}`, withForm(reply.Preview.Form))
	reply = panelChangeReply{}
	if confOwn.Code != 200 || json.Unmarshal(confOwn.Body.Bytes(), &reply) != nil || reply.Result == nil || reply.Result.Outcome != "done" {
		t.Fatalf("own confirm: %d %s", confOwn.Code, confOwn.Body)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil || cfg.Loop.FollowsStandard() {
		t.Fatalf("expected own fallbacks after own: follows=%v err=%v", cfg != nil && cfg.Loop.FollowsStandard(), err)
	}

	prepFollow := w.request(http.MethodPost, studioLoopsPrefix+loopKey+"/prepare", `{"action":"follow_standard"}`, withForm(info.Form))
	reply = panelChangeReply{}
	if prepFollow.Code != 200 || json.Unmarshal(prepFollow.Body.Bytes(), &reply) != nil || reply.Preview == nil {
		t.Fatalf("follow_standard prepare: %d %s", prepFollow.Code, prepFollow.Body)
	}
	confFollow := w.request(http.MethodPost, studioLoopsPrefix+loopKey+"/confirm", `{"action":"follow_standard"}`, withForm(reply.Preview.Form))
	reply = panelChangeReply{}
	if confFollow.Code != 200 || json.Unmarshal(confFollow.Body.Bytes(), &reply) != nil || reply.Result == nil || reply.Result.Outcome != "done" {
		t.Fatalf("follow_standard confirm: %d %s", confFollow.Code, confFollow.Body)
	}
	cfg, err = config.Load(cfgPath)
	if err != nil || !cfg.Loop.FollowsStandard() {
		t.Fatalf("expected standard after follow_standard: follows=%v err=%v", cfg != nil && cfg.Loop.FollowsStandard(), err)
	}

	w.h.changes.personSession = func(string) bool { return false }
	refused := w.request(http.MethodPost, studioLoopsPrefix+loopKey+"/prepare", `{"action":"own"}`, withForm(info.Form))
	reply = panelChangeReply{}
	if refused.Code != 200 || json.Unmarshal(refused.Body.Bytes(), &reply) != nil || reply.Result == nil || reply.Result.Outcome != "refused" {
		t.Fatalf("non-person own must be refused: %d %s", refused.Code, refused.Body)
	}
	_ = time.Second
}

func TestStudioLoopRouteRefusesSupervisedAndOwningBBThread(t *testing.T) {
	w, _, _, hA, hB, cfgPath := setupStudioAccountsFixture(t, true, true)
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := control.Save(cfg.Loop.StateDir, control.File{Enabled: true, Ownership: &control.Ownership{ThreadID: "thr_example_owner", Generation: 1}}); err != nil {
		t.Fatal(err)
	}
	infoRec := w.request(http.MethodGet, studioAPIPrefix, "", nil)
	var info studioInfo
	_ = json.Unmarshal(infoRec.Body.Bytes(), &info)
	snapRec := w.request(http.MethodGet, studioSnapshotPath, "", nil)
	var snap studioSnapshot
	_ = json.Unmarshal(snapRec.Body.Bytes(), &snap)
	loopKey := snap.Loops[0].Key
	withForm := func(v string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(panelFormHeader, v) }
	}

	w.h.changes.supervised = true
	w.h.changes.caller = ""
	w.h.changes.personSession = func(string) bool { return true }
	for _, tc := range []struct {
		path string
		body string
	}{
		{studioLoopsPrefix + loopKey + "/prepare", `{"action":"own"}`},
		{studioAccountsPrefix + "prepare", `{"action":"set_default_route_order","enabled":true}`},
		{studioAccountsPrefix + "prepare", fmt.Sprintf(`{"action":"set_account_order","ids":[%q,%q]}`, hB, hA)},
	} {
		rec := w.request(http.MethodPost, tc.path, tc.body, withForm(info.Form))
		var reply panelChangeReply
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &reply) != nil || reply.Result == nil || reply.Result.Outcome != "refused" {
			t.Fatalf("supervised session must be refused on %s: %d %s", tc.path, rec.Code, rec.Body)
		}
	}

	w.h.changes.supervised = false
	w.h.changes.caller = "thr_example_owner"
	for _, tc := range []struct {
		path string
		body string
	}{
		{studioLoopsPrefix + loopKey + "/prepare", `{"action":"own"}`},
		{studioAccountsPrefix + "prepare", `{"action":"set_default_route_order","enabled":true}`},
		{studioAccountsPrefix + "prepare", fmt.Sprintf(`{"action":"set_account_order","ids":[%q,%q]}`, hB, hA)},
	} {
		rec := w.request(http.MethodPost, tc.path, tc.body, withForm(info.Form))
		var reply panelChangeReply
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &reply) != nil || reply.Result == nil || reply.Result.Outcome != "refused" {
			t.Fatalf("owning BB thread must be refused on %s: %d %s", tc.path, rec.Code, rec.Body)
		}
	}

	w.h.changes.caller = ""
	w.h.changes.supervised = false
	w.h.changes.personSession = func(string) bool { return true }
	prep := w.request(http.MethodPost, studioLoopsPrefix+loopKey+"/prepare", `{"action":"own"}`, withForm(info.Form))
	var reply panelChangeReply
	if prep.Code != 200 || json.Unmarshal(prep.Body.Bytes(), &reply) != nil || reply.Preview == nil {
		t.Fatalf("person prepare: %d %s", prep.Code, prep.Body)
	}
	w.h.changes.supervised = true
	conf := w.request(http.MethodPost, studioLoopsPrefix+loopKey+"/confirm", `{"action":"own"}`, withForm(reply.Preview.Form))
	reply = panelChangeReply{}
	if conf.Code != 200 || json.Unmarshal(conf.Body.Bytes(), &reply) != nil || reply.Result == nil || reply.Result.Outcome != "refused" {
		t.Fatalf("supervised confirm must be refused: %d %s", conf.Code, conf.Body)
	}
}

func TestStudioAccountsRefusesCorruptStandardRoutesAndCatalogDrift(t *testing.T) {
	w, acctDir, routesPath, hA, hB, _ := setupStudioAccountsFixture(t, true, true)
	infoRec := w.request(http.MethodGet, studioAPIPrefix, "", nil)
	var info studioInfo
	_ = json.Unmarshal(infoRec.Body.Bytes(), &info)
	withForm := func(v string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(panelFormHeader, v) }
	}

	if rec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", `{"action":"set_default_route_order","enabled":true}`, withForm("wrong-csrf")); rec.Code != http.StatusForbidden {
		t.Fatalf("wrong CSRF header should 403: got %d", rec.Code)
	}
	if rec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", fmt.Sprintf(`{"action":"set_account_reserve","account":%q,"reservePercent":-5}`, hA), withForm(info.Form)); rec.Code != http.StatusBadRequest {
		t.Fatalf("negative reserve should 400: got %d", rec.Code)
	}

	origRoutes, err := os.ReadFile(routesPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(routesPath, []byte("version: [broken\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", `{"action":"set_default_route_order","enabled":true}`, withForm(info.Form))
	var reply panelChangeReply
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &reply) != nil || reply.Result == nil || reply.Result.Outcome != "refused" {
		t.Fatalf("corrupt routes.yaml must refuse enable: %d %s", rec.Code, rec.Body)
	}
	if err := os.WriteFile(routesPath, origRoutes, 0o600); err != nil {
		t.Fatal(err)
	}

	person := accounts.ReserveChanger{By: "person", Caller: "person", Via: "panel"}
	if _, _, err := accounts.SetDefaultRouteOrder(acctDir, true, person, dockNow); err != nil {
		t.Fatal(err)
	}
	prep := w.request(http.MethodPost, studioAccountsPrefix+"prepare", fmt.Sprintf(`{"action":"set_account_order","ids":[%q,%q]}`, hB, hA), withForm(info.Form))
	reply = panelChangeReply{}
	if prep.Code != 200 || json.Unmarshal(prep.Body.Bytes(), &reply) != nil || reply.Preview == nil {
		t.Fatalf("reorder prepare: %d %s", prep.Code, prep.Body)
	}
	mismatch := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"set_default_route_order"}`, withForm(reply.Preview.Form))
	var mmReply panelChangeReply
	if mismatch.Code != 200 || json.Unmarshal(mismatch.Body.Bytes(), &mmReply) != nil || mmReply.Result == nil || mmReply.Result.Outcome != "review_again" {
		t.Fatalf("mismatched action confirm should review_again: %d %s", mismatch.Code, mismatch.Body)
	}

	prep = w.request(http.MethodPost, studioAccountsPrefix+"prepare", fmt.Sprintf(`{"action":"set_account_order","ids":[%q,%q]}`, hB, hA), withForm(info.Form))
	reply = panelChangeReply{}
	if prep.Code != 200 || json.Unmarshal(prep.Body.Bytes(), &reply) != nil || reply.Preview == nil {
		t.Fatalf("reorder prepare 2: %d %s", prep.Code, prep.Body)
	}
	if err := accounts.Update(acctDir, func(f *accounts.File) error {
		f.Entries = f.Entries[:1]
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	conf := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"set_account_order"}`, withForm(reply.Preview.Form))
	reply = panelChangeReply{}
	if conf.Code != 200 || json.Unmarshal(conf.Body.Bytes(), &reply) != nil || reply.Result == nil || reply.Result.Outcome != "review_again" {
		t.Fatalf("catalog drift before confirm must review_again: %d %s", conf.Code, conf.Body)
	}
	afterRoutes, err := os.ReadFile(routesPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(afterRoutes) != string(origRoutes) {
		t.Fatalf("routes.yaml was mutated despite catalog drift")
	}
}

func TestStudioNonPersonRefusalsExplainReasonWithoutLeakingThreadID(t *testing.T) {
	secretThread := "thr_example_secret"
	withForm := func(v string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(panelFormHeader, v) }
	}

	wCtrlBB, _, _, hA, hB, _ := setupStudioAccountsFixture(t, false, false)
	wCtrlBB.h.changes.caller = secretThread
	var info studioInfo
	infoRec := wCtrlBB.request(http.MethodGet, studioAPIPrefix, "", nil)
	if infoRec.Code != http.StatusOK || json.Unmarshal(infoRec.Body.Bytes(), &info) != nil {
		t.Fatalf("info: %d %s", infoRec.Code, infoRec.Body)
	}
	if info.Person {
		t.Fatalf("expected person=false for BB thread panel, got true")
	}
	if !strings.Contains(info.NonPersonReason, "BB thread") || !strings.Contains(info.NonPersonReason, "Finder") || strings.Contains(info.NonPersonReason, secretThread) {
		t.Fatalf("unexpected nonPersonReason: %q", info.NonPersonReason)
	}
	snapRec := wCtrlBB.request(http.MethodGet, studioSnapshotPath, "", nil)
	var snap studioSnapshot
	if snapRec.Code != http.StatusOK || json.Unmarshal(snapRec.Body.Bytes(), &snap) != nil || len(snap.Loops) != 1 {
		t.Fatalf("snapshot: %d %s", snapRec.Code, snapRec.Body)
	}
	loopKey := snap.Loops[0].Key
	for _, tc := range []struct {
		path string
		body string
	}{
		{studioAccountsPrefix + "prepare", `{"action":"set_default_route_order","enabled":true}`},
		{studioAccountsPrefix + "confirm", `{"action":"set_default_route_order"}`},
		{studioLoopsPrefix + loopKey + "/prepare", `{"action":"own"}`},
		{studioLoopsPrefix + loopKey + "/confirm", `{"action":"own"}`},
	} {
		rec := wCtrlBB.request(http.MethodPost, tc.path, tc.body, withForm(info.Form))
		body := rec.Body.String()
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s: status = %d, want 403 (%s)", tc.path, rec.Code, body)
		}
		if !strings.HasPrefix(body, "refused:") || !strings.Contains(body, "BB thread") || !strings.Contains(body, "Finder") || strings.Contains(body, secretThread) {
			t.Fatalf("%s: unexpected refusal body: %q", tc.path, body)
		}
	}

	wCtrlPerson, _, _, _, _, _ := setupStudioAccountsFixture(t, false, true)
	infoRec = wCtrlPerson.request(http.MethodGet, studioAPIPrefix, "", nil)
	info = studioInfo{}
	_ = json.Unmarshal(infoRec.Body.Bytes(), &info)
	if !info.Person || info.NonPersonReason != "" {
		t.Fatalf("expected person=true and empty nonPersonReason: %+v", info)
	}
	ctrlPersonRec := wCtrlPerson.request(http.MethodPost, studioAccountsPrefix+"prepare", `{"action":"set_default_route_order","enabled":true}`, withForm(info.Form))
	if ctrlPersonRec.Code != http.StatusForbidden || !strings.Contains(ctrlPersonRec.Body.String(), "--allow-changes") || strings.Contains(ctrlPersonRec.Body.String(), "BB thread") {
		t.Fatalf("controls-only person refusal = %d %q", ctrlPersonRec.Code, ctrlPersonRec.Body.String())
	}

	wFullBB, _, _, hFullA, hFullB, _ := setupStudioAccountsFixture(t, true, false)
	wFullBB.h.changes.caller = secretThread
	infoRec = wFullBB.request(http.MethodGet, studioAPIPrefix, "", nil)
	info = studioInfo{}
	_ = json.Unmarshal(infoRec.Body.Bytes(), &info)
	snapRec = wFullBB.request(http.MethodGet, studioSnapshotPath, "", nil)
	snap = studioSnapshot{}
	_ = json.Unmarshal(snapRec.Body.Bytes(), &snap)
	fullLoopKey := snap.Loops[0].Key
	for _, tc := range []struct {
		path string
		body string
	}{
		{studioAccountsPrefix + "prepare", `{"action":"set_default_route_order","enabled":true}`},
		{studioAccountsPrefix + "prepare", fmt.Sprintf(`{"action":"set_account_order","ids":[%q,%q]}`, hFullB, hFullA)},
		{studioLoopsPrefix + fullLoopKey + "/prepare", `{"action":"own"}`},
	} {
		rec := wFullBB.request(http.MethodPost, tc.path, tc.body, withForm(info.Form))
		var reply panelChangeReply
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &reply) != nil || reply.Result == nil || reply.Result.Outcome != "refused" {
			t.Fatalf("%s: got %d %s", tc.path, rec.Code, rec.Body)
		}
		text := reply.Result.Text
		if !strings.Contains(text, "BB thread") || !strings.Contains(text, "Finder") || strings.Contains(text, secretThread) {
			t.Fatalf("%s: unexpected refusal text: %q", tc.path, text)
		}
	}

	wFullBB.h.changes = nil
	roRec := wFullBB.request(http.MethodPost, studioAccountsPrefix+"prepare", `{"action":"set_default_route_order","enabled":true}`, withForm(info.Form))
	if roRec.Code != http.StatusForbidden || !strings.Contains(roRec.Body.String(), "read-only") || strings.Contains(roRec.Body.String(), secretThread) {
		t.Fatalf("read-only refusal = %d %q", roRec.Code, roRec.Body.String())
	}
	_, _ = hA, hB
}

func TestStudioAccountsReserveStaleConfirmCannotOverwriteNewerValue(t *testing.T) {
	w, acctDir, _, hA, _, _ := setupStudioAccountsFixture(t, true, true)
	infoRec := w.request(http.MethodGet, studioAPIPrefix, "", nil)
	var info studioInfo
	_ = json.Unmarshal(infoRec.Body.Bytes(), &info)
	withForm := func(v string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(panelFormHeader, v) }
	}
	prepare := func(pct int) string {
		t.Helper()
		rec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", fmt.Sprintf(`{"action":"set_account_reserve","account":%q,"reservePercent":%d}`, hA, pct), withForm(info.Form))
		var reply panelChangeReply
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &reply) != nil || reply.Preview == nil {
			t.Fatalf("prepare %d: %d %s", pct, rec.Code, rec.Body)
		}
		return reply.Preview.Form
	}
	confirm := func(form string) string {
		t.Helper()
		rec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"set_account_reserve"}`, withForm(form))
		var reply panelChangeReply
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &reply) != nil || reply.Result == nil {
			t.Fatalf("confirm: %d %s", rec.Code, rec.Body)
		}
		return reply.Result.Outcome
	}

	older := prepare(30)
	newer := prepare(40)
	if got := confirm(newer); got != "done" {
		t.Fatalf("newer confirm = %q, want done", got)
	}
	if got := confirm(older); got != "review_again" {
		t.Fatalf("stale confirm = %q, want review_again", got)
	}
	rf, err := accounts.LoadReserves(acctDir)
	if err != nil {
		t.Fatalf("LoadReserves: %v", err)
	}
	f, _ := accounts.Load(acctDir)
	idA, _ := f.ByHandle(hA)
	if rf.Reserves[idA] != 40 {
		t.Fatalf("reserve = %d, want 40", rf.Reserves[idA])
	}
	if n := len(rf.History); n != 1 {
		t.Fatalf("history len = %d, want 1", n)
	}
}
