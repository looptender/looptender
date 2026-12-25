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
		o := state.RouteAccountObservation{Provider: provider, Selection: "explicit_directory", DirectoryDigest: state.RouteDirectoryDigest(key, provider, dir), ObservedAt: now.Add(-age), Source: state.RouteAccountFromSupervisor}
		return &state.RouteAccount{SchemaVersion: 1, Key: key, Observations: []state.RouteAccountObservation{o}}
	}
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
		{"no record", "claude-code", nil, nil, catalog, logins, "unknown", "not_observed", "", "unknown: nothing has been observed. `looptender route-account note -c CONFIG`, run in one of BB's Claude threads, records the directory BB gives it (CLAUDE_CONFIG_DIR), or that it runs on Claude's default login."},
		{"a record that cannot be read", "claude-code", nil, errors.New("x"), catalog, logins, "unknown", "record_unreadable", "", "unknown: the saved observation could not be read."},
		{"observed for another provider only: nothing is inferred", "codex", record("claude-code", dirA, time.Minute), nil, catalog, logins, "unknown", "not_observed", "", "unknown: nothing has been observed. `looptender route-account note -c CONFIG`, run in one of BB's Claude threads, records the directory BB gives it (CLAUDE_CONFIG_DIR), or that it runs on Claude's default login."},
		{"an entry on the default login is never the match for a directory", "codex", record("codex", dirA, time.Minute), nil, catalog, logins, "no_entry", "", "", "running on a directory no saved account names."},
		{"one entry names the directory", "claude-code", record("claude-code", dirA, time.Minute), nil, catalog, logins, "directory_of", "", idA, "running on the directory of Example A · login last checked 2030-01-01"},
		{"its login was different at the check before", "claude-code", record("claude-code", dirA, time.Minute), nil, catalog, changed, "directory_of", "", idA, "running on the directory of Example A · login last checked 2030-01-01, when it was a different login than on 2029-12-30"},
		{"no fingerprint: the sign-in check's date", "claude-code", record("claude-code", dirB, time.Minute), nil, catalog, logins, "directory_of", "", idB, "running on the directory of Example B · login last checked 2029-12-30"},
		{"never checked", "claude-code", record("claude-code", dirA, time.Minute), nil, catalog, nil, "directory_of", "", idA, "running on the directory of Example A · login never checked"},
		{"a directory no entry names", "claude-code", record("claude-code", filepath.Join(root, "example-z"), time.Minute), nil, catalog, logins, "no_entry", "", "", "running on a directory no saved account names."},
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
	if got := observeRouteAccount("claude-code", record("claude-code", dirA, 3*time.Hour), nil, catalog, logins, now); got.Seen != "seen 3 h ago, in the environment a supervisor was started with" {
		t.Fatalf("%q", got.Seen)
	}
	_ = idC
	if got := observeRouteAccount("claude-code", record("claude-code", filepath.Join(root, "example-z"), time.Minute), nil, catalog, nil, now); got.Command != `looptender accounts add --label NAME --provider claude-code --selection explicit_directory --account-dir "$CLAUDE_CONFIG_DIR"` {
		t.Fatalf("%q", got.Command)
	}
	for _, c := range []struct {
		a    config.Agent
		want bool
	}{
		{config.Agent{Adapter: "bb", Provider: "claude-code", BB: &config.BB{Thread: "thr_example0001"}}, true},
		{config.Agent{Adapter: "bb", Provider: "codex", BB: &config.BB{Thread: "thr_example0001"}}, false},
		{config.Agent{Adapter: "bb", Provider: "example-other", BB: &config.BB{Thread: "thr_example0001"}}, false},
		{config.Agent{Adapter: "claude", Provider: "claude-code"}, false},
	} {
		if observedProvider(c.a) != c.want {
			t.Errorf("%+v", c.a)
		}
	}
}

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
	seen := now.Add(-3 * time.Hour)
	on := &observedAccount{State: observedDirectoryOf, Provider: "claude-code", Card: idA, Label: "Example A", ObservedAt: &seen}
	want := "A BB Claude thread was on the directory of Example A 3 h ago (weekly limit (all models), resets 5 Jan 04:00 UTC); Example C has 62% left, read 20 min ago."
	if got := observedLimitReason(on, u, cards, now); got != want {
		t.Fatalf("\n got %q\nwant %q", got, want)
	}
	if got := observedLimitReason(on, u, cards[:1], now); got != "A BB Claude thread was on the directory of Example A 3 h ago (weekly limit (all models), resets 5 Jan 04:00 UTC); no other saved Claude account has a reading." {
		t.Fatalf("%q", got)
	}
	passed := *u
	passed.ResetPassed = true
	if got := observedLimitReason(on, &passed, cards, now); !strings.Contains(got, "(weekly limit (all models), its reset has passed); Example C has 62% left") {
		t.Fatalf("%q", got)
	}
	_ = idD
	long := func(c string) string { return "Example " + strings.Repeat(c, 112) }
	wide := []accounts.Card{{ID: idA, Label: long("a"), Provider: "claude-code", Quota: quota(100)}, {ID: idB, Label: long("b"), Provider: "claude-code", Quota: quota(38)}}
	old := now.Add(-23 * time.Hour)
	longest := &usageLimitStatus{Words: "weekly limit (claude-example-model-with-a-long-name)", ResetsAt: time.Date(2030, 12, 25, 14, 0, 0, 0, time.UTC)}
	line := observedLimitReason(&observedAccount{State: observedDirectoryOf, Provider: "claude-code", Card: idA, Label: long("a"), ObservedAt: &old}, longest, wide, now)
	if n := len([]rune(line)); n > 180 || !strings.HasSuffix(line, "has 62% left, read 20 min ago.") || !strings.Contains(line, "Example aaa") || !strings.Contains(line, "Example bbb") {
		t.Fatalf("%d characters: %q", n, line)
	}
	for name, o := range map[string]*observedAccount{"nothing": nil, "unknown": {State: observedUnknown, Reason: "stale"}, "no entry": {State: observedNoEntry}, "a state from another build": {State: "inherited_login", Label: "Example"}} {
		if got := observedLimitReason(o, u, cards, now); got != "" {
			t.Fatalf("%s: %q", name, got)
		}
	}
	if got := observedLimitReason(on, nil, cards, now); got != "" {
		t.Fatalf("no limit: %q", got)
	}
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
	if _, err := state.NoteRouteAccount(stateDir, "claude-code", claudeDir, state.RouteAccountFromSupervisor, now.Add(-5*time.Minute), now.Add(-5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	got := describeRouteAccount(stateDir, agent, now)
	if got.State != observedDirectoryOf || got.Label != "Example Claude A" || got.Text != "running on the directory of Example Claude A · login never checked" {
		t.Fatalf("%+v", got)
	}
	var b strings.Builder
	printRouteAccount(&b, got, now)
	if b.String() != "account (a BB Claude thread): running on the directory of Example Claude A · login never checked (seen 5 min ago, in the environment a supervisor was started with)\n" {
		t.Fatalf("%q", b.String())
	}
	raw, _ := json.Marshal(statusOut{RouteAccount: got})
	if !strings.Contains(string(raw), `"routeAccount":{"state":"directory_of"`) || strings.Contains(string(raw), claudeDir) {
		t.Fatalf("%s", raw)
	}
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
	dirB := filepath.Join(filepath.Dir(claudeDir), "claude-example-b")
	if err := accounts.Update(catalogDir, func(f *accounts.File) error {
		f.Entries = append(f.Entries, accounts.NewEntry(*f, accounts.Entry{Label: "Example Claude B", Provider: "claude-code", Mode: "explicit_directory", Directory: dirB, CLI: catalog.Entries[0].CLI, Workdir: catalog.Entries[0].Workdir}, "", now, nil))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if catalog, err = accounts.Load(catalogDir); err != nil {
		t.Fatal(err)
	}
	idA, idB := catalog.Entries[0].ID, catalog.Entries[len(catalog.Entries)-1].ID
	in.Catalog = &catalog
	onB := agent
	onB.Account = idB
	byB := accounts.CheckRoute(&catalog, onB)
	b.Reset()
	printRouteAccount(&b, describeRouteAccount(stateDir, onB, now), now)
	if b.String() != "account (a BB Claude thread): using the directory for Example Claude A, but its route names Example Claude B · unclear whose limits apply · login never checked (seen 5 min ago, in the environment a supervisor was started with)\n" {
		t.Errorf("%q", b.String())
	}
	o := dockObservedAccount(in, onB, &byB, now)
	if o == nil || !o.Differs || o.Card != idA || o.Configured != "Example Claude B" || o.Text != "using the directory for Example Claude A, but its route names Example Claude B · unclear whose limits apply · login never checked" {
		t.Fatalf("a stated route observed on another account shows no mismatch: %+v", o)
	}
	in.Logins = map[string]accounts.LoginEntry{idA: {ID: idA, Last: accounts.LoginMark{Fingerprint: "fp-example", At: now}}, idB: {ID: idB, Last: accounts.LoginMark{Fingerprint: "fp-example", At: now}}}
	if o := dockObservedAccount(in, onB, &byB, now); o != nil {
		t.Fatalf("two entries with one login were flagged: %+v", o)
	}
	in.Logins = nil
	if l := dockCurrentRouteAccount([]dockChainEntry{{ObservedAccount: nil}, {Current: true, ObservedAccount: o}}); l != o {
		t.Fatalf("the loop's account is not its current route's: %+v", l)
	}
	if l := dockCurrentRouteAccount([]dockChainEntry{{ObservedAccount: o}, {}}); l != o {
		t.Fatalf("with no current route the first is used: %+v", l)
	}
	other := filepath.Join(filepath.Dir(claudeDir), "claude-example-z")
	if _, err := state.NoteRouteAccount(stateDir, "claude-code", other, state.RouteAccountFromThread, now, now); err != nil {
		t.Fatal(err)
	}
	b.Reset()
	printRouteAccount(&b, describeRouteAccount(stateDir, agent, now), now)
	if !strings.Contains(b.String(), "running on a directory no saved account names.") || !strings.Contains(b.String(), `to save it as an account, in a BB thread: looptender accounts add --label NAME --provider claude-code --selection explicit_directory --account-dir "$CLAUDE_CONFIG_DIR"`) || strings.Contains(b.String(), other) {
		t.Fatalf("%q", b.String())
	}
	if u := describeUsageLimit(&state.UsageLimit{Target: state.Primary, Provider: "claude-code", Window: decide.CleanLimitWindow("seven_day", "Weekly limit", "seven_day"), ResetsAt: now.Add(time.Hour), ObservedAt: now}, &config.Config{}, "", now); u == nil || u.Account != nil {
		t.Fatalf("%+v", u)
	}
}

func TestRouteAccountNoteCommand(t *testing.T) {
	catalogDir, claudeDir := usageCatalogFixture(t)
	observedAccountsDir = catalogDir
	t.Cleanup(func() { observedAccountsDir = "" })
	root := t.TempDir()
	t.Chdir(root)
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
	recorded := func() *state.RouteAccount {
		rec, err := state.LoadRouteAccount(stateDir)
		if err != nil {
			t.Fatal(err)
		}
		return rec
	}
	for _, c := range []struct{ name, thread, marker, dir, want string }{
		{"not a BB thread", "", "1", claudeDir, "not a BB thread running Claude Code"},
		{"a BB thread of another provider", "thr_example0002", "", claudeDir, "not a BB thread running Claude Code"},
		{"not a path", "thr_example0001", "1", "relative", "not an absolute path"},
		{"another BB Claude thread", "thr_example0002", "1", claudeDir, "not the loop's own BB thread"},
	} {
		t.Setenv("BB_THREAD_ID", c.thread)
		t.Setenv("CLAUDECODE", c.marker)
		t.Setenv("CLAUDE_CONFIG_DIR", c.dir)
		if code, _, errs := run("note", "-c", cfgPath); code != exitFailed || !strings.Contains(errs, c.want) || recorded() != nil {
			t.Fatalf("%s: %d %s", c.name, code, errs)
		}
	}
	for _, p := range []string{"claude-code", "codex"} {
		for _, name := range accounts.LoginSelectors(p, accounts.EnvironmentNames(os.Environ())) {
			t.Setenv(name, "")
		}
	}
	for _, name := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_PROFILE", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_OAUTH_REFRESH_TOKEN", "ANTHROPIC_EXAMPLE_NEW"} {
		for _, dir := range []string{"", claudeDir} {
			t.Setenv("BB_THREAD_ID", "thr_example0001")
			t.Setenv("CLAUDECODE", "1")
			t.Setenv("CLAUDE_CONFIG_DIR", dir)
			t.Setenv(name, "example-value")
			if code, _, errs := run("note", "-c", cfgPath); code != exitFailed || !strings.Contains(errs, name+" is set") || recorded() != nil {
				t.Fatalf("%s with %q: %d %s", name, dir, code, errs)
			}
			t.Setenv(name, "")
		}
	}
	t.Setenv("BB_THREAD_ID", "thr_example0001")
	t.Setenv("CLAUDECODE", "1")
	t.Setenv("CLAUDE_CONFIG_DIR", claudeDir)
	code, out, errs := run("note", "-c", cfgPath)
	if code != exitOK || !strings.Contains(out, "running on the directory of Example Claude A") || !strings.Contains(out, "in a BB thread's turn") || strings.Contains(out+errs, claudeDir) {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	before := recorded()
	for _, bad := range [][]string{{}, {"show"}, {"note"}, {"note", "-c", cfgPath, "--account-dir", filepath.Join(root, "example-z")}, {"note", "-c", cfgPath, "--source", "plugin"},
		{"note", "-c", cfgPath, "--source", "plugin", "--account-dir", filepath.Join(root, "example-z")}, {"note", "-c", cfgPath, "--provider", "codex"}, {"note", "-c", cfgPath, "extra"}} {
		if code, _, _ := run(bad...); code != exitUsage {
			t.Fatalf("%v: exit %d", bad, code)
		}
	}
	if after := recorded(); len(after.Observations) != 1 || after.Observations[0] != before.Observations[0] {
		t.Fatalf("a refused command changed the record: %+v", after)
	}
	codexCfg := filepath.Join(root, "codex.yaml")
	if err := os.WriteFile(codexCfg, []byte(strings.Replace(strings.Replace(body, "claude-code", "codex", 1), "state_dir: state", "state_dir: state-codex", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if c, err := config.Load(codexCfg); err != nil || c.Loop.Agent.Provider != "codex" {
		t.Fatalf("the Codex fixture: %v", err)
	}
	if code, _, errs := run("note", "-c", codexCfg); code != exitFailed || !strings.Contains(errs, "only a BB loop on Claude Code") {
		t.Fatalf("%d %s", code, errs)
	}
	if _, err := os.Stat(filepath.Join(root, "state-codex", state.RouteAccountFileName)); err == nil {
		t.Fatal("recorded for a Codex loop")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	defaultCfg := filepath.Join(root, "default.yaml")
	if err := os.WriteFile(defaultCfg, []byte(strings.Replace(body, "state_dir: state", "state_dir: state-default", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "state-default"), 0o700); err != nil {
		t.Fatal(err)
	}
	code, out, errs = run("note", "-c", defaultCfg)
	if code != exitOK || !strings.Contains(out, "--selection inherited") || strings.Contains(out+errs, home) {
		t.Fatalf("the default login: %d %q %q", code, out, errs)
	}
	rec, err := state.LoadRouteAccount(filepath.Join(root, "state-default"))
	if err != nil || rec == nil {
		t.Fatalf("%+v %v", rec, err)
	}
	inherited, ok := rec.For("claude-code")
	if !ok || inherited.Selection != state.RouteAccountInherited || inherited.DirectoryDigest != "" {
		t.Fatalf("%+v", inherited)
	}
	for !time.Now().After(inherited.ObservedAt) {
		time.Sleep(time.Millisecond)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	code, out, errs = run("note", "-c", defaultCfg)
	if code != exitOK || !strings.Contains(out, "--selection explicit_directory") {
		t.Fatalf("a directory set to the default: %d %q %q", code, out, errs)
	}
	rec, _ = state.LoadRouteAccount(filepath.Join(root, "state-default"))
	if o, ok := rec.For("claude-code"); !ok || o.Selection != state.RouteAccountExplicit || o.DirectoryDigest != state.RouteDirectoryDigest(rec.Key, "claude-code", filepath.Join(home, ".claude")) {
		t.Fatalf("%+v", o)
	}
}

func TestObservedAccountAgainstTheRoutesAccount(t *testing.T) {
	now := time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC)
	key := strings.Repeat("ab", 32)
	root := t.TempDir()
	dirA, dirB := filepath.Join(root, "example-a"), filepath.Join(root, "example-b")
	idA, idB := strings.Repeat("a", 32), strings.Repeat("b", 32)
	catalog := &accounts.File{SchemaVersion: 1, Salt: strings.Repeat("cd", 32), Entries: []accounts.Entry{
		{ID: idA, Label: "Example A", Provider: "claude-code", Mode: "explicit_directory", Directory: dirA},
		{ID: idB, Label: "Example B", Provider: "claude-code", Mode: "explicit_directory", Directory: dirB},
	}}
	record := func(dir string) *state.RouteAccount {
		o := state.RouteAccountObservation{Provider: "claude-code", Selection: "explicit_directory", DirectoryDigest: state.RouteDirectoryDigest(key, "claude-code", dir), ObservedAt: now.Add(-time.Hour), Source: state.RouteAccountFromThread}
		return &state.RouteAccount{SchemaVersion: 1, Key: key, Observations: []state.RouteAccountObservation{o}}
	}
	for _, c := range []struct {
		name, stated string
		rec          *state.RouteAccount
		differs      bool
		text         string
	}{
		{"the route names the observed account", idA, record(dirA), false, "running on the directory of Example A · login never checked"},
		{"the route names another account", idA, record(dirB), true, "using the directory for Example B, but its route names Example A · unclear whose limits apply · login never checked"},
		{"a directory no saved account names", idA, record(filepath.Join(root, "example-z")), true, "running on a directory no saved account names, not Example A that its route names."},
		{"no account named on the route", "", record(dirB), false, "running on the directory of Example B · login never checked"},
		{"nothing observed", idA, nil, false, "unknown: nothing has been observed."},
		{"the route names an account the catalog lacks", strings.Repeat("f", 32), record(dirB), true, "using the directory for Example B, but its route names " + strings.Repeat("f", 32) + " · unclear whose limits apply"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := observeRouteAccount("claude-code", c.rec, nil, catalog, nil, now).againstConfigured(c.stated, catalog, nil)
			if got.Differs != c.differs || !strings.HasPrefix(got.Text, c.text) {
				t.Fatalf("%+v", got)
			}
			if c.differs && got.Configured == "" {
				t.Fatalf("no configured account named: %+v", got)
			}
			if strings.Contains(got.Text, root) {
				t.Fatal("a directory path reached the text")
			}
		})
	}
	checked := now.Add(-24 * time.Hour)
	logins := map[string]accounts.LoginEntry{idB: {Last: accounts.LoginMark{At: checked}}}
	got := observeRouteAccount("claude-code", record(dirB), nil, catalog, logins, now).againstConfigured(idA, catalog, logins)
	if got.LoginCheckedAt == nil || !got.LoginCheckedAt.Equal(checked) || got.Text != "using the directory for Example B, but its route names Example A · unclear whose limits apply · login last checked 2030-01-01" {
		t.Fatalf("previously checked login: %+v", got)
	}
}

func TestObservedDefaultLoginCountsTowardTheMarkedAccount(t *testing.T) {
	now := time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC)
	key := strings.Repeat("ab", 32)
	root := t.TempDir()
	t.Setenv("HOME", root)
	idA, idB := strings.Repeat("a", 32), strings.Repeat("b", 32)
	catalog := func(mark bool) *accounts.File {
		return &accounts.File{SchemaVersion: 1, Salt: strings.Repeat("cd", 32), Entries: []accounts.Entry{
			{ID: idA, Label: "Example A", Provider: "claude-code", Mode: "explicit_directory", Directory: filepath.Join(root, "example-a"), DefaultLogin: mark},
			{ID: idB, Label: "Example B", Provider: "claude-code", Mode: "explicit_directory", Directory: filepath.Join(root, "example-b")},
		}}
	}
	o := state.RouteAccountObservation{Provider: "claude-code", Selection: state.RouteAccountInherited, ObservedAt: now.Add(-time.Hour), Source: state.RouteAccountFromThread}
	rec := &state.RouteAccount{SchemaVersion: 1, Key: key, Observations: []state.RouteAccountObservation{o}}
	for _, c := range []struct {
		name string
		mark bool
		text string
	}{
		{"with a mark the default login is that account", true, "running on the directory of Example A"},
		{"without a mark the default login names no account", false, "running on the default login, which no saved account names."},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := observeRouteAccount("claude-code", rec, nil, catalog(c.mark), nil, now)
			if !strings.HasPrefix(got.Text, c.text) {
				t.Fatalf("%+v", got)
			}
		})
	}
}
