package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
)

func coordinatorModels(t *testing.T, raw string) []bbModel {
	t.Helper()
	var models []bbModel
	if err := json.Unmarshal([]byte(raw), &models); err != nil {
		t.Fatal(err)
	}
	return models
}

const coordinatorListedModels = `[
 {"model":"example-small","displayName":"Example Small","supportedReasoningEfforts":[{"reasoningEffort":"low"},{"reasoningEffort":"medium"},{"reasoningEffort":"high"}]},
 {"model":"example-large","displayName":"Example Large","isDefault":true,"supportedReasoningEfforts":[{"reasoningEffort":"low"},{"reasoningEffort":"medium"},{"reasoningEffort":"high"},{"reasoningEffort":"max"}]},
 {"model":"example-low-only","displayName":"Example Low","supportedReasoningEfforts":[{"reasoningEffort":"low"}]}
]`

type coordinatorAccountTest struct {
	*coordinatorLaunchTest
	folder string
	id     string
}

func newCoordinatorAccountTest(t *testing.T) *coordinatorAccountTest {
	t.Helper()
	x := &coordinatorAccountTest{coordinatorLaunchTest: newCoordinatorLaunchTest(t)}
	x.handler.changes.routeCatalog = x.accountsDir
	x.models = coordinatorModels(t, coordinatorListedModels)
	x.folder = x.accountFolder(t, "account-one")
	x.id = x.addAccount(t, accounts.Entry{Label: "Example One", Provider: "claude-code", Mode: "explicit_directory", Directory: x.folder}, "reported_present")
	return x
}

