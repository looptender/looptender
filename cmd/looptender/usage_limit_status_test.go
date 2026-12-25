package main

import (
	"encoding/json"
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

func usageCatalogFixture(t *testing.T) (catalogDir, claudeDir string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	catalogDir = filepath.Join(root, "catalog")
	claudeDir = filepath.Join(root, "claude-example-a")
	cli := filepath.Join(root, "fixture-cli")
	for _, d := range []string{claudeDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(cli, []byte("fictional stand-in"), 0o700); err != nil {
		t.Fatal(err)
	}
	err = accounts.Update(catalogDir, func(f *accounts.File) error {
		a := accounts.NewEntry(*f, accounts.Entry{Label: "Example Claude A", Provider: "claude-code", Mode: "explicit_directory", Directory: claudeDir, CLI: cli, Workdir: root}, "", time.Now().UTC(), nil)
		f.Entries = append(f.Entries, a)
		c := accounts.NewEntry(*f, accounts.Entry{Label: "Example Codex", Provider: "codex", Mode: "inherited", CLI: cli, Workdir: root}, "", time.Now().UTC(), nil)
		f.Entries = append(f.Entries, c)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	usageAccountsDir = catalogDir
	t.Cleanup(func() { usageAccountsDir = "" })
	return catalogDir, claudeDir
}

func TestUsageLimitSaysWhatIsLimitedAndWhatToDo(t *testing.T) {
	catalogDir, claudeDir := usageCatalogFixture(t)
	now := time.Date(2026, 11, 23, 5, 0, 0, 0, time.UTC)
	cfg := &config.Config{}
	cfg.Loop.Agent = config.Agent{Adapter: "bb", Provider: "claude-code", BB: &config.BB{Thread: "thr_example0001"}}
	u := &state.UsageLimit{Target: state.Primary, Provider: "claude-code", Window: decide.CleanLimitWindow("seven_day", "Weekly limit", "seven_day"),
		ResetsAt: now.Add(100 * time.Hour), ObservedAt: now.Add(-time.Minute), ConfigDir: claudeDir}
	st := describeUsageLimit(u, cfg, "", now)
	if st == nil || st.Window != "weekly" || st.Words != "weekly limit (all models)" || st.ResetPassed || st.Account == nil || st.Account.Label != "Example Claude A" || st.Account.Match != "supervisor_directory" ||
		!strings.Contains(st.Account.Caveat, "may since have been logged in to another account") || st.Account.Handle == "" || st.OtherAccounts != 1 {
		t.Fatalf("%+v", st)
	}
	if len(st.Others) != 1 || st.Others[0].Label != "Example Codex" || st.Others[0].SameProvider || st.Others[0].Quota == "" {
		t.Fatalf("others %+v", st.Others)
	}
	if len(st.Actions) != 2 || st.Actions[0].Kind != "login_bb_directory" || st.Actions[0].Command != printedForTest("CLAUDE_CONFIG_DIR", claudeDir, "claude auth login") ||
		st.Actions[1].Kind != "arm_takeover" || !strings.Contains(st.Actions[1].Text, "codex") || st.Actions[1].Command != "looptender fallbacks arm -c CONFIG" {
		t.Fatalf("actions %+v", st.Actions)
	}
	pub := st.public()
	raw, _ := json.Marshal(pub)
	if strings.Contains(string(raw), filepath.Base(claudeDir)) || strings.Contains(string(raw), "Example") || strings.Contains(string(raw), `"others"`) || pub.Account.Handle != st.Account.Handle || pub.Actions[0].Command != printedForTest("CLAUDE_CONFIG_DIR", "<BB's Claude directory>", "claude auth login") {
		t.Fatalf("public form carries a path or the wrong command: %s", raw)
	}
	catalog, err := accounts.Load(catalogDir)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Loop.Agent.Account = catalog.Entries[0].ID
	if st := describeUsageLimit(u, cfg, "", now); st.Account == nil || st.Account.Match != "route_account" || st.Account.Caveat != "" {
		t.Fatalf("route account: %+v", st.Account)
	}
	var b strings.Builder
	printUsageLimit(&b, st, now)
	if !strings.Contains(b.String(), "account at the limit: probably Example Claude A. This is the catalog entry for the Claude directory this supervisor was started with") ||
		!strings.Contains(b.String(), "other account: Example Codex (codex)") {
		t.Fatalf("%s", b.String())
	}
	cfg.Loop.Agent.Account = ""
	none := *u
	none.ConfigDir = ""
	if st := describeUsageLimit(&none, cfg, "", now.Add(time.Second)); st.Account != nil || st.AccountUnknown != "bb_directory_unknown" || !strings.Contains(st.AccountUnknownText, "BB does not say which Claude directory") {
		t.Fatalf("no directory: %+v", st)
	}
	cfg.FallbackSet = &config.Fallbacks{Candidates: []config.Candidate{{ID: "new-conversation-codex", Agent: config.Agent{Adapter: "bb", Provider: "codex", BB: &config.BB{NewThread: true}}}}}
	if st := describeUsageLimit(u, cfg, "paused", now); len(st.Actions) != 1 || st.Held != "paused" {
		t.Fatalf("%+v", st)
	}
	if describeUsageLimit(nil, cfg, "", now) != nil {
		t.Fatal("a status without a limit")
	}
}

func TestPanelListUsageLimitCarriesNoPath(t *testing.T) {
	_, claudeDir := usageCatalogFixture(t)
	cfg := &config.Config{}
	cfg.Loop.Agent = config.Agent{Adapter: "bb", Provider: "claude-code", BB: &config.BB{Thread: "thr_example0001"}}
	u := &state.UsageLimit{Target: state.Primary, Provider: "claude-code", Window: decide.CleanLimitWindow("five_hour", "", ""),
		ResetsAt: dockNow.Add(2 * time.Hour), ObservedAt: dockNow.Add(-time.Minute), ConfigDir: claudeDir}
	in := dockEvidence{controls: &clientControls{Enabled: true}}.input()
	in.Client.Snapshot.UsageLimit = describeUsageLimit(u, cfg, "", dockNow)
	in.Daemon = daemonStatus{State: "responsive"}
	r := buildDockReport([]dockInput{in}, dockNow, time.Minute, defaultStaleAfter, false, true, 0, true)
	l := r.Loops[0]
	if l.State != "waiting_on_limit" || l.Waiting == nil || l.Waiting.Kind != "limit" || !strings.Contains(l.Detail, "5-hour limit") {
		t.Fatalf("%s %q %+v", l.State, l.Detail, l.Waiting)
	}
	list := buildPanelList(r)
	raw, _ := json.Marshal(list)
	row := list.Loops[0]
	if list.UsageLimitWords == nil || list.UsageLimitWords.Match["supervisor_directory"] != usageSupervisorDirCaveat || list.UsageLimitWords.Actions["login_bb_directory"].Command == "" ||
		len(row.UsageLimit.Actions) != 2 || row.UsageLimit.Actions[0].Text != "" || row.UsageLimit.Account.Caveat != "" {
		t.Fatalf("panel list words once, codes per loop: %s", raw)
	}
	if strings.Contains(string(raw), claudeDir) || row.UsageLimit == nil || row.UsageLimit.Window != "five_hour" || row.UsageLimit.Account == nil || row.UsageLimit.Account.Handle == "" ||
		strings.Contains(string(raw), "Example Claude A") || strings.Contains(string(raw), `"others"`) || row.UsageLimit.OtherAccounts != 1 {
		t.Fatalf("panel list: %s", raw)
	}
}

func TestUsageLimitReadsTheCatalogOncePerRead(t *testing.T) {
	_, claudeDir := usageCatalogFixture(t)
	cfg := &config.Config{}
	cfg.Loop.Agent = config.Agent{Adapter: "bb", Provider: "claude-code", BB: &config.BB{Thread: "thr_example0001"}}
	u := &state.UsageLimit{Target: state.Primary, Window: decide.CleanLimitWindow("five_hour", "", ""), ResetsAt: dockNow.Add(time.Hour), ObservedAt: dockNow, ConfigDir: claudeDir}
	before := usageCatalogReads
	for range 20 {
		describeUsageLimit(u, cfg, "", dockNow)
	}
	describeUsageLimit(u, cfg, "", dockNow.Add(time.Minute))
	if n := usageCatalogReads - before; n != 2 {
		t.Fatalf("%d catalog reads for two reads", n)
	}
}

func TestStatusNamesAnotherRoutesLimitAndNothingElseReadsItAsTheLoops(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	env := newStudioWorkTestEnv(t, "claude-opus-5-5", "high", 2, 6)
	reset := now.Add(26 * time.Hour)
	if err := state.SaveUsageLimit(env.entry.StateDir, nil,
		state.UsageLimit{Target: "example-b", Provider: "claude-code", ResetsAt: reset, ObservedAt: now},
		state.UsageLimit{Target: "route-past-reset", Provider: "codex", ResetsAt: now.Add(-time.Hour), ObservedAt: now}); err != nil {
		t.Fatal(err)
	}
	code, out, errs := runCLIForCortexInitTest("status", "-c", env.entry.ConfigPath)
	if code != exitOK || !strings.Contains(out, "usage limit on another route: example-b, resets "+reset.Format(time.RFC3339)) || strings.Contains(out, "route-past-reset") || strings.Contains(out, "usage limit: ") {
		t.Fatalf("status: %d\n%s%s", code, out, errs)
	}
	cfg, err := config.Load(env.entry.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if u, err := state.LoadUsageLimit(env.entry.StateDir); err != nil || describeUsageLimit(u, cfg, "", now) != nil {
		t.Fatalf("shown as the loop's limit: %+v %v", u, err)
	}
}
