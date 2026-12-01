package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

// The rule that turns an observation into words: a saved account's
// directory only when exactly one entry names what was observed, and
// unknown, with the reason, whenever a link is missing. It never says the
// account itself.
func TestObserveRouteAccountTable(t *testing.T) {
	now := time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC)
	key := strings.Repeat("ab", 32)
	root := t.TempDir()
	dirA, dirB := filepath.Join(root, "example-a"), filepath.Join(root, "example-b")
	idA, idB, idC := strings.Repeat("a", 32), strings.Repeat("b", 32), strings.Repeat("c", 32)
	checked := time.Date(2029, 12, 30, 9, 0, 0, 0, time.UTC)
	catalog := &accounts.File{SchemaVersion: 1, Salt: strings.Repeat("cd", 32), Entries: []accounts.Entry{
		{ID: idA, Label: "Example A", Provider: "claude-code", Mode: "explicit_directory", Directory: dirA},
		{ID: idB, Label: "Example B", Provider: "claude-code", Mode: "explicit_directory", Directory: dirB, Last: &accounts.Observation{At: checked}},
		{ID: idC, Label: "Example Codex", Provider: "codex", Mode: "inherited"},
	}}
	record := func(provider, dir string, age time.Duration) *state.RouteAccount {
		o := state.RouteAccountObservation{Provider: provider, Selection: "inherited", ObservedAt: now.Add(-age), Source: state.RouteAccountFromSupervisor}
		if dir != "" {
			o.Selection, o.DirectoryDigest = "explicit_directory", state.RouteDirectoryDigest(key, provider, dir)
		}
		return &state.RouteAccount{SchemaVersion: 1, Key: key, Observations: []state.RouteAccountObservation{o}}
	}
	twoInherited := &accounts.File{Salt: catalog.Salt, Entries: append(append([]accounts.Entry{}, catalog.Entries...), accounts.Entry{ID: strings.Repeat("d", 32), Label: "Example Codex 2", Provider: "codex", Mode: "inherited"})}
	sameDir := &accounts.File{Salt: catalog.Salt, Entries: append(append([]accounts.Entry{}, catalog.Entries...), accounts.Entry{ID: strings.Repeat("e", 32), Label: "Example A again", Provider: "claude-code", Mode: "explicit_directory", Directory: dirA})}
	logins := map[string]accounts.LoginEntry{idA: {ID: idA, Last: accounts.LoginMark{Fingerprint: "x", At: time.Date(2030, 1, 1, 8, 0, 0, 0, time.UTC)}}}
	changed := map[string]accounts.LoginEntry{idA: {ID: idA, Last: logins[idA].Last, Previous: &accounts.LoginMark{Fingerprint: "y", At: checked}}}
	for _, c := range []struct {
		name     string
		provider string
		rec      *state.RouteAccount
		recErr   error
		catalog  *accounts.File
		logins   map[string]accounts.LoginEntry
		state    string
		reason   string
		card     string
		text     string
	}{
		{"no record", "claude-code", nil, nil, catalog, logins, "unknown", "not_observed", "", "unknown: nothing has been observed yet."},
		{"a record that cannot be read", "claude-code", nil, errors.New("x"), catalog, logins, "unknown", "record_unreadable", "", "unknown: the saved observation could not be read."},
		{"observed for another provider only", "codex", record("claude-code", dirA, time.Minute), nil, catalog, logins, "unknown", "not_observed", "", "unknown: nothing has been observed yet."},
		{"one entry names the directory", "claude-code", record("claude-code", dirA, time.Minute), nil, catalog, logins, "directory_of", "", idA, "running on the directory of Example A · login last checked 2030-01-01"},
		{"its login was different at the check before", "claude-code", record("claude-code", dirA, time.Minute), nil, catalog, changed, "directory_of", "", idA, "running on the directory of Example A · login last checked 2030-01-01, when it was a different login than on 2029-12-30"},
		{"no fingerprint: the sign-in check's date", "claude-code", record("claude-code", dirB, time.Minute), nil, catalog, logins, "directory_of", "", idB, "running on the directory of Example B · login last checked 2029-12-30"},
		{"never checked", "claude-code", record("claude-code", dirA, time.Minute), nil, catalog, nil, "directory_of", "", idA, "running on the directory of Example A · login never checked"},
		{"a directory no entry names", "claude-code", record("claude-code", filepath.Join(root, "example-z"), time.Minute), nil, catalog, logins, "no_entry", "", "", "running on a directory no saved account names."},
		{"the same directory under another provider is not a match", "codex", record("codex", dirA, time.Minute), nil, catalog, logins, "no_entry", "", "", "running on a directory no saved account names."},
		{"the default login, one entry saved for it", "codex", record("codex", "", time.Minute), nil, catalog, logins, "inherited_login", "", idC, "running on the codex default login, saved as Example Codex · login never checked"},
		{"the default login, no entry saved for it", "claude-code", record("claude-code", "", time.Minute), nil, catalog, logins, "no_entry", "", "", "running on the claude-code default login, which no saved account names."},
		{"the default login, two entries", "codex", record("codex", "", time.Minute), nil, twoInherited, logins, "unknown", "ambiguous", "", "unknown: more than one saved account names what was observed."},
		{"two entries name the directory", "claude-code", record("claude-code", dirA, time.Minute), nil, sameDir, logins, "unknown", "ambiguous", "", "unknown: more than one saved account names what was observed."},
		{"a day old: still said", "claude-code", record("claude-code", dirA, 24*time.Hour), nil, catalog, logins, "directory_of", "", idA, "running on the directory of Example A"},
		{"older than a day", "claude-code", record("claude-code", dirA, 24*time.Hour+time.Second), nil, catalog, logins, "unknown", "stale", "", "unknown: the last observation is more than a day old"},
		{"from the future", "claude-code", record("claude-code", dirA, -time.Hour), nil, catalog, logins, "unknown", "stale", "", "unknown:"},
		{"the catalog could not be read", "claude-code", record("claude-code", dirA, time.Minute), nil, nil, logins, "unknown", "catalog_unavailable", "", "unknown: the accounts catalog could not be read."},
	} {
		got := observeRouteAccount(c.provider, c.rec, c.recErr, c.catalog, c.logins, now)
		if got.State != c.state || got.Reason != c.reason || got.Card != c.card || !strings.HasPrefix(got.Text, c.text) || got.Provider != c.provider {
			t.Errorf("%s: %+v", c.name, got)
		}
		if (got.Label != "") != (c.card != "") || (got.Handle != "") != (c.card != "") || got.known() != (c.card != "") {
			t.Errorf("%s: a label or handle without an entry, or the reverse: %+v", c.name, got)
		}
		if (got.Command != "") != (c.state == "no_entry") {
			t.Errorf("%s: command %q", c.name, got.Command)
		}
		raw, _ := json.Marshal(got)
		if strings.Contains(string(raw), root) || strings.Contains(string(raw), "irectoryDigest") {
			t.Errorf("%s: a path or digest in the output: %s", c.name, raw)
		}
	}
	// The command names the variable, never the directory.
	if got := observeRouteAccount("claude-code", record("claude-code", filepath.Join(root, "example-z"), time.Minute), nil, catalog, nil, now); got.Command != `looptender accounts add --label NAME --provider claude-code --selection explicit_directory --account-dir "$CLAUDE_CONFIG_DIR"` {
		t.Fatalf("%q", got.Command)
	}
	// Only a BB route of a provider with a directory variable is observed.
	for _, c := range []struct {
		a    config.Agent
		want bool
	}{
		{config.Agent{Adapter: "bb", Provider: "claude-code", BB: &config.BB{Thread: "thr_example0001"}}, true},
		{config.Agent{Adapter: "bb", Provider: "codex", BB: &config.BB{Thread: "thr_example0001"}}, true},
		{config.Agent{Adapter: "bb", Provider: "example-other", BB: &config.BB{Thread: "thr_example0001"}}, false},
		{config.Agent{Adapter: "claude", Provider: "claude-code"}, false},
	} {
		if observedProvider(c.a) != c.want {
			t.Errorf("%+v", c.a)
		}
	}
}

