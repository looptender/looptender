//go:build unix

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
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
)

func addTestClaudeAccount(t *testing.T, accDir, label, provider, mode, dir, cliPath, workdir string) accounts.Entry {
	t.Helper()
	var added accounts.Entry
	err := accounts.Update(accDir, func(f *accounts.File) error {
		e := accounts.NewEntry(*f, accounts.Entry{
			Label:     label,
			Provider:  provider,
			Mode:      mode,
			CLI:       cliPath,
			Directory: dir,
			Workdir:   workdir,
		}, "", time.Now().UTC(), os.Environ())
		f.Entries = append(f.Entries, e)
		added = e
		return nil
	})
	if err != nil {
		t.Fatalf("accounts.Update(%s): %v", label, err)
	}
	return added
}

func registerTestLoopForRepo(t *testing.T, root, regDir, name, repoPath string) (string, string) {
	t.Helper()
	loopDir := filepath.Join(root, "loops", name)
	stateDir := filepath.Join(loopDir, "state")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	promptPath := filepath.Join(loopDir, "prompt.md")
	if err := os.WriteFile(promptPath, []byte("Keep working on the fictional task.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(loopDir, config.FileName)
	cfgYAML := "version: 1\n" +
		"loop:\n" +
		"  name: " + name + "\n" +
		"  state_dir: " + stateDir + "\n" +
		"  adapter: process\n" +
		"  prompt_file: " + promptPath + "\n" +
		"  progress:\n" +
		"    repositories:\n" +
		"      - " + repoPath + "\n" +
		"  process:\n" +
		"    status_command: [\"sh\", \"-c\", \"printf '{\\\"state\\\":\\\"idle\\\"}'\"]\n" +
		"    resume_command: [\"sh\", \"-c\", \"true\"]\n" +
		"    stop_command: [\"sh\", \"-c\", \"true\"]\n"
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := config.Load(cfgPath); err != nil {
		t.Fatalf("config.Load(%s): %v", name, err)
	}
	if _, err := registry.Add(regDir, name, cfgPath, stateDir); err != nil {
		t.Fatalf("registry.Add(%s): %v", name, err)
	}
	return cfgPath, stateDir
}

func TestCortexAllowlistWithMemoryDirAndDecisionsUnix(t *testing.T) {
	f := newFixture(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfgHome := isolateTestUserDir(t, root)
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")

	_ = os.MkdirAll(cfgHome, 0o700)
	if r, err := filepath.EvalSymlinks(cfgHome); err == nil {
		cfgHome = r
	}
	projectsRoot := filepath.Join(cfgHome, "projects")
	slugDir := filepath.Join(projectsRoot, "example-cortex")
	memDir := filepath.Join(slugDir, "memory")
	decFile := filepath.Join(memDir, "decisions.md")
	regFile := filepath.Join(projectsRoot, "registry.json")
	otherFile := filepath.Join(slugDir, "other.md")
	_ = os.MkdirAll(memDir, 0o700)
	for _, p := range []string{decFile, regFile, otherFile} {
		if err := os.WriteFile(p, []byte("example\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// memory-dir set accepts projects/<slug>/memory and refuses projects/, projects/<slug>, and cfgHome.
	for _, bad := range []string{cfgHome, projectsRoot, slugDir} {
		if code, _, errs := f.run("memory-dir", "set", "--path", bad); code != exitFailed {
			t.Fatalf("memory-dir set unexpectedly accepted %s (code=%d errs=%q)", bad, code, errs)
		}
	}
	if code, _, errs := f.run("memory-dir", "set", "--path", memDir); code != exitOK {
		t.Fatalf("memory-dir set refused valid Cortex memory dir %s: code=%d errs=%q", memDir, code, errs)
	}

	// decisions set accepts projects/<slug>/memory/decisions.md and refuses projects/registry.json and projects/<slug>/other.md.
	for _, bad := range []string{regFile, otherFile} {
		if code, _, errs := f.run("decisions", "set", "--path", bad); code != exitFailed {
			t.Fatalf("decisions set unexpectedly accepted %s (code=%d errs=%q)", bad, code, errs)
		}
	}
	if code, _, errs := f.run("decisions", "set", "--path", decFile); code != exitOK {
		t.Fatalf("decisions set refused valid Cortex decisions file %s: code=%d errs=%q", decFile, code, errs)
	}
}

func TestCortexStatusDiscoveryAndRedaction(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfgHome := isolateTestUserDir(t, root)
	if r, err := filepath.EvalSymlinks(cfgHome); err == nil {
		cfgHome = r
	}
	home := filepath.Join(root, "home")
	regDir := filepath.Join(root, "registry")
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")

	repo := filepath.Join(root, "work", "my_app.v2")
	otherRepo := filepath.Join(root, "work", "other-app")
	for _, d := range []string{repo, otherRepo} {
		_ = os.MkdirAll(d, 0o700)
	}
	encoded := encodeClaudeProjectPath(repo)

	// Initialize Cortex canonical memory dir first.
	var out, errBuf bytes.Buffer
	if code := cortexCommand(env{ctx: context.Background(), stdout: &out, stderr: &errBuf}, []string{"init", "--project", repo, "--slug", "my-app"}); code != exitOK {
		t.Fatalf("init failed (%d): %s", code, errBuf.String())
	}
	canonDir := filepath.Join(cfgHome, "projects", "my-app", "memory")

	// Setup fake CLI for accounts catalog entries.
	fakeCLI := filepath.Join(root, "bin", "claude")
	_ = os.MkdirAll(filepath.Dir(fakeCLI), 0o700)
	_ = os.WriteFile(fakeCLI, []byte("#!/bin/sh\nexit 0\n"), 0o700)

	// Default ~/.claude -> linked
	defaultClaude := filepath.Join(home, ".claude")
	_ = os.MkdirAll(filepath.Join(defaultClaude, "projects", encoded), 0o700)
	if err := os.Symlink(canonDir, filepath.Join(defaultClaude, "projects", encoded, "memory")); err != nil {
		t.Fatal(err)
	}

	// Explicit accounts covering unlinked_empty, unlinked_data, diverged_symlink, unsupported, missing dir (skipped), and non-claude (skipped).
	accDir, err := accountsDirectory("")
	if err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(accDir, 0o700)

	acctEmpty := filepath.Join(root, "claude-acct-empty")
	acctData := filepath.Join(root, "claude-acct-data")
	acctDiverged := filepath.Join(root, "claude-acct-diverged")
	acctUnsupported := filepath.Join(root, "claude-acct-unsupported")
	acctMissing := filepath.Join(root, "claude-acct-missing")
	acctCodex := filepath.Join(root, "codex-acct")
	elsewhere := filepath.Join(root, "elsewhere")
	for _, d := range []string{acctEmpty, acctData, acctDiverged, acctUnsupported, acctCodex, elsewhere} {
		_ = os.MkdirAll(d, 0o700)
	}
	_ = os.MkdirAll(filepath.Join(acctData, "projects", encoded, "memory"), 0o700)
	_ = os.WriteFile(filepath.Join(acctData, "projects", encoded, "memory", "MEMORY.md"), []byte("PRIVATE_NOTE\n"), 0o600)

	_ = os.MkdirAll(filepath.Join(acctDiverged, "projects", encoded), 0o700)
	_ = os.Symlink(elsewhere, filepath.Join(acctDiverged, "projects", encoded, "memory"))

	_ = os.MkdirAll(filepath.Join(acctUnsupported, "projects", encoded), 0o700)
	_ = os.WriteFile(filepath.Join(acctUnsupported, "projects", encoded, "memory"), []byte("not-a-dir\n"), 0o600)

	eEmpty := addTestClaudeAccount(t, accDir, "Acct Empty", "claude-code", "explicit_directory", acctEmpty, fakeCLI, root)
	eData := addTestClaudeAccount(t, accDir, "Acct Data", "claude-code", "explicit_directory", acctData, fakeCLI, root)
	eDiverged := addTestClaudeAccount(t, accDir, "Acct Diverged", "claude-code", "explicit_directory", acctDiverged, fakeCLI, root)
	eUnsupported := addTestClaudeAccount(t, accDir, "Acct Unsupported", "claude-code", "explicit_directory", acctUnsupported, fakeCLI, root)
	addTestClaudeAccount(t, accDir, "Acct Missing", "claude-code", "explicit_directory", acctMissing, fakeCLI, root)
	addTestClaudeAccount(t, accDir, "Codex Acct", "codex", "explicit_directory", acctCodex, fakeCLI, root)

	// Register 4 loops: bound, bound_other, unbound, and unrelated-repo.
	_, stateBound := registerTestLoopForRepo(t, root, regDir, "loop-bound", repo)
	_, stateOther := registerTestLoopForRepo(t, root, regDir, "loop-other", repo)
	_, _ = registerTestLoopForRepo(t, root, regDir, "loop-unbound", repo)
	_, _ = registerTestLoopForRepo(t, root, regDir, "loop-unrelated", otherRepo)

	otherMem := filepath.Join(root, "other-mem-dir")
	_ = os.MkdirAll(otherMem, 0o700)
	now := time.Now().UTC()
	if err := control.SaveMemoryDir(stateBound, control.MemoryDir{Path: canonDir, By: "person", NamedAt: now, Baseline: control.MemoryDirStamp{ModTime: now}}); err != nil {
		t.Fatal(err)
	}
	if err := control.SaveMemoryDir(stateOther, control.MemoryDir{Path: otherMem, By: "person", NamedAt: now, Baseline: control.MemoryDirStamp{ModTime: now}}); err != nil {
		t.Fatal(err)
	}

	// 1. Status without --private must redact ALL raw filesystem paths (both text and JSON).
	out.Reset()
	errBuf.Reset()
	if code := cortexCommand(env{ctx: context.Background(), stdout: &out, stderr: &errBuf}, []string{"status", "--project", repo, "--json"}); code != exitOK {
		t.Fatalf("status JSON failed (%d): %s", code, errBuf.String())
	}
	rawJSON := out.String()
	for _, secret := range []string{repo, canonDir, defaultClaude, acctEmpty, acctData, acctDiverged, elsewhere, stateBound, "PRIVATE_NOTE"} {
		if strings.Contains(rawJSON, secret) {
			t.Fatalf("status JSON leaked %q without --private: %s", secret, rawJSON)
		}
	}

	var rep cortexStatusReport
	if err := json.Unmarshal([]byte(rawJSON), &rep); err != nil {
		t.Fatalf("unmarshal status JSON: %v", err)
	}
	if !rep.Registered || rep.Slug != "my-app" || rep.Canonical.State != control.MemoryDirPresent {
		t.Fatalf("unexpected canonical status: %+v", rep)
	}
	gotTargets := map[string]string{}
	for _, tv := range rep.Targets {
		gotTargets[tv.ID] = tv.State
	}
	wantTargets := map[string]string{
		"claude-default":                    cortexTargetLinked,
		"claude-account:" + eEmpty.ID:       cortexTargetUnlinkedEmpty,
		"claude-account:" + eData.ID:        cortexTargetUnlinkedData,
		"claude-account:" + eDiverged.ID:    cortexTargetDivergedSymlink,
		"claude-account:" + eUnsupported.ID: cortexTargetUnsupported,
	}
	if len(gotTargets) != len(wantTargets) {
		t.Fatalf("targets count mismatch: got %+v, want %+v", gotTargets, wantTargets)
	}
	for id, wantState := range wantTargets {
		if gotTargets[id] != wantState {
			t.Errorf("target %s state = %q, want %q", id, gotTargets[id], wantState)
		}
	}

	gotLoops := map[string]string{}
	for _, lv := range rep.Loops {
		gotLoops[lv.Loop] = lv.MemoryDirState
	}
	if len(gotLoops) != 3 || gotLoops["loop-bound"] != "bound" || gotLoops["loop-other"] != "bound_other" || gotLoops["loop-unbound"] != "unbound" {
		t.Fatalf("unexpected loop bindings: %+v", gotLoops)
	}

	// Text output without --private also redacts paths.
	out.Reset()
	errBuf.Reset()
	if code := cortexCommand(env{ctx: context.Background(), stdout: &out, stderr: &errBuf}, []string{"status", "--project", repo}); code != exitOK {
		t.Fatalf("status text failed (%d): %s", code, errBuf.String())
	}
	for _, secret := range []string{repo, canonDir, defaultClaude, acctData} {
		if strings.Contains(out.String(), secret) {
			t.Fatalf("status text leaked %q without --private: %s", secret, out.String())
		}
	}

	// 2. Status with --private includes paths.
	out.Reset()
	errBuf.Reset()
	if code := cortexCommand(env{ctx: context.Background(), stdout: &out, stderr: &errBuf}, []string{"status", "--project", repo, "--private", "--json"}); code != exitOK {
		t.Fatalf("status --private JSON failed (%d): %s", code, errBuf.String())
	}
	var privRep cortexStatusReport
	if err := json.Unmarshal(out.Bytes(), &privRep); err != nil {
		t.Fatalf("unmarshal private status: %v", err)
	}
	if privRep.RepoPath != repo || privRep.Canonical.Path != canonDir {
		t.Fatalf("private status missing paths: %+v", privRep)
	}
}

func TestCortexLinkDryRunConflictsBackupSymlinksAndBindLoops(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfgHome := isolateTestUserDir(t, root)
	if r, err := filepath.EvalSymlinks(cfgHome); err == nil {
		cfgHome = r
	}
	home := filepath.Join(root, "home")
	regDir := filepath.Join(root, "registry")
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")

	repo := filepath.Join(root, "workspace", "cortex-demo")
	_ = os.MkdirAll(repo, 0o700)
	encoded := encodeClaudeProjectPath(repo)

	fakeCLI := filepath.Join(root, "bin", "claude")
	_ = os.MkdirAll(filepath.Dir(fakeCLI), 0o700)
	_ = os.WriteFile(fakeCLI, []byte("#!/bin/sh\nexit 0\n"), 0o700)

	// Setup default ~/.claude with unlinked_data (including a shared identical file + a conflicting file).
	defaultClaude := filepath.Join(home, ".claude")
	defMem := filepath.Join(defaultClaude, "projects", encoded, "memory")
	_ = os.MkdirAll(filepath.Join(defMem, "sub"), 0o700)
	_ = os.WriteFile(filepath.Join(defMem, "MEMORY.md"), []byte("PROSE_FROM_DEFAULT\n"), 0o600)
	_ = os.WriteFile(filepath.Join(defMem, "sub", "shared.md"), []byte("SAME_CONTENT\n"), 0o600)
	_ = os.WriteFile(filepath.Join(defMem, "only-default.md"), []byte("DEFAULT_ONLY\n"), 0o600)

	accDir, err := accountsDirectory("")
	if err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(accDir, 0o700)

	// Account 1: unlinked_data with a differing case-colliding file (memory.md) + unique file.
	acct1 := filepath.Join(root, "claude-1")
	acct1Mem := filepath.Join(acct1, "projects", encoded, "memory")
	_ = os.MkdirAll(filepath.Join(acct1Mem, "sub"), 0o700)
	_ = os.WriteFile(filepath.Join(acct1Mem, "memory.md"), []byte("PROSE_FROM_ACCOUNT_1\n"), 0o600)
	_ = os.WriteFile(filepath.Join(acct1Mem, "sub", "shared.md"), []byte("SAME_CONTENT\n"), 0o600)
	_ = os.WriteFile(filepath.Join(acct1Mem, "only-acct1.md"), []byte("ACCT1_ONLY\n"), 0o600)

	// Account 2: unlinked_empty (config root exists, projects/<encoded> does not yet exist).
	acct2 := filepath.Join(root, "claude-2")
	_ = os.MkdirAll(acct2, 0o700)

	// Account 3: diverged_symlink (must NEVER be touched).
	acct3 := filepath.Join(root, "claude-3")
	elsewhere := filepath.Join(root, "elsewhere")
	_ = os.MkdirAll(elsewhere, 0o700)
	_ = os.MkdirAll(filepath.Join(acct3, "projects", encoded), 0o700)
	acct3Mem := filepath.Join(acct3, "projects", encoded, "memory")
	_ = os.Symlink(elsewhere, acct3Mem)

	// Account 4: unsupported (regular file at memory path, must NEVER be touched).
	acct4 := filepath.Join(root, "claude-4")
	_ = os.MkdirAll(filepath.Join(acct4, "projects", encoded), 0o700)
	acct4Mem := filepath.Join(acct4, "projects", encoded, "memory")
	_ = os.WriteFile(acct4Mem, []byte("keep-untouched\n"), 0o600)

	e1 := addTestClaudeAccount(t, accDir, "Claude 1", "claude-code", "explicit_directory", acct1, fakeCLI, root)
	e2 := addTestClaudeAccount(t, accDir, "Claude 2", "claude-code", "explicit_directory", acct2, fakeCLI, root)
	e3 := addTestClaudeAccount(t, accDir, "Claude 3", "claude-code", "explicit_directory", acct3, fakeCLI, root)
	e4 := addTestClaudeAccount(t, accDir, "Claude 4", "claude-code", "explicit_directory", acct4, fakeCLI, root)

	// Register two loops for this repo: one unbound, one bound_other.
	_, stateUnbound := registerTestLoopForRepo(t, root, regDir, "loop-unbound", repo)
	_, stateBoundOther := registerTestLoopForRepo(t, root, regDir, "loop-bound-other", repo)
	otherMemDir := filepath.Join(root, "preexisting-other-mem")
	_ = os.MkdirAll(otherMemDir, 0o700)
	fixedNow := time.Date(2026, 6, 15, 14, 30, 45, 0, time.UTC)
	if err := control.SaveMemoryDir(stateBoundOther, control.MemoryDir{Path: otherMemDir, By: "person", NamedAt: fixedNow, Baseline: control.MemoryDirStamp{ModTime: fixedNow}}); err != nil {
		t.Fatal(err)
	}

	runCortex := func(args ...string) (int, string, string) {
		var out, errBuf bytes.Buffer
		code := cortexCommandWithClock(env{ctx: context.Background(), stdout: &out, stderr: &errBuf}, args, func() time.Time { return fixedNow })
		return code, out.String(), errBuf.String()
	}

	canonDir := filepath.Join(cfgHome, "projects", "cortex-demo", "memory")
	regFile := filepath.Join(cfgHome, "projects", "registry.json")

	// 1. Default --conflict-policy fail refuses with ZERO filesystem mutations (no init, no registry, no backups, no symlinks, no loop bind).
	code, out, _ := runCortex("link", "--project", repo, "--bind-loops", "--json")
	if code != exitFailed {
		t.Fatalf("expected exitFailed on conflict, got %d (%s)", code, out)
	}
	for _, secret := range []string{repo, canonDir, defaultClaude, acct1, "PROSE_FROM_DEFAULT", "PROSE_FROM_ACCOUNT_1"} {
		if strings.Contains(out, secret) {
			t.Fatalf("conflict report leaked %q: %s", secret, out)
		}
	}
	var conflictRep cortexLinkReport
	if err := json.Unmarshal([]byte(out), &conflictRep); err != nil {
		t.Fatalf("unmarshal conflict report: %v", err)
	}
	if conflictRep.Outcome != "conflicts" || len(conflictRep.Conflicts) != 1 || conflictRep.Conflicts[0].Kind != "source_conflict" || conflictRep.Conflicts[0].FirstSHA256 == "" || conflictRep.Conflicts[0].SecondSHA256 == "" {
		t.Fatalf("unexpected conflict report: %+v", conflictRep)
	}
	if _, err := os.Lstat(canonDir); !os.IsNotExist(err) {
		t.Fatal("fail policy unexpectedly created canonical memory dir")
	}
	if _, err := os.Lstat(regFile); !os.IsNotExist(err) {
		t.Fatal("fail policy unexpectedly created projects/registry.json")
	}
	if got, _ := control.LoadMemoryDir(stateUnbound); got != nil {
		t.Fatal("fail policy unexpectedly bound loop")
	}

	// 2. --dry-run with --conflict-policy skip previews full plan with ZERO mutations.
	code, out, errOut := runCortex("link", "--project", repo, "--conflict-policy", "skip", "--bind-loops", "--dry-run", "--json")
	if code != exitOK {
		t.Fatalf("dry-run skip failed (%d): %s", code, errOut)
	}
	var dryRep cortexLinkReport
	if err := json.Unmarshal([]byte(out), &dryRep); err != nil {
		t.Fatalf("unmarshal dry-run report: %v", err)
	}
	if !dryRep.DryRun || dryRep.Outcome != "preview" || !dryRep.WillInit || len(dryRep.Conflicts) != 1 {
		t.Fatalf("unexpected dry-run report: %+v", dryRep)
	}
	if _, err := os.Lstat(canonDir); !os.IsNotExist(err) {
		t.Fatal("dry-run unexpectedly created canonical dir")
	}
	if _, err := os.Lstat(regFile); !os.IsNotExist(err) {
		t.Fatal("dry-run unexpectedly created registry.json")
	}

	// Pre-create a colliding backup name in defaultClaude to verify non-colliding suffix (-2).
	collidingBak := filepath.Join(defaultClaude, "projects", encoded, "memory.bak-20260615-143045")
	_ = os.MkdirAll(collidingBak, 0o700)

	// 3. Apply with --conflict-policy skip --bind-loops.
	code, out, errOut = runCortex("link", "--project", repo, "--conflict-policy", "skip", "--bind-loops", "--json")
	if code != exitOK {
		t.Fatalf("link apply failed (%d): %s", code, errOut)
	}
	var applyRep cortexLinkReport
	if err := json.Unmarshal([]byte(out), &applyRep); err != nil {
		t.Fatalf("unmarshal apply report: %v", err)
	}
	if applyRep.Outcome != "linked" || !applyRep.Initialized {
		t.Fatalf("unexpected apply report: %+v", applyRep)
	}

	// Verify unique non-conflicting files were copied with 0600, and conflicting file was skipped.
	for rel, wantBody := range map[string]string{
		"only-default.md": "DEFAULT_ONLY\n",
		"only-acct1.md":   "ACCT1_ONLY\n",
		"sub/shared.md":   "SAME_CONTENT\n",
	} {
		p := filepath.Join(canonDir, filepath.FromSlash(rel))
		got, rerr := os.ReadFile(p)
		if rerr != nil || string(got) != wantBody {
			t.Fatalf("canonical %s = %q (%v), want %q", rel, string(got), rerr, wantBody)
		}
		if info, serr := os.Lstat(p); serr != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("expected 0600 on %s, got %v %v", rel, info, serr)
		}
	}
	if _, err := os.Lstat(filepath.Join(canonDir, "MEMORY.md")); !os.IsNotExist(err) {
		t.Fatal("skip policy unexpectedly wrote conflicting MEMORY.md")
	}

	// Verify metadata-only migration-manifest.json contains ZERO prose.
	manifestBytes, err := os.ReadFile(filepath.Join(canonDir, memoryMigrateManifestFile))
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	for _, prose := range []string{"PROSE_FROM_DEFAULT", "PROSE_FROM_ACCOUNT_1", "DEFAULT_ONLY", "ACCT1_ONLY", "SAME_CONTENT"} {
		if strings.Contains(string(manifestBytes), prose) {
			t.Fatalf("manifest leaked file prose %q", prose)
		}
	}

	// Verify backups preserved original data (including -2 collision suffix on defaultClaude).
	defBak2 := filepath.Join(defaultClaude, "projects", encoded, "memory.bak-20260615-143045-2")
	if got, err := os.ReadFile(filepath.Join(defBak2, "MEMORY.md")); err != nil || string(got) != "PROSE_FROM_DEFAULT\n" {
		t.Fatalf("default backup %s missing original MEMORY.md: %q (%v)", defBak2, string(got), err)
	}
	acct1Bak := filepath.Join(acct1, "projects", encoded, "memory.bak-20260615-143045")
	if got, err := os.ReadFile(filepath.Join(acct1Bak, "memory.md")); err != nil || string(got) != "PROSE_FROM_ACCOUNT_1\n" {
		t.Fatalf("acct1 backup %s missing original memory.md: %q (%v)", acct1Bak, string(got), err)
	}

	// Verify symlinks created for default, acct1, and acct2 (unlinked_empty).
	acct2Mem := filepath.Join(acct2, "projects", encoded, "memory")
	for _, linkPath := range []string{defMem, acct1Mem, acct2Mem} {
		info, lerr := os.Lstat(linkPath)
		if lerr != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("expected symlink at %s, got %v %v", linkPath, info, lerr)
		}
		target, rerr := os.Readlink(linkPath)
		if rerr != nil || target != canonDir {
			t.Fatalf("symlink %s -> %q (%v), want %q", linkPath, target, rerr, canonDir)
		}
	}

	// Verify diverged_symlink (acct3) and unsupported (acct4) were NEVER touched.
	if target, err := os.Readlink(acct3Mem); err != nil || target != elsewhere {
		t.Fatalf("diverged symlink was modified: %q (%v)", target, err)
	}
	if got, err := os.ReadFile(acct4Mem); err != nil || string(got) != "keep-untouched\n" {
		t.Fatalf("unsupported file target was modified: %q (%v)", string(got), err)
	}

	// Verify target actions in report.
	targetActs := map[string]cortexLinkTargetAction{}
	for _, ta := range applyRep.Targets {
		targetActs[ta.ID] = ta
	}
	if targetActs["claude-default"].BackupName != "memory.bak-20260615-143045-2" ||
		targetActs["claude-account:"+e1.ID].BackupName != "memory.bak-20260615-143045" ||
		targetActs["claude-account:"+e2.ID].Action != "link" ||
		targetActs["claude-account:"+e3.ID].Action != "skip_diverged" ||
		targetActs["claude-account:"+e4.ID].Action != "skip_unsupported" {
		t.Fatalf("unexpected target actions: %+v", targetActs)
	}

	// Verify --bind-loops bound loop-unbound and did NOT clobber loop-bound-other.
	gotUnbound, err := control.LoadMemoryDir(stateUnbound)
	if err != nil || gotUnbound == nil || gotUnbound.Path != canonDir {
		t.Fatalf("loop-unbound was not bound to canonDir: %+v %v", gotUnbound, err)
	}
	gotOther, err := control.LoadMemoryDir(stateBoundOther)
	if err != nil || gotOther == nil || gotOther.Path != otherMemDir {
		t.Fatalf("loop-bound-other was clobbered: %+v %v", gotOther, err)
	}

	// 4. Verify missing default ~/.claude root is NOT gratuitously created by cortex link.
	homeNoClaude := filepath.Join(root, "home-no-claude")
	_ = os.MkdirAll(homeNoClaude, 0o700)
	t.Setenv("HOME", homeNoClaude)
	repo2 := filepath.Join(root, "workspace", "no-claude-repo")
	_ = os.MkdirAll(repo2, 0o700)
	if code, _, errOut := runCortex("link", "--project", repo2, "--json"); code != exitOK {
		t.Fatalf("link with missing ~/.claude failed (%d): %s", code, errOut)
	}
	if _, err := os.Lstat(filepath.Join(homeNoClaude, ".claude")); !os.IsNotExist(err) {
		t.Fatal("cortex link must not create ~/.claude when it does not exist")
	}

	// 5. Verify symlink inside unlinked_data target is refused before any write.
	homeSym := filepath.Join(root, "home-sym")
	symRepo := filepath.Join(root, "workspace", "sym-repo")
	_ = os.MkdirAll(symRepo, 0o700)
	symEnc := encodeClaudeProjectPath(symRepo)
	symMem := filepath.Join(homeSym, ".claude", "projects", symEnc, "memory")
	_ = os.MkdirAll(symMem, 0o700)
	_ = os.Symlink(filepath.Join(canonDir, "only-default.md"), filepath.Join(symMem, "escape.md"))
	t.Setenv("HOME", homeSym)
	if code, _, errOut := runCortex("link", "--project", symRepo); code != exitFailed || !strings.Contains(errOut, "symbolic link") {
		t.Fatalf("expected symlink refusal in unlinked_data source, got code=%d err=%q", code, errOut)
	}
}

func TestCortexUnlinkDryRunAndPrivateCopy(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfgHome := isolateTestUserDir(t, root)
	if r, err := filepath.EvalSymlinks(cfgHome); err == nil {
		cfgHome = r
	}
	home := filepath.Join(root, "home")
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")

	repo := filepath.Join(root, "workspace", "unlink-app")
	_ = os.MkdirAll(repo, 0o700)
	encoded := encodeClaudeProjectPath(repo)

	defaultClaude := filepath.Join(home, ".claude")
	_ = os.MkdirAll(defaultClaude, 0o700)

	runCortex := func(args ...string) (int, string, string) {
		var out, errBuf bytes.Buffer
		code := cortexCommand(env{ctx: context.Background(), stdout: &out, stderr: &errBuf}, args)
		return code, out.String(), errBuf.String()
	}

	// Init + populate canonical memory dir + link default ~/.claude.
	if code, _, errOut := runCortex("init", "--project", repo); code != exitOK {
		t.Fatalf("init failed (%d): %s", code, errOut)
	}
	canonDir := filepath.Join(cfgHome, "projects", "unlink-app", "memory")
	_ = os.MkdirAll(filepath.Join(canonDir, "notes"), 0o700)
	_ = os.WriteFile(filepath.Join(canonDir, "MEMORY.md"), []byte("CANONICAL_MEMORY\n"), 0o600)
	_ = os.WriteFile(filepath.Join(canonDir, "notes", "detail.md"), []byte("NESTED_DETAIL\n"), 0o600)

	if code, _, errOut := runCortex("link", "--project", repo); code != exitOK {
		t.Fatalf("link failed (%d): %s", code, errOut)
	}
	defMem := filepath.Join(defaultClaude, "projects", encoded, "memory")

	// 1. --dry-run previews without detaching symlink.
	code, out, errOut := runCortex("unlink", "--project", repo, "--dry-run", "--json")
	if code != exitOK {
		t.Fatalf("unlink dry-run failed (%d): %s", code, errOut)
	}
	if strings.Contains(out, repo) || strings.Contains(out, canonDir) || strings.Contains(out, defMem) {
		t.Fatalf("unlink dry-run leaked paths without --private: %s", out)
	}
	var dryRep cortexUnlinkReport
	if err := json.Unmarshal([]byte(out), &dryRep); err != nil || !dryRep.DryRun || dryRep.Outcome != "preview" || dryRep.FileCount != 2 {
		t.Fatalf("unexpected unlink dry-run report: %+v (%v)", dryRep, err)
	}
	if info, err := os.Lstat(defMem); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("unlink dry-run modified symlink: %v %v", info, err)
	}

	// 2. Apply replaces symlink with an independent private copy (0700 dir, 0600 files).
	code, out, errOut = runCortex("unlink", "--project", repo, "--json")
	if code != exitOK {
		t.Fatalf("unlink apply failed (%d): %s", code, errOut)
	}
	var applyRep cortexUnlinkReport
	if err := json.Unmarshal([]byte(out), &applyRep); err != nil || applyRep.Outcome != "unlinked" || applyRep.FileCount != 2 {
		t.Fatalf("unexpected unlink apply report: %+v (%v)", applyRep, err)
	}
	info, err := os.Lstat(defMem)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Fatalf("expected 0700 real dir after unlink, got %v %v", info, err)
	}
	copiedMem := filepath.Join(defMem, "MEMORY.md")
	if got, err := os.ReadFile(copiedMem); err != nil || string(got) != "CANONICAL_MEMORY\n" {
		t.Fatalf("copied MEMORY.md = %q (%v)", string(got), err)
	}
	if fi, err := os.Lstat(copiedMem); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 on copied file, got %v %v", fi, err)
	}
	if got, err := os.ReadFile(filepath.Join(defMem, "notes", "detail.md")); err != nil || string(got) != "NESTED_DETAIL\n" {
		t.Fatalf("copied notes/detail.md = %q (%v)", string(got), err)
	}

	// Prove independence: mutating unlinked copy does not change canonical dir.
	if err := os.WriteFile(copiedMem, []byte("DIVERGED_LOCAL\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(canonDir, "MEMORY.md")); err != nil || string(got) != "CANONICAL_MEMORY\n" {
		t.Fatalf("canonical MEMORY.md was affected by unlinked copy edit: %q (%v)", string(got), err)
	}

	// 3. Re-running unlink reports nothing_to_do.
	code, out, errOut = runCortex("unlink", "--project", repo, "--json")
	if code != exitOK {
		t.Fatalf("second unlink failed (%d): %s", code, errOut)
	}
	var secondRep cortexUnlinkReport
	if err := json.Unmarshal([]byte(out), &secondRep); err != nil || secondRep.Outcome != "nothing_to_do" {
		t.Fatalf("expected nothing_to_do on second unlink, got %+v (%v)", secondRep, err)
	}
}

func TestCortexLeafSymlinkRefusalsUnix(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfgHome := isolateTestUserDir(t, root)
	if r, err := filepath.EvalSymlinks(cfgHome); err == nil {
		cfgHome = r
	}
	home := filepath.Join(root, "home")
	repo := filepath.Join(root, "workspace", "leaf-sym-app")
	outside := filepath.Join(root, "outside-target")
	for _, d := range []string{repo, outside} {
		_ = os.MkdirAll(d, 0o700)
	}

	runCortex := func(args ...string) (int, string, string) {
		var out, errBuf bytes.Buffer
		code := cortexCommand(env{ctx: context.Background(), stdout: &out, stderr: &errBuf}, args)
		return code, out.String(), errBuf.String()
	}

	// 1. Symlinked ~/.claude must be marked unsupported (not silently followed).
	symClaude := filepath.Join(home, ".claude")
	if err := os.Symlink(outside, symClaude); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runCortex("status", "--project", repo, "--json")
	if code != exitOK {
		t.Fatalf("status with symlinked ~/.claude failed (%d): %s", code, errOut)
	}
	var stRep cortexStatusReport
	if err := json.Unmarshal([]byte(out), &stRep); err != nil || len(stRep.Targets) != 1 || stRep.Targets[0].State != cortexTargetUnsupported || !strings.Contains(stRep.Targets[0].Reason, "symbolic link") {
		t.Fatalf("expected unsupported symlinked ~/.claude target, got %+v (%v)", stRep, err)
	}
	// cortex link must skip_unsupported and never touch outside.
	code, out, errOut = runCortex("link", "--project", repo, "--json")
	if code != exitOK {
		t.Fatalf("link with symlinked ~/.claude failed (%d): %s", code, errOut)
	}
	var linkRep cortexLinkReport
	if err := json.Unmarshal([]byte(out), &linkRep); err != nil || len(linkRep.Targets) != 1 || linkRep.Targets[0].Action != "skip_unsupported" {
		t.Fatalf("expected skip_unsupported for symlinked ~/.claude, got %+v (%v)", linkRep, err)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("symlinked ~/.claude target leaked writes into outside dir: %v", entries)
	}

	// 2. Symlinked projects/ directory must be refused by init and status without leaking paths.
	_ = os.RemoveAll(filepath.Join(cfgHome, "projects"))
	if err := os.Symlink(outside, filepath.Join(cfgHome, "projects")); err != nil {
		t.Fatal(err)
	}
	for _, sub := range []string{"init", "status"} {
		code, _, errOut := runCortex(sub, "--project", repo)
		if code != exitUsage || !strings.Contains(errOut, "symbolic link") {
			t.Fatalf("cortex %s unexpectedly accepted symlinked projects/: code=%d err=%q", sub, code, errOut)
		}
		if strings.Contains(errOut, cfgHome) || strings.Contains(errOut, outside) {
			t.Fatalf("cortex %s leaked path on symlinked projects/: %q", sub, errOut)
		}
	}

	// 3. Symlinked userdir.Config() (looptender/) itself must be refused.
	_ = os.RemoveAll(cfgHome)
	if err := os.Symlink(outside, cfgHome); err != nil {
		t.Fatal(err)
	}
	code, _, errOut = runCortex("init", "--project", repo)
	if code != exitUsage || !strings.Contains(errOut, "symbolic link") {
		t.Fatalf("cortex init unexpectedly accepted symlinked config dir: code=%d err=%q", code, errOut)
	}
	if strings.Contains(errOut, cfgHome) || strings.Contains(errOut, outside) {
		t.Fatalf("cortex init leaked path on symlinked config dir: %q", errOut)
	}
}

func TestCortexErrorAndReasonRedactionUnix(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("chmod 0500 read-only checks do not apply under root")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfgHome := isolateTestUserDir(t, root)
	if r, err := filepath.EvalSymlinks(cfgHome); err == nil {
		cfgHome = r
	}
	home := filepath.Join(root, "home")

	runCortex := func(args ...string) (int, string, string) {
		var out, errBuf bytes.Buffer
		code := cortexCommand(env{ctx: context.Background(), stdout: &out, stderr: &errBuf}, args)
		return code, out.String(), errBuf.String()
	}

	// 1. Missing --project path must not leak raw path without --private.
	missingRepo := filepath.Join(root, "secret-missing-project")
	code, _, errOut := runCortex("init", "--project", missingRepo)
	if code != exitUsage || strings.Contains(errOut, missingRepo) || strings.Contains(errOut, root) {
		t.Fatalf("missing project leaked path or wrong code: code=%d err=%q", code, errOut)
	}

	// 2. Symlink inside unlinked_data source must not leak host path without --private.
	repoSym := filepath.Join(root, "workspace", "err-sym")
	_ = os.MkdirAll(repoSym, 0o700)
	symMem := filepath.Join(home, ".claude", "projects", encodeClaudeProjectPath(repoSym), "memory")
	_ = os.MkdirAll(symMem, 0o700)
	_ = os.Symlink(filepath.Join(root, "elsewhere"), filepath.Join(symMem, "link.md"))
	code, _, errOut = runCortex("link", "--project", repoSym)
	if code != exitFailed || !strings.Contains(errOut, "symbolic link") || strings.Contains(errOut, root) || strings.Contains(errOut, symMem) {
		t.Fatalf("symlink scan error leaked host path: code=%d err=%q", code, errOut)
	}

	// 3. Oversized file (>2 MiB) inside unlinked_data must not leak host path without --private.
	repoBig := filepath.Join(root, "workspace", "err-big")
	_ = os.MkdirAll(repoBig, 0o700)
	bigMem := filepath.Join(home, ".claude", "projects", encodeClaudeProjectPath(repoBig), "memory")
	_ = os.MkdirAll(bigMem, 0o700)
	_ = os.WriteFile(filepath.Join(bigMem, "huge.md"), bytes.Repeat([]byte("a"), memoryMigrateMaxFileBytes+1), 0o600)
	code, _, errOut = runCortex("link", "--project", repoBig)
	if code != exitFailed || !strings.Contains(errOut, "byte bound") || strings.Contains(errOut, root) || strings.Contains(errOut, bigMem) {
		t.Fatalf("oversized file error leaked host path: code=%d err=%q", code, errOut)
	}

	// 4. Excessive nesting (past the depth limit) must not leak host path without --private.
	repoDeep := filepath.Join(root, "workspace", "err-deep")
	_ = os.MkdirAll(repoDeep, 0o700)
	deepMem := filepath.Join(home, ".claude", "projects", encodeClaudeProjectPath(repoDeep), "memory")
	deepParts := []string{deepMem}
	for i := 0; i <= memoryMigrateMaxDepth; i++ {
		deepParts = append(deepParts, fmt.Sprintf("d%d", i+1))
	}
	deepSub := filepath.Join(deepParts...)
	_ = os.MkdirAll(deepSub, 0o700)
	_ = os.WriteFile(filepath.Join(deepSub, "note.md"), []byte("deep\n"), 0o600)
	code, _, errOut = runCortex("link", "--project", repoDeep)
	if code != exitFailed || !strings.Contains(errOut, "nesting exceeds") || strings.Contains(errOut, root) || strings.Contains(errOut, deepMem) {
		t.Fatalf("deep nesting error leaked host path: code=%d err=%q", code, errOut)
	}
}

func TestCortexPartialAndFailedOutcomesUnix(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("chmod 0500 read-only checks do not apply under root")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfgHome := isolateTestUserDir(t, root)
	if r, err := filepath.EvalSymlinks(cfgHome); err == nil {
		cfgHome = r
	}
	home := filepath.Join(root, "home")

	runCortex := func(args ...string) (int, string, string) {
		var out, errBuf bytes.Buffer
		code := cortexCommand(env{ctx: context.Background(), stdout: &out, stderr: &errBuf}, args)
		return code, out.String(), errBuf.String()
	}

	// Setup repo and pre-initialize Cortex so link/unlink outcomes reflect target results only.
	repo := filepath.Join(root, "workspace", "outcome-app")
	_ = os.MkdirAll(repo, 0o700)
	encoded := encodeClaudeProjectPath(repo)
	if code, _, errOut := runCortex("init", "--project", repo); code != exitOK {
		t.Fatalf("init failed (%d): %s", code, errOut)
	}

	// Default ~/.claude has an unlinked_empty target inside a read-only project parent -> link fails -> outcome == "failed", no path leaked.
	defProjDir := filepath.Join(home, ".claude", "projects", encoded)
	_ = os.MkdirAll(defProjDir, 0o700)
	if err := os.Chmod(defProjDir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(defProjDir, 0o700) })

	code, out, _ := runCortex("link", "--project", repo, "--json")
	if code != exitFailed {
		t.Fatalf("expected exitFailed when only target fails, got %d (%s)", code, out)
	}
	if strings.Contains(out, root) || strings.Contains(out, defProjDir) {
		t.Fatalf("failed link JSON leaked host path without --private: %s", out)
	}
	var failLinkRep cortexLinkReport
	if err := json.Unmarshal([]byte(out), &failLinkRep); err != nil || failLinkRep.Outcome != "failed" {
		t.Fatalf("expected outcome=failed, got %+v (%v)", failLinkRep, err)
	}

	// Add an explicit account whose link succeeds while default still fails -> outcome == "partial".
	fakeCLI := filepath.Join(root, "bin", "claude")
	_ = os.MkdirAll(filepath.Dir(fakeCLI), 0o700)
	_ = os.WriteFile(fakeCLI, []byte("#!/bin/sh\nexit 0\n"), 0o700)
	accDir, err := accountsDirectory("")
	if err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(accDir, 0o700)
	acctGood := filepath.Join(root, "claude-good")
	_ = os.MkdirAll(acctGood, 0o700)
	addTestClaudeAccount(t, accDir, "Claude Good", "claude-code", "explicit_directory", acctGood, fakeCLI, root)

	code, out, _ = runCortex("link", "--project", repo, "--json")
	if code != exitFailed {
		t.Fatalf("expected exitFailed on partial link, got %d (%s)", code, out)
	}
	if strings.Contains(out, root) || strings.Contains(out, defProjDir) {
		t.Fatalf("partial link JSON leaked host path without --private: %s", out)
	}
	var partialLinkRep cortexLinkReport
	if err := json.Unmarshal([]byte(out), &partialLinkRep); err != nil || partialLinkRep.Outcome != "partial" {
		t.Fatalf("expected outcome=partial, got %+v (%v)", partialLinkRep, err)
	}

	// Restore defProjDir, link default too, then test unlink failed + partial outcomes.
	if err := os.Chmod(defProjDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := runCortex("link", "--project", repo); code != exitOK {
		t.Fatalf("link after chmod failed (%d): %s", code, errOut)
	}

	// Make BOTH parents read-only -> unlink fails on both -> outcome == "failed", no path leaked.
	acctGoodProjDir := filepath.Join(acctGood, "projects", encoded)
	_ = os.Chmod(defProjDir, 0o500)
	_ = os.Chmod(acctGoodProjDir, 0o500)
	t.Cleanup(func() { _ = os.Chmod(acctGoodProjDir, 0o700) })

	code, out, _ = runCortex("unlink", "--project", repo, "--json")
	if code != exitFailed {
		t.Fatalf("expected exitFailed when all unlinks fail, got %d (%s)", code, out)
	}
	if strings.Contains(out, root) || strings.Contains(out, defProjDir) || strings.Contains(out, acctGoodProjDir) {
		t.Fatalf("failed unlink JSON leaked host path without --private: %s", out)
	}
	var failUnlinkRep cortexUnlinkReport
	if err := json.Unmarshal([]byte(out), &failUnlinkRep); err != nil || failUnlinkRep.Outcome != "failed" {
		t.Fatalf("expected unlink outcome=failed, got %+v (%v)", failUnlinkRep, err)
	}

	// Make acctGood writable while default stays read-only -> outcome == "partial".
	_ = os.Chmod(acctGoodProjDir, 0o700)
	code, out, _ = runCortex("unlink", "--project", repo, "--json")
	if code != exitFailed {
		t.Fatalf("expected exitFailed on partial unlink, got %d (%s)", code, out)
	}
	if strings.Contains(out, root) || strings.Contains(out, defProjDir) {
		t.Fatalf("partial unlink JSON leaked host path without --private: %s", out)
	}
	var partialUnlinkRep cortexUnlinkReport
	if err := json.Unmarshal([]byte(out), &partialUnlinkRep); err != nil || partialUnlinkRep.Outcome != "partial" {
		t.Fatalf("expected unlink outcome=partial, got %+v (%v)", partialUnlinkRep, err)
	}
}
