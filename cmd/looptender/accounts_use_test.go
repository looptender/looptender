package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/accountuse"
	"github.com/looptender/looptender/internal/allowance"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/userdir"
)

// isolateAccountUseTestUserDir isolates HOME, USERPROFILE, XDG_*, APPDATA,
// LOCALAPPDATA, and registry directories into root and asserts that
// userdir.Config() and userdir.State() stay strictly inside root.
func isolateAccountUseTestUserDir(t *testing.T, root string) (accountsDir, regDir string) {
	t.Helper()
	home := filepath.Join(root, "home")
	xdgCfg := filepath.Join(root, "xdg-cfg")
	xdgState := filepath.Join(root, "xdg-state")
	appData := filepath.Join(root, "appdata")
	localAppData := filepath.Join(root, "localappdata")
	regDir = filepath.Join(root, "registry")
	for _, d := range []string{home, xdgCfg, xdgState, appData, localAppData, regDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", xdgCfg)
	t.Setenv("XDG_STATE_HOME", xdgState)
	t.Setenv("APPDATA", appData)
	t.Setenv("LOCALAPPDATA", localAppData)
	t.Setenv("LOOPTENDER_REGISTRY_DIR", regDir)
	t.Setenv("KEEPGOING_REGISTRY_DIR", "")

	cfgHome, err := userdir.Config()
	if err != nil {
		t.Fatalf("userdir.Config: %v", err)
	}
	if !pathWithin(root, cfgHome) {
		t.Fatalf("userdir.Config() %q escaped test root %q", cfgHome, root)
	}
	stHome, err := userdir.State()
	if err != nil {
		t.Fatalf("userdir.State: %v", err)
	}
	if !pathWithin(root, stHome) {
		t.Fatalf("userdir.State() %q escaped test root %q", stHome, root)
	}
	accountsDir = filepath.Join(cfgHome, "accounts")
	if err := os.MkdirAll(accountsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	return accountsDir, regDir
}

func writeTestLoopConfig(t *testing.T, dir, name, accountID string) (cfgPath, stateDir string) {
	t.Helper()
	stateDir = filepath.Join(dir, "state")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	accountLine := ""
	if accountID != "" {
		accountLine = fmt.Sprintf("  account: %q\n", accountID)
	}
	cfgPath = filepath.Join(dir, "looptender.yaml")
	yaml := fmt.Sprintf(`version: 1
loop:
  name: %s
  state_dir: %q
  adapter: bb
  provider: claude-code
%s  bb:
    thread: thr_example_%s
  prompt: "Fictional task"
`, name, stateDir, accountLine, name)
	if err := os.WriteFile(cfgPath, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	return cfgPath, stateDir
}

func TestAccountsUseCommandAndPanelListIntegration(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	accountsDir, regDir := isolateAccountUseTestUserDir(t, root)
	t.Setenv("BB_THREAD_ID", "")

	// Use a sentinel CLI path that does not exist (and would fail if executed)
	// to prove `accounts use` and `panel list --offline` make zero provider calls.
	fakeCLI := filepath.Join(root, "never-exec-claude")
	workdir := filepath.Join(root, "workdir")
	dirA := filepath.Join(root, "claude-alpha")
	dirAMirror := filepath.Join(root, "claude-alpha-mirror")
	dirB := filepath.Join(root, "claude-beta")
	for _, d := range []string{workdir, dirA, dirAMirror, dirB} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	now := time.Now().UTC().Truncate(time.Second)
	envVars := os.Environ()
	var eA, eAMirror, eB accounts.Entry
	if err := accounts.Update(accountsDir, func(f *accounts.File) error {
		eA = accounts.NewEntry(*f, accounts.Entry{
			Label: "Alpha", Provider: "claude-code", Mode: "explicit_directory",
			CLI: fakeCLI, Directory: dirA, Workdir: workdir,
		}, "", now.Add(-time.Hour), envVars)
		eAMirror = accounts.NewEntry(*f, accounts.Entry{
			Label: "Alpha Mirror", Provider: "claude-code", Mode: "explicit_directory",
			CLI: fakeCLI, Directory: dirAMirror, Workdir: workdir,
		}, "", now.Add(-time.Hour), envVars)
		eB = accounts.NewEntry(*f, accounts.Entry{
			Label: "Beta", Provider: "claude-code", Mode: "explicit_directory",
			CLI: fakeCLI, Directory: dirB, Workdir: workdir,
		}, "", now.Add(-time.Hour), envVars)
		f.Entries = append(f.Entries, eA, eAMirror, eB)
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	cat, err := accounts.Load(accountsDir)
	if err != nil {
		t.Fatal(err)
	}
	sharedFP := accounts.LoginFingerprint(cat, "claude-code", "shared@example.com")
	otherFP := accounts.LoginFingerprint(cat, "claude-code", "other@example.com")
	if err := accounts.RecordLogin(accountsDir, eA.ID, sharedFP, now.Add(-30*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := accounts.RecordLogin(accountsDir, eAMirror.ID, sharedFP, now.Add(-30*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := accounts.RecordLogin(accountsDir, eB.ID, otherFP, now.Add(-30*time.Minute)); err != nil {
		t.Fatal(err)
	}

	// Publish saved Claude quota readings (Alpha Mirror has newer 88% used / 12% left; Beta has 29% used / 71% left).
	reset5h := now.Add(2 * time.Hour)
	reset7d := now.Add(5 * 24 * time.Hour)
	dur5h := accountuse.FiveHourDurationMinutes
	dur7d := accountuse.WeeklyDurationMinutes
	publish := func(e accounts.Entry, at time.Time, used5h, used7d float64) {
		t.Helper()
		bound, ok := accounts.Bound(cat, e, envVars)
		if !ok {
			t.Fatalf("entry %s unbound", e.Label)
		}
		att := accounts.QuotaAttempt{
			At: at,
			Details: &accounts.QuotaDetails{
				Buckets: []accounts.QuotaBucket{
					{Key: "five_hour", Windows: []accounts.QuotaMeter{{Name: "primary", UsedPercent: used5h, DurationMinutes: &dur5h, ResetsAt: &reset5h}}},
					{Key: "seven_day", Windows: []accounts.QuotaMeter{{Name: "primary", UsedPercent: used7d, DurationMinutes: &dur7d, ResetsAt: &reset7d}}},
				},
			},
		}
		if err := accounts.PublishClaudeQuota(accountsDir, e, bound, att, envVars, func() error { return nil }); err != nil {
			t.Fatalf("PublishClaudeQuota %s: %v", e.Label, err)
		}
	}
	publish(eA, now.Add(-20*time.Minute), 70, 35)
	publish(eAMirror, now.Add(-4*time.Minute), 88, 38)
	publish(eB, now.Add(-6*time.Minute), 29, 20)

	// Register 4 loops:
	// 1. loop-stated: stated account = Alpha, plus health.json UsageHistory for 5h slope.
	cfg1, state1 := writeTestLoopConfig(t, filepath.Join(root, "loops", "loop-stated"), "loop-stated", eA.ID)
	if _, err := registry.Add(regDir, "loop-stated", cfg1, state1); err != nil {
		t.Fatal(err)
	}
	hf := &health.Registry{
		Candidates: map[string]*health.Entry{
			"primary": {
				UsageHistory: &allowance.History{
					Identity: "example-ident",
					Windows: []allowance.Series{{
						Key:      "five_hour",
						ResetsAt: reset5h,
						Samples: []allowance.Sample{
							{At: now.Add(-35 * time.Minute), Used: 0.58},
							{At: now.Add(-20 * time.Minute), Used: 0.72},
						},
					}},
				},
			},
		},
	}
	if err := hf.Save(state1); err != nil {
		t.Fatal(err)
	}

	// 2. loop-observed: no stated account, fresh observed route-account.json matching Alpha Mirror (<=24h).
	cfg2, state2 := writeTestLoopConfig(t, filepath.Join(root, "loops", "loop-observed"), "loop-observed", "")
	if _, err := registry.Add(regDir, "loop-observed", cfg2, state2); err != nil {
		t.Fatal(err)
	}
	if _, err := state.NoteRouteAccount(state2, "claude-code", dirAMirror, state.RouteAccountFromThread, now.Add(-30*time.Minute), now); err != nil {
		t.Fatal(err)
	}

	// 3. loop-stale: observed route-account.json >24h old -> must stay unknown, never placed.
	cfg3, state3 := writeTestLoopConfig(t, filepath.Join(root, "loops", "loop-stale"), "loop-stale", "")
	if _, err := registry.Add(regDir, "loop-stale", cfg3, state3); err != nil {
		t.Fatal(err)
	}
	if _, err := state.NoteRouteAccount(state3, "claude-code", dirB, state.RouteAccountFromThread, now.Add(-26*time.Hour), now); err != nil {
		t.Fatal(err)
	}

	// 4. loop-archived: stated on Beta, but archived -> must be excluded from drawing loops.
	cfg4, state4 := writeTestLoopConfig(t, filepath.Join(root, "loops", "loop-archived"), "loop-archived", eB.ID)
	if _, err := registry.Add(regDir, "loop-archived", cfg4, state4); err != nil {
		t.Fatal(err)
	}
	if _, _, err := control.ArchiveLoop(state4, "retired", now.Add(-time.Hour), nil); err != nil {
		t.Fatal(err)
	}

	// 1. Run `looptender accounts use --json` and check output.
	var out, errs bytes.Buffer
	code := accountsCommand(env{ctx: context.Background(), stdout: &out, stderr: &errs}, []string{"use", "--directory", accountsDir, "--registry", regDir, "--json"}, nil)
	if code != exitOK {
		t.Fatalf("accounts use --json failed (%d): %s", code, errs.String())
	}
	rawJSON := out.String()
	// Privacy check: raw catalog IDs and filesystem paths must NEVER appear in JSON.
	for _, secret := range []string{eA.ID, eAMirror.ID, eB.ID, dirA, dirAMirror, dirB} {
		if strings.Contains(rawJSON, secret) {
			t.Fatalf("accounts use --json leaked raw ID or path %q:\n%s", secret, rawJSON)
		}
	}
	var rep accountUseReport
	if err := json.Unmarshal([]byte(rawJSON), &rep); err != nil {
		t.Fatalf("unmarshal accounts use JSON: %v\n%s", err, rawJSON)
	}
	if rep.Catalog != "available" || rep.Registry != "available" || len(rep.Accounts) != 2 {
		t.Fatalf("expected 2 login groups (Alpha+Mirror merged, Beta), got %+v", rep)
	}
	alpha := rep.Accounts[0]
	if alpha.Label != "Alpha" || len(alpha.Entries) != 2 || len(alpha.Loops) != 2 {
		t.Fatalf("expected merged Alpha group with 2 loops, got %+v", alpha)
	}
	if alpha.Loops[0].Loop != "loop-observed" || alpha.Loops[0].Basis != accountuse.BasisObserved ||
		alpha.Loops[1].Loop != "loop-stated" || alpha.Loops[1].Basis != accountuse.BasisStated {
		t.Fatalf("unexpected loops attribution: %+v", alpha.Loops)
	}
	if alpha.Windows[0].Projection.State != accountuse.ProjectionProjected || alpha.Windows[0].Projection.Method != "five_hour_slope" {
		t.Fatalf("expected 5h slope projection from health history, got %+v", alpha.Windows[0].Projection)
	}
	if alpha.Warning == nil || len(alpha.Warning.Alternatives) != 1 || alpha.Warning.Alternatives[0].Label != "Beta" {
		t.Fatalf("expected shared warning naming Beta, got %+v", alpha.Warning)
	}
	if len(rep.Accounts[1].Loops) != 0 {
		t.Fatalf("archived loop should not be counted on Beta: %+v", rep.Accounts[1].Loops)
	}
	if len(rep.UnknownLoops) != 1 || rep.UnknownLoops[0].Loop != "loop-stale" || rep.UnknownLoops[0].Reason != "stale" {
		t.Fatalf("expected loop-stale in unknownLoops, got %+v", rep.UnknownLoops)
	}

	// 2. Run `looptender accounts use` text output.
	out.Reset()
	errs.Reset()
	if code := accountsCommand(env{ctx: context.Background(), stdout: &out, stderr: &errs}, []string{"use", "--directory", accountsDir, "--registry", regDir}, nil); code != exitOK {
		t.Fatalf("accounts use text failed (%d): %s", code, errs.String())
	}
	text := out.String()
	for _, want := range []string{"Alpha (claude-code)", "shared login with Alpha Mirror", "loop-stated (stated)", "loop-observed (observed", "WARNING:", "Beta has 71% left", "loop-stale (stale)"} {
		if !strings.Contains(text, want) {
			t.Fatalf("accounts use text missing %q:\n%s", want, text)
		}
	}

	// 3. Reject mutating flags on `accounts use`.
	out.Reset()
	errs.Reset()
	if code := accountsCommand(env{ctx: context.Background(), stdout: &out, stderr: &errs}, []string{"use", "--label", "bad"}, nil); code != exitUsage {
		t.Fatalf("expected exitUsage for mutating flag on accounts use, got %d", code)
	}

	// 4. Verify `panel list --json --offline` includes `accountUse` with same summary and no leaked IDs/paths.
	prevAccountsDir := panelAccountsDir
	panelAccountsDir = accountsDir
	t.Cleanup(func() { panelAccountsDir = prevAccountsDir })
	out.Reset()
	errs.Reset()
	if code := panelListCommand(env{ctx: context.Background(), stdout: &out, stderr: &errs}, []string{"--json", "--offline", "--directory", regDir}); code != exitOK {
		t.Fatalf("panel list --json --offline failed (%d): %s", code, errs.String())
	}
	panelRaw := out.String()
	for _, secret := range []string{eA.ID, eAMirror.ID, eB.ID, dirA, dirAMirror, dirB} {
		if strings.Contains(panelRaw, secret) {
			t.Fatalf("panel list --json leaked raw ID or path %q", secret)
		}
	}
	var plist panelList
	if err := json.Unmarshal([]byte(panelRaw), &plist); err != nil {
		t.Fatalf("unmarshal panel list: %v", err)
	}
	if len(plist.AccountUse) != 2 || plist.AccountUse[0].Label != "Alpha" || len(plist.AccountUse[0].Loops) != 2 || plist.AccountUse[0].Warning == nil {
		t.Fatalf("unexpected panel list accountUse: %+v", plist.AccountUse)
	}
}

func TestAccountsUseDefaultPollingUnreadableArchiveAndZeroResetHistory(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	accountsDir, regDir := isolateAccountUseTestUserDir(t, root)
	t.Setenv("BB_THREAD_ID", "")

	fakeCLI := filepath.Join(root, "never-exec-claude")
	workdir := filepath.Join(root, "workdir")
	dirA := filepath.Join(root, "claude-unpolled")
	for _, d := range []string{workdir, dirA} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC().Truncate(time.Second)
	envVars := os.Environ()
	var eA accounts.Entry
	if err := accounts.Update(accountsDir, func(f *accounts.File) error {
		eA = accounts.NewEntry(*f, accounts.Entry{
			Label: "Gamma", Provider: "claude-code", Mode: "explicit_directory",
			CLI: fakeCLI, Directory: dirA, Workdir: workdir,
		}, "", now.Add(-time.Hour), envVars)
		f.Entries = append(f.Entries, eA)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	cat, err := accounts.Load(accountsDir)
	if err != nil {
		t.Fatal(err)
	}

	// Register a loop with corrupt archive.json -> must fail closed and be excluded.
	cfg1, state1 := writeTestLoopConfig(t, filepath.Join(root, "loops", "loop-corrupt-archive"), "loop-corrupt-archive", eA.ID)
	if _, err := registry.Add(regDir, "loop-corrupt-archive", cfg1, state1); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state1, control.ArchiveFileName), []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Default state: no usage-polling.json (0 grants), no saved quota -> must report PollingGranted=false and text note.
	var out, errs bytes.Buffer
	if code := accountsCommand(env{ctx: context.Background(), stdout: &out, stderr: &errs}, []string{"use", "--directory", accountsDir, "--registry", regDir, "--json"}, nil); code != exitOK {
		t.Fatalf("accounts use --json failed (%d): %s", code, errs.String())
	}
	var rep accountUseReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatal(err)
	}
	if len(rep.Accounts) != 1 || rep.Accounts[0].PollingGranted == nil || *rep.Accounts[0].PollingGranted {
		t.Fatalf("expected PollingGranted=false with 0 grants, got %+v", rep.Accounts)
	}
	if len(rep.Accounts[0].Loops) != 0 {
		t.Fatalf("unreadable archive.json must fail closed and exclude loop, got %+v", rep.Accounts[0].Loops)
	}

	out.Reset()
	errs.Reset()
	if code := accountsCommand(env{ctx: context.Background(), stdout: &out, stderr: &errs}, []string{"use", "--directory", accountsDir, "--registry", regDir}, nil); code != exitOK {
		t.Fatalf("accounts use text failed (%d): %s", code, errs.String())
	}
	if !strings.Contains(out.String(), "automatic usage reads not granted") {
		t.Fatalf("expected 'automatic usage reads not granted' in text output:\n%s", out.String())
	}

	// extractAccountUsageHistory with zero ResetsAt leaves WindowSample.ResetsAt nil.
	cfg, err := config.Load(cfg1)
	if err != nil {
		t.Fatal(err)
	}
	gotHist := map[string][]accountuse.WindowSample{}
	extractAccountUsageHistory(cfg, cat, &health.Registry{
		Candidates: map[string]*health.Entry{
			"primary": {
				UsageHistory: &allowance.History{
					Identity: "example-ident",
					Windows: []allowance.Series{{
						Key:     "five_hour",
						Samples: []allowance.Sample{{At: now.Add(-20 * time.Minute), Used: 0.4}},
					}},
				},
			},
		},
	}, gotHist)
	if len(gotHist[eA.ID]) != 1 || gotHist[eA.ID][0].ResetsAt != nil {
		t.Fatalf("expected nil ResetsAt for zero series.ResetsAt, got %+v", gotHist[eA.ID])
	}
}
