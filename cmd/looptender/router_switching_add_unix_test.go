//go:build darwin || linux

package main

import (
	"encoding/json"
	"errors"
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
	if want := "Which account is the default claude login?"; r.Result.Text != want {
		t.Fatalf("why line = %q, want %q", r.Result.Text, want)
	}
	for _, gone := range []string{"no home to come back to", "from the switch", "Nothing was changed"} {
		if strings.Contains(r.Result.Text, gone) {
			t.Fatalf("why line still says %q: %q", gone, r.Result.Text)
		}
	}
	if len(r.Result.Lines) != 2 || r.Result.Lines[0] != "Login folder: "+filepath.Join(os.Getenv("HOME"), ".claude") || !strings.HasPrefix(r.Result.Lines[1], "Not checked: no sign-in runs.") {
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
	if text, outcome := routerSwitchingAddApply(t.Context(), s.h.routerDir, s.h.accountsDir, routerNeedDefaultLogin, "Example default", "", ""); outcome != "refused" {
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
		_, _, refusal, key := routerSwitchingAddPrepare(t.Context(), s.h.routerDir, s.h.accountsDir, routerNeedDefaultLogin, "Example default", "")
		if refusal != "" {
			t.Fatal(refusal)
		}
		return key
	}
	stale := func(what string, label, key string) {
		t.Helper()
		if text, outcome := routerSwitchingAddApply(t.Context(), s.h.routerDir, s.h.accountsDir, routerNeedDefaultLogin, label, "", key); outcome != "review_again" {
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
	_, _, refusal, key := routerSwitchingAddPrepare(t.Context(), s.h.routerDir, s.h.accountsDir, routerNeedDefaultLogin, "Example default", "")
	if refusal != "" {
		t.Fatal(refusal)
	}
	prev := routerSetWrite
	routerSetWrite = func(string, any) error { return os.ErrPermission }
	text, outcome := routerSwitchingAddApply(t.Context(), s.h.routerDir, s.h.accountsDir, routerNeedDefaultLogin, "Example default", "", key)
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

func TestStudioSwitchingTakesAListedAccountAsTheDefaultLogin(t *testing.T) {
	s, _ := newSwitchingAddWorld(t)
	main, spare := s.h.subs[0], s.h.subs[1]
	pick := func(id string) string { return `{"action":"add_default_login","account":` + strconv.Quote(id) + `}` }

	r := s.switchOn()
	if r.Result == nil || r.Result.Outcome != "needs_default_login" {
		t.Fatalf("turning on: %+v", r)
	}
	if len(r.Result.Choices) != 2 || r.Result.Choices[0] != (routerDefaultLoginChoice{ID: main.id, Label: "main"}) || r.Result.Choices[1] != (routerDefaultLoginChoice{ID: spare.id, Label: "spare"}) {
		t.Fatalf("choices = %+v", r.Result.Choices)
	}

	s.w.h.changes.personSession = func(string) bool { return false }
	s.w.h.changes.caller = "thr_example_agent"
	if r := s.prepare(pick(main.id)); r.Result == nil || r.Result.Outcome != "refused" {
		t.Fatalf("a non-person session was not refused: %+v", r)
	}
	s.w.h.changes.caller = ""
	s.w.h.changes.personSession = func(string) bool { return true }
	t.Setenv("BB_THREAD_ID", "thr_example_agent")
	if r := s.prepare(pick(main.id)); r.Result == nil || r.Result.Outcome != "refused" {
		t.Fatalf("a panel inside a BB thread was not refused: %+v", r)
	}
	if text, outcome := routerSwitchingAddApply(t.Context(), s.h.routerDir, s.h.accountsDir, routerNeedDefaultLogin, "", main.id, ""); outcome != "refused" {
		t.Fatalf("apply inside a BB thread: %s %s", outcome, text)
	}
	t.Setenv("BB_THREAD_ID", "")

	if code, _ := s.post("prepare", `{"action":"add_default_login","label":"Example default","account":`+strconv.Quote(main.id)+`}`, s.form); code != http.StatusBadRequest {
		t.Fatalf("a name and an account together: %d", code)
	}
	if code, _ := s.post("prepare", `{"action":"add_to_router_set","account":`+strconv.Quote(main.id)+`}`, s.form); code != http.StatusBadRequest {
		t.Fatalf("an account on the set step: %d", code)
	}
	if r := s.prepare(pick("00000000000000000000000000000000")); r.Result == nil || r.Result.Outcome != "refused" || !strings.Contains(r.Result.Text, "cannot be the default login") {
		t.Fatalf("an unknown account: %+v", r)
	}
	before := s.catalog()
	if accounts.DefaultLoginEntry(before) != nil || len(before.Entries) != 2 {
		t.Fatalf("refusals changed the catalog: %+v", before.Entries)
	}

	r = s.prepare(pick(main.id))
	if r.Preview == nil {
		t.Fatalf("no review: %+v", r.Result)
	}
	text := strings.Join(dockLineTexts(r.Preview.Lines), " ")
	for _, want := range []string{"Marks main", "Adds no account", "never moved to main", "Reads no credential", "Not checked", "never charged to main", "Older looptender builds refuse the accounts file"} {
		if !strings.Contains(text, want) {
			t.Fatalf("review lacks %q: %s", want, text)
		}
	}
	wantCaveats(t, r.Preview, "Not checked: it is your statement.", "Older looptender builds refuse")
	if res := s.confirm("add_default_login", r.Preview.Form); res.Outcome != "done" {
		t.Fatalf("confirm: %+v", res)
	}
	after := s.catalog()
	if len(after.Entries) != 2 || after.SchemaVersion != accounts.DefaultLoginSchema {
		t.Fatalf("marking added an account or kept the old schema: %d entries, schema %d", len(after.Entries), after.SchemaVersion)
	}
	if m := accounts.DefaultLoginEntry(after); m == nil || m.ID != main.id || m.Revision != before.Entries[0].Revision {
		t.Fatalf("marked = %+v", m)
	}

	sw := routerSwitchingSummary(t.Context(), s.h.routerDir, s.h.accountsDir)
	if sw == nil || strings.Contains(sw.Text, "step left") || !strings.Contains(sw.Text, "order main, spare.") {
		t.Fatalf("summary after marking: %+v", sw)
	}
	if r := s.switchOn(); r.Preview == nil || !strings.Contains(strings.Join(dockLineTexts(r.Preview.Lines), " "), "Order: main, spare.") {
		t.Fatalf("turning on after marking: %+v", r)
	}

	if r := s.prepare(`{"action":"add_default_login","label":"Example default"}`); r.Result == nil || r.Result.Outcome != "refused" || !strings.Contains(r.Result.Text, "no longer needs") {
		t.Fatalf("a new name after marking: %+v", r)
	}
	if r := s.prepare(pick(spare.id)); r.Result == nil || r.Result.Outcome != "refused" || !strings.Contains(r.Result.Text, "no longer needs") {
		t.Fatalf("a second mark: %+v", r)
	}
	err := accounts.Update(s.h.accountsDir, func(f *accounts.File) error {
		f.Entries = append(f.Entries, accounts.NewEntry(*f, accounts.Entry{Label: "Example default", Provider: login.ProviderClaude, Mode: "inherited", CLI: after.Entries[0].CLI, Workdir: after.Entries[0].Workdir}, "", s.w.h.changes.now(), nil))
		return nil
	})
	if !errors.Is(err, accounts.ErrDefaultLoginMarked) {
		t.Fatalf("an inherited account beside the mark: %v", err)
	}
	if n := len(s.catalog().Entries); n != 2 {
		t.Fatalf("a duplicate was added: %d entries", n)
	}
}

func TestStudioSwitchingMarkReviewGoesStaleWhenTheCatalogChanges(t *testing.T) {
	s, _ := newSwitchingAddWorld(t)
	main := s.h.subs[0]
	s.switchOn()
	r := s.prepare(`{"action":"add_default_login","account":` + strconv.Quote(main.id) + `}`)
	if r.Preview == nil {
		t.Fatalf("no review: %+v", r.Result)
	}
	cat := s.catalog()
	if err := accounts.Update(s.h.accountsDir, func(f *accounts.File) error {
		f.Entries = append(f.Entries, accounts.NewEntry(*f, accounts.Entry{Label: "Example default", Provider: login.ProviderClaude, Mode: "inherited", CLI: cat.Entries[0].CLI, Workdir: cat.Entries[0].Workdir}, "", s.w.h.changes.now(), nil))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if res := s.confirm("add_default_login", r.Preview.Form); res.Outcome != "review_again" {
		t.Fatalf("confirm after an inherited account appeared: %+v", res)
	}
	if accounts.DefaultLoginEntry(s.catalog()) != nil {
		t.Fatal("a stale review marked an account")
	}
}

func TestStudioChangesAndClearsTheDefaultLoginMark(t *testing.T) {
	s, _ := newSwitchingAddWorld(t)
	main, spare := s.h.subs[0], s.h.subs[1]
	if r := s.prepare(`{"action":"clear_default_login","account":` + strconv.Quote(main.id) + `}`); r.Result == nil || r.Result.Outcome != "review_again" {
		t.Fatalf("clearing with no mark: %+v", r)
	}
	r := s.prepare(`{"action":"add_default_login","account":` + strconv.Quote(main.id) + `}`)
	if r.Preview == nil || s.confirm("add_default_login", r.Preview.Form).Outcome != "done" {
		t.Fatalf("marking main: %+v", r)
	}

	r = s.prepare(`{"action":"set_default_login"}`)
	if r.Result == nil || r.Result.Outcome != "choose_default_login" || len(r.Result.Choices) != 1 || r.Result.Choices[0] != (routerDefaultLoginChoice{ID: spare.id, Label: "spare"}) {
		t.Fatalf("change without a pick: %+v", r)
	}
	if code, _ := s.post("prepare", `{"action":"clear_default_login"}`, s.form); code != http.StatusBadRequest {
		t.Fatalf("clearing without naming the marked account: %d", code)
	}
	if r := s.prepare(`{"action":"set_default_login","account":` + strconv.Quote(main.id) + `}`); r.Result == nil || r.Result.Outcome != "review_again" {
		t.Fatalf("moving the mark to the account that has it: %+v", r)
	}

	s.w.h.changes.personSession = func(string) bool { return false }
	s.w.h.changes.caller = "thr_example_agent"
	if r := s.prepare(`{"action":"set_default_login","account":` + strconv.Quote(spare.id) + `}`); r.Result == nil || r.Result.Outcome != "refused" {
		t.Fatalf("a non-person session was not refused: %+v", r)
	}
	s.w.h.changes.caller = ""
	s.w.h.changes.personSession = func(string) bool { return true }
	t.Setenv("BB_THREAD_ID", "thr_example_agent")
	if r := s.prepare(`{"action":"clear_default_login","account":` + strconv.Quote(main.id) + `}`); r.Result == nil || r.Result.Outcome != "refused" {
		t.Fatalf("a panel inside a BB thread was not refused: %+v", r)
	}
	if _, outcome := routerDefaultLoginMarkApply(s.h.routerDir, s.h.accountsDir, main.id, "", true); outcome != "refused" {
		t.Fatalf("apply inside a BB thread: %s", outcome)
	}
	t.Setenv("BB_THREAD_ID", "")

	r = s.prepare(`{"action":"set_default_login","account":` + strconv.Quote(spare.id) + `}`)
	if r.Preview == nil {
		t.Fatalf("no review: %+v", r.Result)
	}
	text := strings.Join(dockLineTexts(r.Preview.Lines), " ")
	for _, want := range []string{"Marks spare instead of main", "Not checked", "never charged to spare", "Older looptender builds refuse the accounts file"} {
		if !strings.Contains(text, want) {
			t.Fatalf("review lacks %q: %s", want, text)
		}
	}
	wantCaveats(t, r.Preview, "Not checked: it is your statement.", "Older looptender builds refuse")
	if res := s.confirm("set_default_login", r.Preview.Form); res.Outcome != "done" {
		t.Fatalf("confirm: %+v", res)
	}
	if m := accounts.DefaultLoginEntry(s.catalog()); m == nil || m.ID != spare.id {
		t.Fatalf("marked = %+v", m)
	}

	stale := s.prepare(`{"action":"clear_default_login","account":` + strconv.Quote(spare.id) + `}`)
	if stale.Preview == nil {
		t.Fatalf("no clear review: %+v", stale.Result)
	}
	if err := accounts.Update(s.h.accountsDir, func(f *accounts.File) error {
		accounts.Find(f, spare.id).DefaultLogin = false
		accounts.Find(f, main.id).DefaultLogin = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if res := s.confirm("clear_default_login", stale.Preview.Form); res.Outcome != "review_again" {
		t.Fatalf("a stale clear: %+v", res)
	}
	if m := accounts.DefaultLoginEntry(s.catalog()); m == nil || m.ID != main.id {
		t.Fatalf("a stale clear changed the mark: %+v", m)
	}

	handle := s.catalog().Handle(main.id)
	r = s.prepare(`{"action":"clear_default_login","account":` + strconv.Quote(handle) + `}`)
	if r.Preview == nil || !strings.Contains(strings.Join(dockLineTexts(r.Preview.Lines), " "), "stop switching until the default login is named again") {
		t.Fatalf("clear review: %+v", r)
	}
	if res := s.confirm("clear_default_login", r.Preview.Form); res.Outcome != "done" || !strings.Contains(res.Text, "stop switching") {
		t.Fatalf("clear: %+v", res)
	}
	after := s.catalog()
	if accounts.DefaultLoginEntry(after) != nil || after.SchemaVersion >= accounts.DefaultLoginSchema || after.SchemaVersion != accounts.LowestSchema(after) {
		t.Fatalf("after clearing: schema %d, marked %+v", after.SchemaVersion, accounts.DefaultLoginEntry(after))
	}
}