// The menu's line for a loop at a usage limit: the directory of which saved
// account, the limit and its reset, and the other account of that provider
// with the most quota left at its last reading. Nothing observed, nothing
// changed.
func TestObservedLimitReason(t *testing.T) {
	now := time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC)
	read := now.Add(-20 * time.Minute)
	reset := now.Add(3 * time.Hour)
	quota := func(used int) *accounts.QuotaView {
		return &accounts.QuotaView{State: "reported", Source: accounts.QuotaSource, ObservedAt: &read, Freshness: "fresh", Windows: []accounts.QuotaWindow{{Name: "primary", UsedPercent: used, ResetsAt: &reset}}}
	}
	idA, idB, idC, idD := strings.Repeat("a", 32), strings.Repeat("b", 32), strings.Repeat("c", 32), strings.Repeat("d", 32)
	cards := []accounts.Card{
		{ID: idA, Label: "Example A", Provider: "claude-code", Quota: quota(100)},
		{ID: idB, Label: "Example B", Provider: "claude-code", Quota: quota(70)},
		{ID: idC, Label: "Example C", Provider: "claude-code", Quota: quota(38)},
		{ID: idD, Label: "Example Codex", Provider: "codex", Quota: quota(1)},
	}
	u := &usageLimitStatus{Words: "weekly limit (all models)", ResetsAt: time.Date(2030, 1, 5, 4, 0, 0, 0, time.UTC)}
	on := &observedAccount{State: observedDirectoryOf, Provider: "claude-code", Card: idA, Label: "Example A"}
	want := "BB's Claude threads are on the directory of Example A (weekly limit (all models), resets 5 Jan 04:00 UTC); Example C has 62% left, read 20 min ago."
	if got := observedLimitReason(on, u, cards, now); got != want {
		t.Fatalf("\n got %q\nwant %q", got, want)
	}
	if got := observedLimitReason(on, u, cards[:1], now); got != "BB's Claude threads are on the directory of Example A (weekly limit (all models), resets 5 Jan 04:00 UTC); no other saved Claude account has a quota reading." {
		t.Fatalf("%q", got)
	}
	passed := *u
	passed.ResetPassed = true
	if got := observedLimitReason(&observedAccount{State: observedInherited, Provider: "codex", Card: idD, Label: "Example Codex"}, &passed, cards, now); !strings.HasPrefix(got, "BB's Codex threads are on the default login, saved as Example Codex (weekly limit (all models), its reset has passed); no other saved Codex account") {
		t.Fatalf("%q", got)
	}
	for name, o := range map[string]*observedAccount{"nothing": nil, "unknown": {State: observedUnknown, Reason: "stale"}, "no entry": {State: observedNoEntry}} {
		if got := observedLimitReason(o, u, cards, now); got != "" {
			t.Fatalf("%s: %q", name, got)
		}
	}
	if got := observedLimitReason(on, nil, cards, now); got != "" {
		t.Fatalf("no limit: %q", got)
	}
	// In the list: only a loop waiting on a limit gets the line; any other
	// row keeps its own words.
	loop := func(st string) dockLoop {
		return dockLoop{Key: strings.Repeat("1", 32), Name: "example", State: st, Phrase: "x", Detail: "its own words", RouteAccount: on, UsageLimit: u}
	}
	view := accounts.View{State: "available", Cards: cards}
	list := buildPanelList(dockReport{ReadAt: now, Accounts: &view, Loops: []dockLoop{loop("waiting_on_limit"), loop("supervising")}})
	if list.Loops[0].Reason != want || list.Loops[1].Reason != "its own words" {
		t.Fatalf("%q / %q", list.Loops[0].Reason, list.Loops[1].Reason)
	}
	unseen := loop("waiting_on_limit")
	unseen.RouteAccount = &observedAccount{State: observedUnknown, Reason: "not_observed"}
	if list := buildPanelList(dockReport{ReadAt: now, Accounts: &view, Loops: []dockLoop{unseen}}); list.Loops[0].Reason != "its own words" {
		t.Fatalf("%q", list.Loops[0].Reason)
	}
}

