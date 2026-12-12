//go:build darwin || linux

package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/router/login"
)

type switchingAddWorld struct {
	t    *testing.T
	h    *claudeRouterHarness
	w    studioWorld
	form string
}

func newSwitchingAddWorld(t *testing.T) (*switchingAddWorld, string) {
	main := claudeSub{id: "0123456789abcdef0123456789abcdef", label: "main", account: "11111111-2222-4333-8444-555555555555", token: "sk-ant-oat01-fictional-main"}
	spare := claudeSub{id: "fedcba9876543210fedcba9876543210", label: "spare", account: "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee", token: "sk-ant-oat01-fictional-spare"}
	h := newClaudeRouterHarness(t, main, spare)
	userHome := t.TempDir()
	if err := os.MkdirAll(filepath.Join(userHome, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	cli := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(cli, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := accounts.Update(h.accountsDir, func(f *accounts.File) error {
		for i := range f.Entries {
			f.Entries[i].CLI = cli
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	newFakeRouterLaunchd(t, h)
	prevManaged, prevEnviron := accounts.ClaudeManagedSettings, routerSwitchingEnviron
	accounts.ClaudeManagedSettings = func() []string { return nil }
	routerSwitchingEnviron = func() []string { return []string{"PATH=/usr/bin:/bin"} }
	t.Cleanup(func() { accounts.ClaudeManagedSettings, routerSwitchingEnviron = prevManaged, prevEnviron })
	w, _ := newStudioWorld(t, "")
	w.h.changes.controlsOnly = false
	w.h.changes.caller = ""
	w.h.changes.supervised = false
	w.h.changes.personSession = func(string) bool { return true }
	w.h.changes.reader.routerDir = h.routerDir
	w.h.changes.reader.accountsDir = h.accountsDir
	t.Setenv("HOME", userHome)
	rec := w.request(http.MethodGet, studioAPIPrefix, "", nil)
	var info studioInfo
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &info) != nil || !info.Person {
		t.Fatalf("info: %d %s", rec.Code, rec.Body)
	}
	return &switchingAddWorld{t: t, h: h, w: w, form: info.Form}, cli
}

func (s *switchingAddWorld) post(step, body, form string) (int, panelChangeReply) {
	s.t.Helper()
	rec := s.w.request(http.MethodPost, studioAccountsPrefix+step, body, func(r *http.Request) { r.Header.Set(panelFormHeader, form) })
	var reply panelChangeReply
	if rec.Code == 200 && json.Unmarshal(rec.Body.Bytes(), &reply) != nil {
		s.t.Fatalf("%s: %s", step, rec.Body)
	}
	return rec.Code, reply
}

func (s *switchingAddWorld) prepare(body string) panelChangeReply {
	s.t.Helper()
	code, r := s.post("prepare", body, s.form)
	if code != 200 {
		s.t.Fatalf("prepare %s: %d", body, code)
	}
	return r
}

func (s *switchingAddWorld) confirm(action, form string) panelResult {
	s.t.Helper()
	code, r := s.post("confirm", `{"action":"`+action+`"}`, form)
	if code != 200 || r.Result == nil {
		s.t.Fatalf("confirm %s: %d %+v", action, code, r)
	}
	return *r.Result
}

func (s *switchingAddWorld) switchOn() panelChangeReply {
	return s.prepare(`{"action":"set_subscription_switching","enabled":true}`)
}

func (s *switchingAddWorld) catalog() accounts.File {
	s.t.Helper()
	f, err := accounts.Load(s.h.accountsDir)
	if err != nil {
		s.t.Fatal(err)
	}
	return f
}

func TestStudioSwitchingAddsTheDefaultLogin(t *testing.T) {
	s, cli := newSwitchingAddWorld(t)
	addBody := func(label string) string {
		return `{"action":"add_default_login","label":` + strconv.Quote(label) + `}`
	}

	sw := routerSwitchingSummary(t.Context(), s.h.routerDir, s.h.accountsDir)
	if sw == nil || sw.Text != "Off · 1 step left: name the default login" {
		t.Fatalf("summary: %+v", sw)
	}
	r := s.switchOn()
	if r.Result == nil || r.Result.Outcome != "needs_default_login" || strings.Contains(r.Result.Text, "`") {
		t.Fatalf("turning on without the default login: %+v", r)
	}
	if want := "Switching moves a session to another subscription at its limit, and back again. Each Claude login needs a name in Accounts for that, and the login the claude command uses by default on this computer has none yet."; r.Result.Text != want {
		t.Fatalf("why line = %q, want %q", r.Result.Text, want)
	}
	for _, gone := range []string{"no home to come back to", "from the switch", "Nothing was changed"} {
		if strings.Contains(r.Result.Text, gone) {
			t.Fatalf("why line still says %q: %q", gone, r.Result.Text)
		}
	}
	if len(r.Result.Lines) != 2 || r.Result.Lines[0] != "Login folder: "+filepath.Join(os.Getenv("HOME"), ".claude") || !strings.HasPrefix(r.Result.Lines[1], "Not compared with the accounts already listed") {
		t.Fatalf("lines = %q", r.Result.Lines)
	}

	s.w.h.changes.personSession = func(string) bool { return false }
	s.w.h.changes.caller = "thr_example_agent"
	if r := s.prepare(addBody("Example default")); r.Result == nil || r.Result.Outcome != "refused" {
		t.Fatalf("a non-person session was not refused: %+v", r)
	}
	s.w.h.changes.caller = ""
	s.w.h.changes.personSession = func(string) bool { return true }
	t.Setenv("BB_THREAD_ID", "thr_example_agent")
	if r := s.prepare(addBody("Example default")); r.Result == nil || r.Result.Outcome != "refused" {
		t.Fatalf("a panel inside a BB thread was not refused: %+v", r)
	}
	if text, outcome := routerSwitchingAddApply(t.Context(), s.h.routerDir, s.h.accountsDir, routerNeedDefaultLogin, "Example default", ""); outcome != "refused" {
		t.Fatalf("apply inside a BB thread: %s %s", outcome, text)
	}
	t.Setenv("BB_THREAD_ID", "")
	if code, _ := s.post("prepare", `{"action":"add_default_login"}`, s.form); code != http.StatusBadRequest {
		t.Fatalf("a request with no name: %d", code)
	}
	if code, _ := s.post("prepare", `{"action":"set_subscription_switching","enabled":true,"label":"x"}`, s.form); code != http.StatusBadRequest {
		t.Fatalf("a name on another action: %d", code)
	}
	if r := s.prepare(addBody("main")); r.Result == nil || r.Result.Outcome != "name_refused" || !strings.Contains(r.Result.Text, "already named") {
		t.Fatalf("a taken name: %+v", r)
	}
	if n := len(s.catalog().Entries); n != 2 {
		t.Fatalf("refusals changed the catalog: %d entries", n)
	}

	stale := s.prepare(addBody("Example default"))
	if stale.Preview == nil {
		t.Fatalf("no review: %+v", stale.Result)
	}
	text := strings.Join(dockLineTexts(stale.Preview.Lines), " ")
	for _, want := range []string{"Example default", "selection inherited", "Reads no credential", cli, "taken from main", "Switching stays off"} {
		if !strings.Contains(text, want) {
			t.Fatalf("review lacks %q: %s", want, text)
		}
	}
	if err := writePrivateJSON(filepath.Join(s.h.routerDir, routerStateFileName), routerStateFile{Accounts: []string{s.h.subs[0].id, s.h.subs[1].id}}); err != nil {
		t.Fatal(err)
	}
	if r := s.confirm("add_default_login", stale.Preview.Form); r.Outcome != "review_again" {
		t.Fatalf("confirm after the router's set changed: %+v", r)
	}
	if n := len(s.catalog().Entries); n != 2 {
		t.Fatalf("a stale review changed the catalog: %d entries", n)
	}

	r = s.prepare(addBody("Example default"))
	if r.Preview == nil || !strings.Contains(strings.Join(dockLineTexts(r.Preview.Lines), " "), "Adds it to the router's set") {
		t.Fatalf("review with a router set: %+v", r)
	}
	if res := s.confirm("add_default_login", r.Preview.Form); res.Outcome != "done" {
		t.Fatalf("confirm: %+v", res)
	}
	var added *accounts.Entry
	for _, e := range s.catalog().Entries {
		if e.Label == "Example default" {
			added = &e
		}
	}
	if added == nil || added.Provider != login.ProviderClaude || added.Mode != "inherited" || added.Directory != "" || added.CLI != cli || added.UpdatedBy != "" {
		t.Fatalf("added entry: %+v", added)
	}
	st, err := readRouterState(s.h.routerDir)
	if err != nil || !routerInSet(st.Accounts, added.ID) || st.Enabled {
		t.Fatalf("router state after adding: %+v %v", st, err)
	}
	if r := s.switchOn(); r.Preview == nil || !strings.Contains(strings.Join(dockLineTexts(r.Preview.Lines), " "), "First installs the router service") {
		t.Fatalf("turning on after adding the default login: %+v", r)
	}
	if r := s.prepare(addBody("Example second")); r.Result == nil || r.Result.Outcome != "refused" || !strings.Contains(r.Result.Text, "no longer needs") {
		t.Fatalf("adding the default login twice: %+v", r)
	}
}

func TestStudioSwitchingAddsTheDefaultLoginToTheRoutersSet(t *testing.T) {
	s, cli := newSwitchingAddWorld(t)
	work := s.catalog().Entries[0].Workdir
	if err := accounts.Update(s.h.accountsDir, func(f *accounts.File) error {
		e := accounts.NewEntry(*f, accounts.Entry{Label: "Example default", Provider: login.ProviderClaude, Mode: "inherited", CLI: cli, Workdir: work}, "", s.w.h.changes.now(), nil)
		f.Entries = append(f.Entries, e)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := writePrivateJSON(filepath.Join(s.h.routerDir, routerStateFileName), routerStateFile{Accounts: []string{s.h.subs[0].id, s.h.subs[1].id}}); err != nil {
		t.Fatal(err)
	}
	if r := s.switchOn(); r.Result == nil || r.Result.Outcome != "needs_router_set" || strings.Contains(r.Result.Text, "`") || !strings.Contains(r.Result.Text, "Example default") {
		t.Fatalf("turning on with the default login outside the set: %+v", r)
	}
	if sw := routerSwitchingSummary(t.Context(), s.h.routerDir, s.h.accountsDir); sw == nil || sw.Text != "Off · 1 step left: add Example default to the router's set" {
		t.Fatalf("summary outside the set: %+v", sw)
	}
	r := s.prepare(`{"action":"add_to_router_set"}`)
	if r.Preview == nil || !strings.Contains(strings.Join(dockLineTexts(r.Preview.Lines), " "), "Adds Example default to the router's set") {
		t.Fatalf("review: %+v", r)
	}
	if res := s.confirm("add_to_router_set", r.Preview.Form); res.Outcome != "done" {
		t.Fatalf("confirm: %+v", res)
	}
	if r := s.switchOn(); r.Preview == nil {
		t.Fatalf("turning on after adding to the set: %+v", r.Result)
	}
	if n := len(s.catalog().Entries); n != 3 {
		t.Fatalf("adding to the set changed the catalog: %d entries", n)
	}
}

func (s *switchingAddWorld) removeAccount(id string) {
	s.t.Helper()
	if err := accounts.Update(s.h.accountsDir, func(f *accounts.File) error {
		kept := f.Entries[:0]
		for _, e := range f.Entries {
			if e.ID != id {
				kept = append(kept, e)
			}
		}
		f.Entries = kept
		return nil
	}); err != nil {
		s.t.Fatal(err)
	}
}

func TestStudioSwitchingCountsTheDefaultLoginBeforeRefusing(t *testing.T) {
	s, cli := newSwitchingAddWorld(t)
	s.removeAccount(s.h.subs[1].id)
	if r := s.switchOn(); r.Result == nil || r.Result.Outcome != "needs_default_login" {
		t.Fatalf("one subscription without the default login: %+v", r)
	}
	if err := writePrivateJSON(filepath.Join(s.h.routerDir, routerStateFileName), routerStateFile{Accounts: []string{s.h.subs[0].id}}); err != nil {
		t.Fatal(err)
	}
	if r := s.switchOn(); r.Result == nil || r.Result.Outcome != "needs_default_login" {
		t.Fatalf("a set of one without the default login: %+v", r)
	}
	work := s.catalog().Entries[0].Workdir
	if err := accounts.Update(s.h.accountsDir, func(f *accounts.File) error {
		f.Entries = append(f.Entries, accounts.NewEntry(*f, accounts.Entry{Label: "Example default", Provider: login.ProviderClaude, Mode: "inherited", CLI: cli, Workdir: work}, "", s.w.h.changes.now(), nil))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if r := s.switchOn(); r.Result == nil || r.Result.Outcome != "needs_router_set" {
		t.Fatalf("a set of one with the default-login account outside it: %+v", r)
	}
	r := s.prepare(`{"action":"add_to_router_set"}`)
	if r.Preview == nil {
		t.Fatalf("review: %+v", r.Result)
	}
	if res := s.confirm("add_to_router_set", r.Preview.Form); res.Outcome != "done" {
		t.Fatalf("confirm: %+v", res)
	}
	if r := s.switchOn(); r.Preview == nil {
		t.Fatalf("turning on with two in the set: %+v", r.Result)
	}
	s.removeAccount(s.h.subs[0].id)
	if r := s.switchOn(); r.Result == nil || r.Result.Outcome != "refused" || !strings.Contains(r.Result.Text, "at least two") {
		t.Fatalf("the default login alone: %+v", r)
	}
}

func TestStudioSwitchingRefusesADefaultLoginChosenElsewhere(t *testing.T) {
	s, _ := newSwitchingAddWorld(t)
	addBody := `{"action":"add_default_login","label":"Example default"}`
	home, _ := os.UserHomeDir()
	settings := filepath.Join(home, ".claude", "settings.json")
	if err := os.WriteFile(settings, []byte(`{"apiKeyHelper":"example-helper","model":"example"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	r := s.prepare(addBody)
	if r.Result == nil || r.Result.Outcome != "refused" || !strings.Contains(r.Result.Text, "apiKeyHelper") || strings.Contains(r.Result.Text, "example-helper") {
		t.Fatalf("a settings helper: %+v", r)
	}
	if err := os.Remove(settings); err != nil {
		t.Fatal(err)
	}
	routerSwitchingEnviron = func() []string { return []string{"PATH=/usr/bin:/bin", "CLAUDE_CODE_OAUTH_TOKEN=example-secret"} }
	r = s.prepare(addBody)
	if r.Result == nil || r.Result.Outcome != "refused" || !strings.Contains(r.Result.Text, "CLAUDE_CODE_OAUTH_TOKEN") || strings.Contains(r.Result.Text, "example-secret") {
		t.Fatalf("a token variable: %+v", r)
	}
	if n := len(s.catalog().Entries); n != 2 {
		t.Fatalf("a refusal changed the catalog: %d entries", n)
	}
	routerSwitchingEnviron = func() []string { return []string{"PATH=/usr/bin:/bin"} }
	if r := s.prepare(addBody); r.Preview == nil {
		t.Fatalf("with neither: %+v", r.Result)
	}
}

func TestStudioSwitchingAddAsksForANewReviewWhenAnythingChanges(t *testing.T) {
	s, cli := newSwitchingAddWorld(t)
	prepared := func() string {
		t.Helper()
		_, _, refusal, key := routerSwitchingAddPrepare(t.Context(), s.h.routerDir, s.h.accountsDir, routerNeedDefaultLogin, "Example default")
		if refusal != "" {
			t.Fatal(refusal)
		}
		return key
	}
	stale := func(what string, label, key string) {
		t.Helper()
		if text, outcome := routerSwitchingAddApply(t.Context(), s.h.routerDir, s.h.accountsDir, routerNeedDefaultLogin, label, key); outcome != "review_again" {
			t.Fatalf("%s: %s %s", what, outcome, text)
		}
		if n := len(s.catalog().Entries); n != 2 && what != "catalog" || n != 3 && what == "catalog" {
			t.Fatalf("%s changed the catalog: %d entries", what, n)
		}
	}
	stale("name", "Example other", prepared())

	key := prepared()
	other := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(other, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := accounts.Update(s.h.accountsDir, func(f *accounts.File) error {
		for i := range f.Entries {
			f.Entries[i].CLI = other
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	stale("program", "Example default", key)

	key = prepared()
	if err := accounts.Update(s.h.accountsDir, func(f *accounts.File) error {
		f.Entries = append(f.Entries, accounts.NewEntry(*f, accounts.Entry{Label: "Example codex", Provider: "codex", Mode: "inherited", CLI: cli, Workdir: f.Entries[0].Workdir}, "", s.w.h.changes.now(), nil))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	stale("catalog", "Example default", key)
}

func TestStudioSwitchingAddSaysWhenTheSetCouldNotBeWritten(t *testing.T) {
	s, _ := newSwitchingAddWorld(t)
	if err := writePrivateJSON(filepath.Join(s.h.routerDir, routerStateFileName), routerStateFile{Accounts: []string{s.h.subs[0].id, s.h.subs[1].id}}); err != nil {
		t.Fatal(err)
	}
	_, _, refusal, key := routerSwitchingAddPrepare(t.Context(), s.h.routerDir, s.h.accountsDir, routerNeedDefaultLogin, "Example default")
	if refusal != "" {
		t.Fatal(refusal)
	}
	prev := routerSetWrite
	routerSetWrite = func(string, any) error { return os.ErrPermission }
	text, outcome := routerSwitchingAddApply(t.Context(), s.h.routerDir, s.h.accountsDir, routerNeedDefaultLogin, "Example default", key)
	routerSetWrite = prev
	if outcome != "added_not_in_set" || !strings.Contains(text, "could not be added to the router's set") {
		t.Fatalf("a failed set write: %s %s", outcome, text)
	}
	if n := len(s.catalog().Entries); n != 3 {
		t.Fatalf("the account was not added: %d entries", n)
	}
	if r := s.switchOn(); r.Result == nil || r.Result.Outcome != "needs_router_set" {
		t.Fatalf("after a failed set write: %+v", r)
	}
}