func (x *coordinatorAccountTest) accountFolder(t *testing.T, name string) string {
	t.Helper()
	dir := filepath.Join(x.root, name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func (x *coordinatorAccountTest) addAccount(t *testing.T, e accounts.Entry, auth string) string {
	t.Helper()
	e.CLI, e.Workdir = filepath.Join(x.root, "claude-cli"), x.root
	var id string
	x.updateAccounts(t, func(f *accounts.File) {
		added := accounts.NewEntry(*f, e, "person", x.now, os.Environ())
		if auth != "" {
			added.Attempt = &accounts.Observation{Revision: added.Revision, Context: added.Context, At: x.now, Auth: auth}
			if auth != "unavailable" {
				last := *added.Attempt
				added.Last = &last
			}
		}
		f.Entries = append(f.Entries, added)
		id = added.ID
	})
	return id
}

func (x *coordinatorAccountTest) updateAccounts(t *testing.T, change func(*accounts.File)) {
	t.Helper()
	if err := accounts.Update(x.accountsDir, func(f *accounts.File) error { change(f); return nil }); err != nil {
		t.Fatal(err)
	}
}

func (x *coordinatorAccountTest) noStandardRoutes(t *testing.T) {
	t.Helper()
	if err := os.Remove(x.routesPath); err != nil {
		t.Fatal(err)
	}
}

func (x *coordinatorAccountTest) accountRequest() studioCoordinatorPrepareRequest {
	req := x.request()
	req.Account, req.Model, req.Effort = x.id, "example-large", "high"
	return req
}

func (x *coordinatorAccountTest) options(t *testing.T) (studioCoordinatorOptionsReply, string) {
	t.Helper()
	w := httptest.NewRecorder()
	x.handler.changes.serveStudioCoordinatorOptions(w, httptest.NewRequest(http.MethodGet, "/"+studioCoordinatorOptions, nil), x.session, false)
	var got studioCoordinatorOptionsReply
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("options: %d %s", w.Code, w.Body)
	}
	return got, w.Body.String()
}

func TestStudioCoordinatorOptionsListAccountsWithoutStandardRoutes(t *testing.T) {
	x := newCoordinatorAccountTest(t)
	x.noStandardRoutes(t)
	x.addAccount(t, accounts.Entry{Label: "Example signed out", Provider: "claude-code", Mode: "explicit_directory", Directory: x.accountFolder(t, "account-out")}, "reported_absent")
	x.addAccount(t, accounts.Entry{Label: "Example unchecked", Provider: "claude-code", Mode: "explicit_directory", Directory: x.accountFolder(t, "account-unchecked")}, "")
	x.addAccount(t, accounts.Entry{Label: "Example Codex", Provider: "codex", Mode: "inherited"}, "reported_present")
	gone := x.accountFolder(t, "account-gone")
	x.addAccount(t, accounts.Entry{Label: "Example gone", Provider: "claude-code", Mode: "explicit_directory", Directory: gone}, "reported_present")
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	second := x.addAccount(t, accounts.Entry{Label: "Another example", Provider: "claude-code", Mode: "inherited"}, "reported_present")

	got, raw := x.options(t)
	if len(got.Routes) != 0 || len(got.Accounts) != 2 || got.Accounts[0].ID != x.id || got.Accounts[1].ID != second {
		t.Fatalf("options %s", raw)
	}
	a := got.Accounts[0]
	if a.Name != "Example One" || a.Provider != "claude-code" || a.DefaultModel != "example-large" || a.DefaultEffort != "medium" || !slices.Equal(a.Efforts, []string{"low", "medium", "high"}) {
		t.Fatalf("account %+v", a)
	}
	if want := []studioCoordinatorModel{{"example-small", "Example Small"}, {"example-large", "Example Large"}}; !slices.Equal(a.Models, want) {
		t.Fatalf("models %+v", a.Models)
	}
	if strings.Contains(raw, x.folder) {
		t.Fatalf("the options carry an account folder: %s", raw)
	}
}

func TestStudioCoordinatorAccountsFallBackToTheModelsAskOffers(t *testing.T) {
	x := newCoordinatorAccountTest(t)
	x.modelsErr = errors.New("unavailable")
	got, raw := x.options(t)
	if len(got.Accounts) != 1 {
		t.Fatalf("options %s", raw)
	}
	ids := []string{}
	for _, m := range got.Accounts[0].Models {
		ids = append(ids, m.ID)
	}
	if !slices.Equal(ids, studioAskModels["claude-code"]) || got.Accounts[0].DefaultModel != ids[len(ids)-1] {
		t.Fatalf("models %v default %s", ids, got.Accounts[0].DefaultModel)
	}
}

func TestStudioCoordinatorOptionsAccountsAreAlwaysAnArray(t *testing.T) {
	x := newCoordinatorAccountTest(t)
	x.updateAccounts(t, func(f *accounts.File) { f.Entries = nil })
	if _, raw := x.options(t); !strings.Contains(raw, `"accounts":[]`) || !strings.Contains(raw, `"unavailableAccounts":[]`) {
		t.Fatalf("no accounts: %s", raw)
	}
	if err := os.WriteFile(filepath.Join(x.accountsDir, accounts.FileName), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, raw := x.options(t); !strings.Contains(raw, `"accounts":[]`) || !strings.Contains(raw, `"unavailableAccounts":[]`) {
		t.Fatalf("unreadable catalog: %s", raw)
	}
}

func TestStudioCoordinatorLaunchesOnTheReviewedAccount(t *testing.T) {
	for _, tc := range []struct {
		name            string
		routes, inherit bool
	}{{"no standard routes", false, false}, {"with standard routes", true, false}, {"inherited login", true, true}} {
		t.Run(tc.name, func(t *testing.T) {
			x := newCoordinatorAccountTest(t)
			if !tc.routes {
				x.noStandardRoutes(t)
			}
			folder, label := x.folder, "Example One"
			if tc.inherit {
				folder, label = "", "Example inherited"
				x.id = x.addAccount(t, accounts.Entry{Label: label, Provider: "claude-code", Mode: "inherited"}, "reported_present")
			}
			routesBefore, errBefore := os.ReadFile(x.routesPath)
			otherBefore, err := os.ReadFile(x.entry.ConfigPath)
			if err != nil {
				t.Fatal(err)
			}
			rep := x.prepare(t, x.accountRequest())
			if rep.Preview == nil {
				t.Fatalf("no preview: %+v", rep.Result)
			}
			p := rep.Preview
			if p.Route != "" || p.Account != x.id || p.Model != "example-large" || p.Effort != "high" {
				t.Fatalf("preview route %q account %q model %q effort %q", p.Route, p.Account, p.Model, p.Effort)
			}
			text := coordinatorPreviewText(p)
			want := "Starts one headless Claude Code session on " + label + " (example-large, high), for this coordinator only. The standard routes stay as they are.\n"
			if !strings.Contains(text, want) || !strings.Contains(text, "service manager") || strings.Contains(text, "session on route") {
				t.Fatalf("review:\n%s", text)
			}
			if res := x.confirm(t, p.Form); res.Result == nil || res.Result.Outcome != "done" || len(x.starts) != 1 {
				t.Fatalf("confirm: %+v", res.Result)
			}
			cfg, err := config.Load(x.starts[0])
			if err != nil {
				t.Fatal(err)
			}
			dir, set := cfg.Loop.Claude.Env["CLAUDE_CONFIG_DIR"]
			if dir != folder || set != (folder != "") || cfg.Loop.Claude.Model != "example-large" || cfg.Loop.Claude.Effort != "high" || cfg.FallbackSet != nil || cfg.Loop.Routes != "" {
				t.Fatalf("launched %+v", cfg.Loop.Claude)
			}
			routesAfter, errAfter := os.ReadFile(x.routesPath)
			if !bytes.Equal(routesBefore, routesAfter) || os.IsNotExist(errBefore) != os.IsNotExist(errAfter) || (errAfter == nil) != tc.routes {
				t.Fatalf("the standard route list changed: %v %v\n%s", errBefore, errAfter, routesAfter)
			}
			if otherAfter, err := os.ReadFile(x.entry.ConfigPath); err != nil || !bytes.Equal(otherBefore, otherAfter) {
				t.Fatalf("another loop's configuration changed: %v", err)
			}
			if rec := x.launches(t); len(rec.Entries) != 1 || rec.Entries[0].Route != "" || rec.Entries[0].Account != x.id {
				t.Fatalf("record %+v", rec)
			}
		})
	}
}

func TestStudioCoordinatorAccountRefusalsNameTheirField(t *testing.T) {
	x := newCoordinatorAccountTest(t)
	signedOut := x.addAccount(t, accounts.Entry{Label: "Example signed out", Provider: "claude-code", Mode: "explicit_directory", Directory: x.accountFolder(t, "account-out")}, "reported_absent")
	codex := x.addAccount(t, accounts.Entry{Label: "Example Codex", Provider: "codex", Mode: "inherited"}, "reported_present")
	for _, tc := range []struct {
		name  string
		edit  func(*studioCoordinatorPrepareRequest)
		field string
		text  string
	}{
		{"route and account", func(r *studioCoordinatorPrepareRequest) { r.Route = "claude-opus-b" }, "account", "not both"},
		{"unknown account", func(r *studioCoordinatorPrepareRequest) { r.Account = strings.Repeat("0", 32) }, "account", "not in the accounts list"},
		{"signed-out account", func(r *studioCoordinatorPrepareRequest) { r.Account = signedOut }, "account", "Example signed out: Not signed in; sign in, then check it on Accounts."},
		{"Codex account", func(r *studioCoordinatorPrepareRequest) { r.Account = codex }, "account", "Claude Code accounts only"},
		{"unknown model", func(r *studioCoordinatorPrepareRequest) { r.Model = "example-unlisted" }, "model", "Example One"},
		{"model without every effort", func(r *studioCoordinatorPrepareRequest) { r.Model = "example-low-only" }, "model", ""},
		{"no model", func(r *studioCoordinatorPrepareRequest) { r.Model = "" }, "model", ""},
		{"unknown effort", func(r *studioCoordinatorPrepareRequest) { r.Effort = "max" }, "effort", "low, medium or high"},
		{"no effort", func(r *studioCoordinatorPrepareRequest) { r.Effort = "" }, "effort", ""},
		{"model without an account", func(r *studioCoordinatorPrepareRequest) { r.Account = "" }, "model", "account"},
		{"effort without an account", func(r *studioCoordinatorPrepareRequest) { r.Account, r.Model = "", "" }, "effort", "account"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := x.accountRequest()
			tc.edit(&req)
			rep := x.prepare(t, req)
			if rep.Preview != nil || rep.Result == nil || rep.Result.Outcome != "refused" || rep.Result.Field != tc.field || !strings.Contains(rep.Result.Text, tc.text) {
				t.Fatalf("got %+v", rep.Result)
			}
		})
	}
	if len(x.starts) != 0 || len(x.launches(t).Entries) != 0 {
		t.Fatal("a refused review started or counted something")
	}
}

func TestStudioCoordinatorAccountChangedSinceTheReviewStartsNothing(t *testing.T) {
	for name, change := range map[string]func(*testing.T, *coordinatorAccountTest){
		"removed": func(t *testing.T, x *coordinatorAccountTest) {
			x.updateAccounts(t, func(f *accounts.File) { f.Entries = nil })
		},
		"another folder": func(t *testing.T, x *coordinatorAccountTest) {
			dir := x.accountFolder(t, "account-two")
			x.updateAccounts(t, func(f *accounts.File) {
				next := f.Entries[0]
				next.Directory = dir
				f.Entries[0] = accounts.Revise(*f, f.Entries[0], next, "person", x.now, os.Environ())
				f.Entries[0].Last = &accounts.Observation{Revision: f.Entries[0].Revision, Context: f.Entries[0].Context, At: x.now, Auth: "reported_present"}
			})
		},
		"revised": func(t *testing.T, x *coordinatorAccountTest) {
			x.updateAccounts(t, func(f *accounts.File) {
				f.Entries[0] = accounts.Revise(*f, f.Entries[0], f.Entries[0], "person", x.now, os.Environ())
				f.Entries[0].Last = &accounts.Observation{Revision: f.Entries[0].Revision, Context: f.Entries[0].Context, At: x.now, Auth: "reported_present"}
			})
		},
		"signed out": func(t *testing.T, x *coordinatorAccountTest) {
			x.updateAccounts(t, func(f *accounts.File) {
				f.Entries[0].Attempt.Auth, f.Entries[0].Last.Auth = "reported_absent", "reported_absent"
			})
		},
		"folder gone": func(t *testing.T, x *coordinatorAccountTest) {
			if err := os.Remove(x.folder); err != nil {
				t.Fatal(err)
			}
		},
		"model gone": func(t *testing.T, x *coordinatorAccountTest) { x.models = x.models[:1] },
	} {
		t.Run(name, func(t *testing.T) {
			x := newCoordinatorAccountTest(t)
			rep := x.prepare(t, x.accountRequest())
			if rep.Preview == nil {
				t.Fatalf("no preview: %+v", rep.Result)
			}
			change(t, x)
			if res := x.confirm(t, rep.Preview.Form); res.Result == nil || res.Result.Outcome != "review_again" || len(x.starts) != 0 || len(x.launches(t).Entries) != 0 {
				t.Fatalf("got %+v", res.Result)
			}
			if _, err := os.Lstat(rep.Preview.Worktree); !os.IsNotExist(err) {
				t.Fatalf("worktree created: %v", err)
			}
		})
	}
}

func TestStudioCoordinatorRoutePathIsUnchangedBesideAccounts(t *testing.T) {
	x := newCoordinatorAccountTest(t)
	for _, id := range []string{"", "claude-opus-b"} {
		req := x.request()
		req.Route = id
		rep := x.prepare(t, req)
		want, line := "claude-sonnet-a", "session on route claude-sonnet-a (claude-sonnet-5-5 · medium), handed to this device's service manager so it outlives Studio."
		if id != "" {
			want, line = id, "session on route claude-opus-b (claude-opus-5-5 · high), handed to this device's service manager so it outlives Studio."
		}
		if rep.Preview == nil || rep.Preview.Route != want || rep.Preview.Account != "" || rep.Preview.Model != "" || rep.Preview.Effort != "" || !strings.Contains(coordinatorPreviewText(rep.Preview), line) {
			t.Fatalf("route %q: %+v %+v", id, rep.Preview, rep.Result)
		}
	}
	x.noStandardRoutes(t)
	if rep := x.prepare(t, x.request()); rep.Result == nil || rep.Result.Field != "route" {
		t.Fatalf("neither, with no routes: %+v", rep.Result)
	}
}

func TestStudioCoordinatorUnavailableAccountsSayWhy(t *testing.T) {
	x := newCoordinatorAccountTest(t)
	x.noStandardRoutes(t)
	x.addAccount(t, accounts.Entry{Label: "Example Codex", Provider: "codex", Mode: "inherited"}, "")
	add := func(name, auth, billing string) string {
		e := accounts.Entry{Label: "Example " + name, Provider: "claude-code", Mode: "explicit_directory", Directory: x.accountFolder(t, "account-"+name), Billing: billing}
		if billing != "" {
			e.KeySource = accounts.KeySourceToolStore
		}
		return x.addAccount(t, e, auth)
	}
	want := []studioCoordinatorUnavailableAccount{
		{add("unchecked", "", ""), "Example unchecked", "Check its sign-in on Accounts first."},
		{add("failed", "unavailable", ""), "Example failed", "Check its sign-in on Accounts first."},
		{add("out", "reported_absent", ""), "Example out", "Not signed in; sign in, then check it on Accounts."},
		{add("moved", "", ""), "Example moved", "Needs a review on Accounts."},
		{add("metered", "", "metered"), "Example metered", "Not a subscription account; coordinators start on a subscription only."},
		{add("local", "", "local"), "Example local", "Not a subscription account; coordinators start on a subscription only."},
		{add("gone", "reported_present", ""), "Example gone", "Its account folder cannot be found."},
	}
	x.updateAccounts(t, func(f *accounts.File) {
		moved := accounts.Find(f, want[3].ID)
		moved.Context = accounts.Context(*f, *moved, append(os.Environ(), "ANTHROPIC_API_KEY=fictional-example"))
	})
	if err := os.Remove(filepath.Join(x.root, "account-gone")); err != nil {
		t.Fatal(err)
	}
	got, raw := x.options(t)
	if len(got.Accounts) != 1 || got.Accounts[0].ID != x.id || !slices.Equal(got.Unavailable, want) {
		t.Fatalf("options %s", raw)
	}
	for _, a := range got.Unavailable {
		if strings.ContainsAny(a.Reason, "/\\@") || strings.Contains(a.Reason, a.Name) {
			t.Errorf("reason %q carries a path, an address or the name", a.Reason)
		}
		req := x.accountRequest()
		req.Account = a.ID
		if rep := x.prepare(t, req); rep.Result == nil || rep.Result.Field != "account" || rep.Result.Text != a.Name+": "+a.Reason+" Nothing was started." {
			t.Errorf("%s is refused as %+v, listed as %q", a.Name, rep.Result, a.Reason)
		}
	}
	if strings.Contains(raw, filepath.Join(x.root, "account-")) || strings.Contains(raw, "claude-cli") {
		t.Fatalf("the options carry an account path: %s", raw)
	}
}

func TestStudioCoordinatorNamesTheAccountOfAStandardRoute(t *testing.T) {
	x := newCoordinatorAccountTest(t)
	out := x.addAccount(t, accounts.Entry{Label: "Example signed out", Provider: "claude-code", Mode: "explicit_directory", Directory: x.accountFolder(t, "account-out")}, "reported_absent")
	raw, err := os.ReadFile(x.routesPath)
	if err != nil {
		t.Fatal(err)
	}
	body := strings.NewReplacer("0000000000000000000000000000000a", x.id, "0000000000000000000000000000000b", out).Replace(string(raw))
	if err := os.WriteFile(x.routesPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	got, served := x.options(t)
	names := map[string]string{}
	for _, a := range got.Accounts {
		names[a.ID] = a.Name
	}
	for _, a := range got.Unavailable {
		names[a.ID] = a.Name
	}
	want := map[string]string{"claude-sonnet-a": "Example One", "claude-opus-b": "Example signed out"}
	for _, r := range got.Routes {
		if name, ok := want[r.ID]; ok && names[r.Account] != name {
			t.Errorf("route %s names account %q as %q: %s", r.ID, r.Account, names[r.Account], served)
		}
	}
	req := x.request()
	req.Route = "claude-sonnet-a"
	rep := x.prepare(t, req)
	if rep.Preview == nil {
		t.Fatalf("no preview: %+v", rep.Result)
	}
	text := coordinatorPreviewText(rep.Preview)
	if !strings.Contains(text, "on route claude-sonnet-a (claude-sonnet-5-5 · medium) on Example One, handed to") || strings.Contains(text, x.id) || rep.Preview.Account != "" {
		t.Fatalf("review %q, account %q", text, rep.Preview.Account)
	}
	x.updateAccounts(t, func(f *accounts.File) { accounts.Find(f, x.id).Label = "Example renamed" })
	if res := x.confirm(t, rep.Preview.Form).Result; res == nil || res.Outcome != "review_again" || len(x.starts) != 0 {
		t.Fatalf("a renamed account: %+v", res)
	}
}