// From a record on disk to status and the dock: a BB loop whose record
// names a saved account's directory says so in status text and JSON and on
// its route in the dock; a route that states an account keeps the person's
// statement; the note command records only from a BB thread or the plugin.
func TestRouteAccountStatusDockAndNoteCommand(t *testing.T) {
	catalogDir, claudeDir := usageCatalogFixture(t)
	observedAccountsDir = catalogDir
	t.Cleanup(func() { observedAccountsDir = "" })
	now := time.Now().UTC()
	stateDir := t.TempDir()
	agent := config.Agent{Adapter: "bb", Provider: "claude-code", BB: &config.BB{Thread: "thr_example0001"}}
	if got := describeRouteAccount(stateDir, agent, now); got == nil || got.State != observedUnknown || got.Reason != "not_observed" {
		t.Fatalf("%+v", got)
	}
	if got := describeRouteAccount(stateDir, config.Agent{Adapter: "claude", Provider: "claude-code"}, now); got != nil {
		t.Fatalf("a headless route was observed: %+v", got)
	}
	if _, err := state.NoteRouteAccount(stateDir, "claude-code", claudeDir, state.RouteAccountFromSupervisor, now.Add(-5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	got := describeRouteAccount(stateDir, agent, now)
	if got.State != observedDirectoryOf || got.Label != "Example Claude A" || got.Text != "running on the directory of Example Claude A · login never checked" {
		t.Fatalf("%+v", got)
	}
	var b strings.Builder
	printRouteAccount(&b, got, now)
	if b.String() != "account (BB's Claude threads): running on the directory of Example Claude A · login never checked (observed 5 min ago, from the environment of a supervisor started from a BB thread)\n" {
		t.Fatalf("%q", b.String())
	}
	raw, _ := json.Marshal(statusOut{RouteAccount: got})
	if !strings.Contains(string(raw), `"routeAccount":{"state":"directory_of"`) || strings.Contains(string(raw), claudeDir) {
		t.Fatalf("%s", raw)
	}
	// The dock: an unassigned BB route carries it; a stated one does not.
	catalog, err := accounts.Load(catalogDir)
	if err != nil {
		t.Fatal(err)
	}
	rec, recErr := state.LoadRouteAccount(stateDir)
	in := &dockChainInput{Catalog: &catalog, RouteAccount: rec, RouteAccountErr: recErr}
	none := accounts.CheckRoute(&catalog, agent)
	if o := dockObservedAccount(in, agent, &none, now); o == nil || o.Card != catalog.Entries[0].ID {
		t.Fatalf("%+v", o)
	}
	stated := agent
	stated.Account = catalog.Entries[0].ID
	by := accounts.CheckRoute(&catalog, stated)
	if o := dockObservedAccount(in, stated, &by, now); o != nil || by.Assigned != "by_you" {
		t.Fatalf("a stated route also shows an observation: %+v", o)
	}
	// A directory no entry names: status says so and names the command.
	other := filepath.Join(filepath.Dir(claudeDir), "claude-example-z")
	if _, err := state.NoteRouteAccount(stateDir, "claude-code", other, state.RouteAccountFromSupervisor, now); err != nil {
		t.Fatal(err)
	}
	b.Reset()
	printRouteAccount(&b, describeRouteAccount(stateDir, agent, now), now)
	if !strings.Contains(b.String(), "running on a directory no saved account names.") || !strings.Contains(b.String(), `to save it as an account, in a BB thread: looptender accounts add --label NAME --provider claude-code --selection explicit_directory --account-dir "$CLAUDE_CONFIG_DIR"`) || strings.Contains(b.String(), other) {
		t.Fatalf("%q", b.String())
	}
	// A limit recorded for the loop: status's own limit lines are unchanged
	// by this; the observation is a separate line.
	if u := describeUsageLimit(&state.UsageLimit{Target: state.Primary, Provider: "claude-code", Window: decide.CleanLimitWindow("seven_day", "Weekly limit", "seven_day"), ResetsAt: now.Add(time.Hour), ObservedAt: now}, &config.Config{}, "", now); u == nil || u.Account != nil {
		t.Fatalf("%+v", u)
	}
}

func TestRouteAccountNoteCommand(t *testing.T) {
	catalogDir, claudeDir := usageCatalogFixture(t)
	observedAccountsDir = catalogDir
	t.Cleanup(func() { observedAccountsDir = "" })
	root := t.TempDir()
	stateDir := filepath.Join(root, "state")
	cfgPath := filepath.Join(root, "looptender.yaml")
	body := "version: 1\nloop:\n  name: example\n  state_dir: state\n  prompt: Continue the example task.\n  adapter: bb\n  provider: claude-code\n  bb: {thread: thr_example0001}\n"
	if err := os.WriteFile(cfgPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if cfg, err := config.Load(cfgPath); err != nil || cfg.Loop.Agent.BB == nil || cfg.Loop.Agent.Provider != "claude-code" {
		t.Fatalf("the fixture configuration: %v", err)
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		code := routeAccountCommand(env{context.Background(), &out, &errb}, args)
		return code, out.String(), errb.String()
	}
	// Outside a BB thread the environment says nothing about BB.
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv("CLAUDE_CONFIG_DIR", claudeDir)
	if code, _, errs := run("note", "-c", cfgPath); code != exitFailed || !strings.Contains(errs, "not a BB thread") {
		t.Fatalf("%d %s", code, errs)
	}
	if rec, _ := state.LoadRouteAccount(stateDir); rec != nil {
		t.Fatal("recorded outside a BB thread")
	}
	t.Setenv("BB_THREAD_ID", "thr_example0002")
	code, out, errs := run("note", "-c", cfgPath)
	if code != exitOK || !strings.Contains(out, "running on the directory of Example Claude A") || !strings.Contains(out, "from a command run in a BB thread") || strings.Contains(out+errs, claudeDir) {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	// The plugin passes the directory itself; an empty one is the default login.
	if code, out, _ := run("note", "-c", cfgPath, "--source", "plugin", "--account-dir", filepath.Join(root, "example-z")); code != exitOK || !strings.Contains(out, "a directory no saved account names") || !strings.Contains(out, "from the BB plugin") {
		t.Fatalf("%d %q", code, out)
	}
	if code, out, _ := run("note", "-c", cfgPath, "--provider", "codex", "--source", "plugin"); code != exitOK || !strings.Contains(out, "account (BB's Codex threads): running on the codex default login, saved as Example Codex") {
		t.Fatalf("%d %q", code, out)
	}
	for _, bad := range [][]string{{}, {"show"}, {"note"}, {"note", "-c", cfgPath, "--account-dir", claudeDir}, {"note", "-c", cfgPath, "--source", "guess"}, {"note", "-c", cfgPath, "--provider", "example-other"}} {
		if code, _, _ := run(bad...); code != exitUsage {
			t.Fatalf("%v: exit %d", bad, code)
		}
	}
	if code, _, errs := run("note", "-c", cfgPath, "--source", "plugin", "--account-dir", "relative"); code != exitFailed || !strings.Contains(errs, "not an absolute path") {
		t.Fatalf("%d %s", code, errs)
	}
}
