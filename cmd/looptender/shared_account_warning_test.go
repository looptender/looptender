package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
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

func TestStatusSharedAccountWarningAndPrivacy(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	accountsDir, regDir := isolateAccountUseTestUserDir(t, root)
	t.Setenv("BB_THREAD_ID", "")

	fakeCLI := filepath.Join(root, "never-exec-claude")
	workdir := filepath.Join(root, "workdir")
	dirA := filepath.Join(root, "claude-a")
	dirAMirror := filepath.Join(root, "claude-a-mirror")
	dirB := filepath.Join(root, "claude-b")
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
		}, "", now.Add(-2*time.Hour), envVars)
		eAMirror = accounts.NewEntry(*f, accounts.Entry{
			Label: "Alpha Mirror", Provider: "claude-code", Mode: "explicit_directory",
			CLI: fakeCLI, Directory: dirAMirror, Workdir: workdir,
		}, "", now.Add(-2*time.Hour), envVars)
		eB = accounts.NewEntry(*f, accounts.Entry{
			Label: "Beta", Provider: "claude-code", Mode: "explicit_directory",
			CLI: fakeCLI, Directory: dirB, Workdir: workdir,
		}, "", now.Add(-2*time.Hour), envVars)
		f.Entries = append(f.Entries, eA, eAMirror, eB)
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	cat, err := accounts.Load(accountsDir)
	if err != nil {
		t.Fatal(err)
	}
	// Shared login fingerprint for Alpha and Alpha Mirror.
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

	reset5h := now.Add(4 * time.Hour)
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
	publish(eA, now.Add(-3*time.Minute), 88, 35)
	publish(eB, now.Add(-5*time.Minute), 22, 20)

	// Loop 1 alone on Alpha.
	cfgPath1, state1 := writeTestLoopConfig(t, filepath.Join(root, "loops", "loop-alpha-1"), "loop-alpha-1", eA.ID)
	if _, err := registry.Add(regDir, "loop-alpha-1", cfgPath1, state1); err != nil {
		t.Fatal(err)
	}
	cfg1, err := config.Load(cfgPath1)
	if err != nil {
		t.Fatal(err)
	}

	runStatus := func(cfg *config.Config, asJSON bool) (int, string, string) {
		var out, errs bytes.Buffer
		code := status(env{ctx: context.Background(), stdout: &out, stderr: &errs}, cfg, now, asJSON, defaultStaleAfter)
		return code, out.String(), errs.String()
	}

	code, jsonOut, errOut := runStatus(cfg1, true)
	if code != exitOK {
		t.Fatalf("single-loop status --json failed (%d): %s", code, errOut)
	}
	var stSingle statusOut
	if err := json.Unmarshal([]byte(jsonOut), &stSingle); err != nil {
		t.Fatalf("unmarshal single-loop status --json: %v", err)
	}
	if stSingle.AccountShare == nil || stSingle.AccountShare.SharedWithCount != 0 || stSingle.AccountShare.Warning != nil || stSingle.AccountShare.Label != "Alpha" {
		t.Fatalf("unexpected single-loop AccountShare: %+v", stSingle.AccountShare)
	}
	code, txtOut, errOut := runStatus(cfg1, false)
	if code != exitOK {
		t.Fatalf("single-loop status text failed (%d): %s", code, errOut)
	}
	if strings.Contains(txtOut, "shared with ") || strings.Contains(txtOut, "account warning:") {
		t.Fatalf("single-loop status should not warn about sharing:\n%s", txtOut)
	}

	// Add loop-alpha-2 (observed on Alpha Mirror via shared login fingerprint),
	// loop-alpha-3 (stated Alpha), and loop-alpha-archived (archived; must not count).
	cfgPath2, state2 := writeTestLoopConfig(t, filepath.Join(root, "loops", "loop-alpha-2"), "loop-alpha-2", "")
	if _, err := registry.Add(regDir, "loop-alpha-2", cfgPath2, state2); err != nil {
		t.Fatal(err)
	}
	if _, err := state.NoteRouteAccount(state2, "claude-code", dirAMirror, state.RouteAccountFromThread, now.Add(-10*time.Minute), now.Add(-10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	cfgPath3, state3 := writeTestLoopConfig(t, filepath.Join(root, "loops", "loop-alpha-3"), "loop-alpha-3", eA.ID)
	if _, err := registry.Add(regDir, "loop-alpha-3", cfgPath3, state3); err != nil {
		t.Fatal(err)
	}
	cfgPathArch, stateArch := writeTestLoopConfig(t, filepath.Join(root, "loops", "loop-alpha-archived"), "loop-alpha-archived", eA.ID)
	if _, err := registry.Add(regDir, "loop-alpha-archived", cfgPathArch, stateArch); err != nil {
		t.Fatal(err)
	}
	if _, _, err := control.ArchiveLoop(stateArch, "retired", now.Add(-time.Hour), nil); err != nil {
		t.Fatal(err)
	}
	// Corrupt archive.json (with valid control.json) and existing archive.json +
	// corrupt control.json must BOTH fail closed and be excluded from active sharing.
	cfgCorruptArch, stateCorruptArch := writeTestLoopConfig(t, filepath.Join(root, "loops", "loop-corrupt-arch"), "loop-corrupt-arch", eA.ID)
	if _, err := registry.Add(regDir, "loop-corrupt-arch", cfgCorruptArch, stateCorruptArch); err != nil {
		t.Fatal(err)
	}
	if err := control.Save(stateCorruptArch, control.File{Enabled: true, UpdatedAt: now.Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateCorruptArch, control.ArchiveFileName), []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgCorruptCtl, stateCorruptCtl := writeTestLoopConfig(t, filepath.Join(root, "loops", "loop-corrupt-ctl"), "loop-corrupt-ctl", eA.ID)
	if _, err := registry.Add(regDir, "loop-corrupt-ctl", cfgCorruptCtl, stateCorruptCtl); err != nil {
		t.Fatal(err)
	}
	if _, _, err := control.ArchiveLoop(stateCorruptCtl, "retired", now.Add(-time.Hour), nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateCorruptCtl, control.FileName), []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Verify symlink normalization and duplicate-match prevention against regDir:
	// passing cfg1 with a symlinked state_dir must resolve to the same loop and
	// never double-count loop-alpha-1.
	t.Run("symlink_normalization", func(t *testing.T) {
		symlinkRoot := filepath.Join(root, "symlink-loops")
		if err := os.Symlink(filepath.Join(root, "loops"), symlinkRoot); err != nil {
			t.Skip("symlinks unavailable:", err)
		}
		symlinkState := filepath.Join(symlinkRoot, "loop-alpha-1", "state")
		cfg1Symlink, err := config.Load(filepath.Join(symlinkRoot, "loop-alpha-1", "looptender.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		cfg1Symlink.Loop.StateDir = symlinkState
		if !sameCleanStateDir(state1, cfg1Symlink.Loop.StateDir) {
			t.Fatalf("sameCleanStateDir failed to match symlinked path %q and %q", state1, cfg1Symlink.Loop.StateDir)
		}
		code, symJSON, errOut := runStatus(cfg1Symlink, true)
		if code != exitOK {
			t.Fatalf("symlinked status --json failed (%d): %s", code, errOut)
		}
		var stSym statusOut
		if err := json.Unmarshal([]byte(symJSON), &stSym); err != nil {
			t.Fatal(err)
		}
		if stSym.AccountShare == nil || stSym.AccountShare.SharedWithCount != 2 {
			t.Fatalf("symlinked status must count same 2 peer loops without duplicating self, got %+v", stSym.AccountShare)
		}
	})

	// Verify unregistered ad-hoc loop (`looptender status -c ...`) sharing Alpha
	// sees the 3 registered active loops without erroring.
	adhocCfgPath, _ := writeTestLoopConfig(t, filepath.Join(root, "adhoc-loop"), "loop-adhoc", eA.ID)
	adhocCfg, err := config.Load(adhocCfgPath)
	if err != nil {
		t.Fatal(err)
	}
	code, adhocJSON, errOut := runStatus(adhocCfg, true)
	if code != exitOK {
		t.Fatalf("ad-hoc status --json failed (%d): %s", code, errOut)
	}
	var stAdhoc statusOut
	if err := json.Unmarshal([]byte(adhocJSON), &stAdhoc); err != nil {
		t.Fatal(err)
	}
	wantAdhocOthers := []string{"loop-alpha-1", "loop-alpha-2", "loop-alpha-3"}
	if stAdhoc.AccountShare == nil || stAdhoc.AccountShare.SharedWithCount != 3 || !reflect.DeepEqual(stAdhoc.AccountShare.OtherLoops, wantAdhocOthers) {
		t.Fatalf("ad-hoc unregistered loop expected 3 shared peers %v, got %+v", wantAdhocOthers, stAdhoc.AccountShare)
	}
	if stAdhoc.AccountShare.Warning == nil || stAdhoc.AccountShare.Warning.Loops != 4 {
		t.Fatalf("ad-hoc unregistered loop expected warning across 4 loops, got %+v", stAdhoc.AccountShare.Warning)
	}

	code, jsonOut, errOut = runStatus(cfg1, true)
	if code != exitOK {
		t.Fatalf("shared status --json failed (%d): %s", code, errOut)
	}
	var stShared statusOut
	if err := json.Unmarshal([]byte(jsonOut), &stShared); err != nil {
		t.Fatalf("unmarshal shared status --json: %v", err)
	}
	if stShared.AccountShare == nil {
		t.Fatalf("expected AccountShare when shared across active loops")
	}
	shareJSON, err := json.Marshal(stShared.AccountShare)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{eA.ID, eAMirror.ID, eB.ID, dirA, dirAMirror, dirB, "shared@example.com", "other@example.com"} {
		if strings.Contains(string(shareJSON), secret) {
			t.Fatalf("status --json AccountShare leaked raw ID, path, or email %q: %s", secret, shareJSON)
		}
	}
	for _, secret := range []string{dirA, dirAMirror, dirB, "shared@example.com", "other@example.com"} {
		if strings.Contains(jsonOut, secret) {
			t.Fatalf("status --json leaked path or email %q", secret)
		}
	}
	wantOthers := []string{"loop-alpha-2", "loop-alpha-3"}
	if stShared.AccountShare.SharedWithCount != 2 || !reflect.DeepEqual(stShared.AccountShare.OtherLoops, wantOthers) {
		t.Fatalf("unexpected AccountShare loops: %+v (want others %v)", stShared.AccountShare, wantOthers)
	}
	if stShared.AccountShare.Warning == nil || stShared.AccountShare.Warning.Code != "shared_near_limit" || stShared.AccountShare.Warning.Loops != 3 {
		t.Fatalf("expected shared_near_limit warning for 3 active loops, got %+v", stShared.AccountShare.Warning)
	}

	code, txtOut, errOut = runStatus(cfg1, false)
	if code != exitOK {
		t.Fatalf("shared status text failed (%d): %s", code, errOut)
	}
	for _, want := range []string{
		"shared with 2 other loops on Alpha (loop-alpha-2, loop-alpha-3)",
		"account warning: Alpha: 3 loops on it",
		"Beta has 78% left",
		"BB starts all Claude threads in one CLAUDE_CONFIG_DIR",
	} {
		if !strings.Contains(txtOut, want) {
			t.Fatalf("status text missing %q:\n%s", want, txtOut)
		}
	}
	if strings.Contains(txtOut, "loop-alpha-archived") {
		t.Fatalf("archived loop must not be counted in shared loops:\n%s", txtOut)
	}
	for _, secret := range []string{eA.ID, eAMirror.ID, eB.ID, dirA, dirAMirror, dirB} {
		if strings.Contains(txtOut, secret) {
			t.Fatalf("status text leaked raw ID or path %q:\n%s", secret, txtOut)
		}
	}

	// Fail open when catalog or registry is unreadable: status succeeds with nil AccountShare.
	catPath := filepath.Join(accountsDir, accounts.FileName)
	origCat, err := os.ReadFile(catPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(catPath, []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, jsonCorruptCat, errOut := runStatus(cfg1, true)
	if code != exitOK {
		t.Fatalf("status --json should fail open on corrupt catalog (%d): %s", code, errOut)
	}
	var stFailOpen statusOut
	if err := json.Unmarshal([]byte(jsonCorruptCat), &stFailOpen); err != nil {
		t.Fatal(err)
	}
	if stFailOpen.AccountShare != nil {
		t.Fatalf("expected nil AccountShare on corrupt catalog, got %+v", stFailOpen.AccountShare)
	}
	if err := os.WriteFile(catPath, origCat, 0o600); err != nil {
		t.Fatal(err)
	}

	regPath := filepath.Join(regDir, registry.FileName)
	if err := os.WriteFile(regPath, []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, jsonCorruptReg, errOut := runStatus(cfg1, true)
	if code != exitOK {
		t.Fatalf("status --json should fail open on corrupt registry (%d): %s", code, errOut)
	}
	stFailOpen = statusOut{}
	if err := json.Unmarshal([]byte(jsonCorruptReg), &stFailOpen); err != nil {
		t.Fatal(err)
	}
	if stFailOpen.AccountShare != nil {
		t.Fatalf("expected nil AccountShare on corrupt registry, got %+v", stFailOpen.AccountShare)
	}
}

func TestDockSharedAccountNeedsDeduplicatedPerAccount(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	accountsDir, regDir := isolateAccountUseTestUserDir(t, root)
	t.Setenv("BB_THREAD_ID", "")

	fakeCLI := filepath.Join(root, "never-exec-claude")
	workdir := filepath.Join(root, "workdir")
	dirA := filepath.Join(root, "claude-a")
	dirB := filepath.Join(root, "claude-b")
	for _, d := range []string{workdir, dirA, dirB} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	now := time.Now().UTC().Truncate(time.Second)
	envVars := os.Environ()
	var eA, eB accounts.Entry
	if err := accounts.Update(accountsDir, func(f *accounts.File) error {
		eA = accounts.NewEntry(*f, accounts.Entry{
			Label: "Shared Claude", Provider: "claude-code", Mode: "explicit_directory",
			CLI: fakeCLI, Directory: dirA, Workdir: workdir,
		}, "", now.Add(-time.Hour), envVars)
		eB = accounts.NewEntry(*f, accounts.Entry{
			Label: "Reserve Claude", Provider: "claude-code", Mode: "explicit_directory",
			CLI: fakeCLI, Directory: dirB, Workdir: workdir,
		}, "", now.Add(-time.Hour), envVars)
		f.Entries = append(f.Entries, eA, eB)
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	cat, err := accounts.Load(accountsDir)
	if err != nil {
		t.Fatal(err)
	}
	reset5h := now.Add(3 * time.Hour)
	dur5h := accountuse.FiveHourDurationMinutes
	publish := func(e accounts.Entry, at time.Time, used float64) {
		t.Helper()
		bound, ok := accounts.Bound(cat, e, envVars)
		if !ok {
			t.Fatalf("entry %s unbound", e.Label)
		}
		att := accounts.QuotaAttempt{
			At: at,
			Details: &accounts.QuotaDetails{
				Buckets: []accounts.QuotaBucket{
					{Key: "five_hour", Windows: []accounts.QuotaMeter{{Name: "primary", UsedPercent: used, DurationMinutes: &dur5h, ResetsAt: &reset5h}}},
				},
			},
		}
		if err := accounts.PublishClaudeQuota(accountsDir, e, bound, att, envVars, func() error { return nil }); err != nil {
			t.Fatalf("PublishClaudeQuota %s: %v", e.Label, err)
		}
	}
	publish(eA, now.Add(-2*time.Minute), 91)
	publish(eB, now.Add(-4*time.Minute), 18)

	// Register 3 active loops on Shared Claude (eA) + 1 archived loop.
	for _, name := range []string{"loop-one", "loop-two", "loop-three"} {
		cfgPath, stDir := writeTestLoopConfig(t, filepath.Join(root, "loops", name), name, eA.ID)
		if _, err := registry.Add(regDir, name, cfgPath, stDir); err != nil {
			t.Fatal(err)
		}
	}
	cfgArch, stArch := writeTestLoopConfig(t, filepath.Join(root, "loops", "loop-arch"), "loop-arch", eA.ID)
	if _, err := registry.Add(regDir, "loop-arch", cfgArch, stArch); err != nil {
		t.Fatal(err)
	}
	if _, _, err := control.ArchiveLoop(stArch, "retired", now.Add(-time.Hour), nil); err != nil {
		t.Fatal(err)
	}

	rdr := &dockReader{
		directory:   regDir,
		accountsDir: accountsDir,
		refresh:     15 * time.Second,
		staleAfter:  defaultStaleAfter,
		now:         func() time.Time { return now },
		query: func(context.Context, string, string, bool) daemonStatus {
			return daemonStatus{State: "skipped"}
		},
	}
	report := rdr.read(context.Background(), false)
	if len(report.AccountUse) != 2 {
		t.Fatalf("expected 2 AccountUse entries, got %d (%+v)", len(report.AccountUse), report.AccountUse)
	}
	// Strictly ONE deduplicated SharedAccountNeeds entry for 3 loops on one account.
	if len(report.SharedAccountNeeds) != 1 {
		t.Fatalf("expected strictly 1 deduplicated SharedAccountNeed, got %d (%+v)", len(report.SharedAccountNeeds), report.SharedAccountNeeds)
	}
	sh := report.SharedAccountNeeds[0]
	if sh.Code != "shared_near_limit" || sh.Label != "Shared Claude" || len(sh.Loops) != 3 {
		t.Fatalf("unexpected SharedAccountNeed: %+v", sh)
	}
	// Privacy: AccountUse and SharedAccountNeeds JSON never carry raw catalog IDs or dirs.
	privBytes, err := json.Marshal(struct {
		AccountUse         any `json:"accountUse"`
		SharedAccountNeeds any `json:"sharedAccountNeeds"`
	}{report.AccountUse, report.SharedAccountNeeds})
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{eA.ID, eB.ID, dirA, dirB} {
		if strings.Contains(string(privBytes), secret) {
			t.Fatalf("dock shared-account JSON leaked raw ID or path %q", secret)
		}
	}
}

func TestDockSharedAccountJSExecutionAndHelpers(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node unavailable")
	}
	js := dockUIText(t, "dock.js")
	harness := `
const fs = require("node:fs");
const vm = require("node:vm");
const src = fs.readFileSync(process.argv[2], "utf8");
function extract(name) {
  const re = new RegExp("function " + name + "\\([^)]*\\) \\{");
  const m = re.exec(src);
  if (!m) throw new Error("missing helper " + name);
  let i = m.index + m[0].length - 1, depth = 0, str = "";
  for (; i < src.length; i++) {
    const ch = src[i];
    if (str) {
      if (ch === "\\") { i++; continue; }
      if (ch === str) str = "";
      continue;
    }
    if (ch === '"' || ch === "'") { str = ch; continue; }
    if (ch === "{") depth++;
    else if (ch === "}" && --depth === 0) return src.slice(m.index, i + 1);
  }
  throw new Error("unterminated " + name);
}
const sandbox = {
  state: { data: null, retainedNeeds: [] },
  list(v) { return Array.isArray(v) ? v : []; },
  accountFix() { return ""; },
  savedAccountsShown() { return null; },
  effectiveNeeds(d) { return Array.isArray(d && d.needsYou) ? d.needsYou : []; },
  isLoopRetired(l) { return !!(l && l.inactive); }
};
vm.createContext(sandbox);
for (const fn of ["countAccountDrift", "accountUseForCard", "accountCardIdForShared", "sharedAccountWarnings", "categorizeNeeds"]) {
  vm.runInContext(extract(fn), sandbox);
}
const d = {
  accounts: { complete: true, cards: [{ id: "card_a", label: "Alpha", provider: "claude-code" }] },
  loops: [
    { key: "k1", name: "loop-1", state: "supervising" },
    { key: "k2", name: "loop-2", state: "supervising" },
    { key: "k3", name: "loop-3", state: "supervising" }
  ],
  needsYou: [],
  sharedAccountNeeds: [
    { key: "acct_1", handle: "acct_1", label: "Alpha", provider: "claude-code", code: "shared_near_limit", window: "7-day", loops: ["loop-1", "loop-2", "loop-3"], text: "Alpha: 3 loops on it" },
    { key: "acct_1", handle: "acct_1", label: "Alpha", provider: "claude-code", code: "shared_near_limit", window: "7-day", loops: ["loop-1", "loop-2", "loop-3"], text: "Alpha: duplicate" }
  ],
  accountUse: [
    { handle: "acct_1", label: "Alpha", provider: "claude-code", entries: [{ handle: "acct_1", label: "Alpha" }, { handle: "acct_2", label: "Alpha Mirror" }], loops: [{ loop: "loop-1", basis: "stated" }, { loop: "loop-2", basis: "stated" }, { loop: "loop-3", basis: "observed" }], warning: { code: "shared_near_limit", loops: 3, window: "7-day", text: "Alpha: 3 loops on it" } }
  ]
};
const cats = sandbox.categorizeNeeds(d);
if (cats.sharedAccounts.length !== 1) throw new Error("expected 1 deduplicated sharedAccounts item, got " + cats.sharedAccounts.length);
if (sandbox.accountCardIdForShared(d, cats.sharedAccounts[0]) !== "card_a") throw new Error("accountCardIdForShared failed");
if (!sandbox.accountUseForCard(d, { label: "Alpha Mirror", provider: "claude-code" })) throw new Error("accountUseForCard alias lookup failed");
const emptyHandleDedup = sandbox.categorizeNeeds({
  sharedAccountNeeds: [
    { provider: " Claude-Code ", label: " Alpha ", code: "shared_near_limit", loops: ["a", "b"], text: "first" },
    { provider: "", label: "", code: "shared_near_limit", loops: ["a", "b"], text: "empty key ignored" }
  ],
  accountUse: [
    { label: "alpha", provider: "claude-code", loops: [{ loop: "a" }, { loop: "b" }], warning: { code: "shared_near_limit", loops: 2, text: "second" } }
  ]
});
if (emptyHandleDedup.sharedAccounts.length !== 1 || emptyHandleDedup.sharedAccounts[0].text !== "first") {
  throw new Error("expected case/whitespace-normalized empty-handle deduplication, got " + JSON.stringify(emptyHandleDedup.sharedAccounts));
}
const empty = sandbox.categorizeNeeds({});
if (empty.sharedAccounts.length !== 0) throw new Error("missing accountUse must fail open with 0 items");
console.log("ok");
`
	tmp := t.TempDir()
	jsFile := filepath.Join(tmp, "dock.js")
	runFile := filepath.Join(tmp, "check.cjs")
	if err := os.WriteFile(jsFile, []byte(js), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(runFile, []byte(harness), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, runFile, jsFile).CombinedOutput()
	if err != nil {
		t.Fatalf("dock.js helper harness failed: %v\n%s", err, out)
	}
}
