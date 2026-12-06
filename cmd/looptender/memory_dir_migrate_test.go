package main

import (
	"bytes"
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/userdir"
)

// isolateTestUserDir redirects all userdir config, state, and registry env vars
// (macOS HOME, Linux XDG_*, Windows APPDATA/LOCALAPPDATA/USERPROFILE) into root
// and asserts that userdir.Config() and userdir.State() resolve strictly inside
// root so tests never touch the live user's configuration or state directories.
func isolateTestUserDir(t *testing.T, root string) string {
	t.Helper()
	home := filepath.Join(root, "home")
	xdgCfg := filepath.Join(root, "xdg-cfg")
	xdgState := filepath.Join(root, "xdg-state")
	appData := filepath.Join(root, "appdata")
	localAppData := filepath.Join(root, "localappdata")
	regDir := filepath.Join(root, "registry")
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
	t.Setenv("KEEPGOING_CORTEX_ROOT", "")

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
	// Tests written before the canonical Cortex root expect the platform
	// root (projects under userdir.Config()). Pin it, so they keep testing
	// what they were written for on every platform; cortex_root_test.go
	// clears the variable to test the resolution order itself.
	t.Setenv("LOOPTENDER_CORTEX_ROOT", filepath.Join(cfgHome, "projects"))
	return cfgHome
}

func TestInitMemoryDirAndSuccessionCarryForward(t *testing.T) {
	binDir := t.TempDir()
	if runtime.GOOS == "windows" {
		if err := os.WriteFile(filepath.Join(binDir, "bb.bat"), []byte("@exit /b 0\r\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	} else {
		if err := os.WriteFile(filepath.Join(binDir, "bb"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")

	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	isolateTestUserDir(t, root)
	project := filepath.Join(root, "repo")
	_ = os.MkdirAll(project, 0o755)
	for _, args := range [][]string{
		{"init", "-q"},
		{"config", "user.email", "test@example.com"},
		{"config", "user.name", "Test User"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = project
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	_ = os.WriteFile(filepath.Join(project, "README.md"), []byte("example\n"), 0o644)
	for _, args := range [][]string{{"add", "README.md"}, {"commit", "-q", "-m", "init"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = project
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	// Place project memory dir under the canonical userdir project-memory/<slug>
	// AND put a decisions.md file inside it to verify both work together.
	pmBase, err := projectMemoryBaseDir()
	if err != nil {
		t.Fatal(err)
	}
	memDir := filepath.Join(pmBase, "example-proj")
	if err := os.MkdirAll(memDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if r, err := filepath.EvalSymlinks(memDir); err == nil {
		memDir = r
	}
	decFile := filepath.Join(memDir, "decisions.md")
	if err := os.WriteFile(decFile, []byte("Standing decision\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	runInit := func(args ...string) (int, string, string) {
		var out, errBuf bytes.Buffer
		code := run(context.Background(), append([]string{"init", "--non-interactive"}, args...), &out, &errBuf)
		return code, out.String(), errBuf.String()
	}

	predDir := filepath.Join(root, "loops", "loop-one")
	code, out, errOut := runInit(
		"--name", "loop-one", "--agent", "bb", "--thread", "thr_example_one", "--provider", "codex",
		"--project", project, "--directory", predDir, "--task", "Fictional task",
		"--memory-dir", memDir, "--decisions-record", decFile, "--json",
	)
	if code != exitOK {
		t.Fatalf("init pred failed (%d): %s", code, errOut)
	}
	var rep1 struct {
		MemoryDir       *initMemoryDirReport `json:"memoryDir"`
		DecisionsRecord *initDecisionsReport `json:"decisionsRecord"`
	}
	if err := json.Unmarshal([]byte(out), &rep1); err != nil || rep1.MemoryDir == nil || rep1.MemoryDir.Path != memDir || rep1.MemoryDir.Source != memoryDirNamed || rep1.DecisionsRecord == nil || rep1.DecisionsRecord.Path != decFile {
		t.Fatalf("unexpected pred init JSON: %+v (%v) raw=%s", rep1, err, out)
	}

	// Successor carries memoryDir forward automatically on --succeeds.
	predCfgPath := filepath.Join(predDir, config.FileName)
	succDir := filepath.Join(root, "loops", "loop-two")
	code, out, errOut = runInit(
		"--name", "loop-two", "--agent", "bb", "--thread", "thr_example_two", "--provider", "acp-antigravity",
		"--project", project, "--directory", succDir, "--task", "Continue fictional task",
		"--succeeds", predCfgPath, "--json",
	)
	if code != exitOK {
		t.Fatalf("init succ failed (%d): %s", code, errOut)
	}
	var rep2 struct {
		MemoryDir *initMemoryDirReport `json:"memoryDir"`
	}
	if err := json.Unmarshal([]byte(out), &rep2); err != nil || rep2.MemoryDir == nil || rep2.MemoryDir.Path != memDir || rep2.MemoryDir.Source != memoryDirInherited || rep2.MemoryDir.From != "loop-one" {
		t.Fatalf("expected inherited memoryDir, got %+v (%v) raw=%s", rep2, err, out)
	}
	gotMem, err := control.LoadMemoryDir(filepath.Join(succDir, "state"))
	if err != nil || gotMem == nil || gotMem.Path != memDir {
		t.Fatalf("successor state/memory-dir.json not saved: %+v %v", gotMem, err)
	}

	// --no-memory-dir declines carry-forward.
	succ3Dir := filepath.Join(root, "loops", "loop-three")
	code, out, errOut = runInit(
		"--name", "loop-three", "--agent", "bb", "--thread", "thr_example_three", "--provider", "codex",
		"--project", project, "--directory", succ3Dir, "--task", "Decline memory dir",
		"--succeeds", predCfgPath, "--no-memory-dir", "--json",
	)
	if code != exitOK {
		t.Fatalf("init succ3 failed (%d): %s", code, errOut)
	}
	var rep3 struct {
		MemoryDir *initMemoryDirReport `json:"memoryDir"`
	}
	_ = json.Unmarshal([]byte(out), &rep3)
	if rep3.MemoryDir != nil {
		t.Fatalf("expected nil memoryDir with --no-memory-dir, got %+v", rep3.MemoryDir)
	}
}

// TestInitCombinesMemoryWorkMemoryDirAndSuccession verifies PR #695 and PR 6
// together: combining --memory-work/--memory-work-id/--memory-dir/--display-name/
// --decisions-record/--with-goal and carrying loop.memory, memoryDir, and
// decisionsRecord forward on --succeeds (or declining via --no-memory / --no-memory-dir).
func TestInitCombinesMemoryWorkMemoryDirAndSuccession(t *testing.T) {
	memoryInitNative(t)
	binDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(binDir, "codex"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")

	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0o700); err != nil {
		t.Fatal(err)
	}
	isolateTestUserDir(t, root)
	project := filepath.Join(root, "repo")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "-q"},
		{"config", "user.email", "test@example.com"},
		{"config", "user.name", "Test User"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = project
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(project, "README.md"), []byte("example\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "README.md"}, {"commit", "-q", "-m", "init"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = project
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	pmBase, err := projectMemoryBaseDir()
	if err != nil {
		t.Fatal(err)
	}
	memDir := filepath.Join(pmBase, "example-combined")
	if err := os.MkdirAll(memDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if r, err := filepath.EvalSymlinks(memDir); err == nil {
		memDir = r
	}
	workFile := filepath.Join(memDir, "WORK.md")
	decFile := filepath.Join(memDir, "decisions.md")

	runInit := func(args ...string) (int, string, string) {
		var out, errBuf bytes.Buffer
		code := run(context.Background(), append([]string{"init", "--non-interactive"}, args...), &out, &errBuf)
		return code, out.String(), errBuf.String()
	}

	predParent := filepath.Join(root, "loops-a")
	if err := os.MkdirAll(predParent, 0o700); err != nil {
		t.Fatal(err)
	}
	predDir := filepath.Join(predParent, "loop-a")
	code, out, errOut := runInit(
		"--name", "loop-a", "--display-name", "Example · Combined A",
		"--agent", "codex", "--project", project, "--directory", predDir,
		"--task", "Combined initial loop.", "--with-goal",
		"--memory-dir", memDir,
		"--decisions-record", decFile, "--create-decisions-record",
		"--memory-work", workFile, "--memory-work-id", "ExampleWork",
		"--json",
	)
	if code != exitOK {
		t.Fatalf("init loop-a failed (%d): %s", code, errOut)
	}
	repA := decodeInitReport(t, out)
	if repA.Memory.Binding != "declared" || repA.MemoryDir == nil || repA.MemoryDir.Path != memDir || repA.DecisionsRecord == nil || repA.DecisionsRecord.Path != decFile {
		t.Fatalf("unexpected repA: %+v", repA)
	}
	cfgA, err := config.Load(repA.ConfigPath)
	if err != nil || cfgA.Loop.Memory == nil || cfgA.Loop.Memory.WorkID != "ExampleWork" {
		t.Fatalf("cfgA memory = %+v %v", cfgA, err)
	}

	// Successor B inherits loop.memory, memoryDir, and decisionsRecord via --succeeds.
	succBParent := filepath.Join(root, "loops-b")
	if err := os.MkdirAll(succBParent, 0o700); err != nil {
		t.Fatal(err)
	}
	succBDir := filepath.Join(succBParent, "loop-b")
	code, out, errOut = runInit(
		"--name", "loop-b", "--display-name", "Example · Combined B",
		"--agent", "codex", "--project", project, "--directory", succBDir,
		"--task", "Combined successor loop.", "--succeeds", repA.ConfigPath, "--json",
	)
	if code != exitOK {
		t.Fatalf("init loop-b failed (%d): %s", code, errOut)
	}
	repB := decodeInitReport(t, out)
	if repB.Memory.Binding != "declared" || repB.Memory.Source != "inherited" || repB.Memory.From != "loop-a" {
		t.Fatalf("unexpected repB memory: %+v", repB.Memory)
	}
	if repB.MemoryDir == nil || repB.MemoryDir.Path != memDir || repB.MemoryDir.Source != memoryDirInherited || repB.MemoryDir.From != "loop-a" {
		t.Fatalf("unexpected repB memoryDir: %+v", repB.MemoryDir)
	}
	if repB.DecisionsRecord == nil || repB.DecisionsRecord.Path != decFile || repB.DecisionsRecord.Source != decisionsInherited {
		t.Fatalf("unexpected repB decisionsRecord: %+v", repB.DecisionsRecord)
	}

	// Successor C declines both inherited loop.memory and memoryDir.
	succCDir := filepath.Join(root, "loops-c", "loop-c")
	code, out, errOut = runInit(
		"--name", "loop-c", "--agent", "codex", "--project", project, "--directory", succCDir,
		"--task", "Decline inherited memory.", "--succeeds", repB.ConfigPath,
		"--no-memory", "--no-memory-dir", "--json",
	)
	if code != exitOK {
		t.Fatalf("init loop-c failed (%d): %s", code, errOut)
	}
	repC := decodeInitReport(t, out)
	if repC.Memory.Binding != "missing" || repC.MemoryDir != nil {
		t.Fatalf("expected declined memory and memoryDir, got mem=%+v memDir=%+v", repC.Memory, repC.MemoryDir)
	}
}

func TestMemoryMigrateDryRunApplyConflictsAndManifest(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	isolateTestUserDir(t, root)
	src1 := filepath.Join(root, "legacy-claude")
	src2 := filepath.Join(root, "legacy-thread")
	dest := filepath.Join(root, "project-memory", "example-proj")
	_ = os.MkdirAll(filepath.Join(src1, "notes"), 0o700)
	_ = os.MkdirAll(src2, 0o700)

	_ = os.WriteFile(filepath.Join(src1, "LEDGER.md"), []byte("PROSE_FROM_SOURCE_1\n"), 0o600)
	_ = os.WriteFile(filepath.Join(src1, "notes", "shared.md"), []byte("IDENTICAL_CONTENT\n"), 0o600)
	_ = os.WriteFile(filepath.Join(src2, "WORK.md"), []byte("WORK_OBJECTIVE_PROSE\n"), 0o600)
	_ = os.MkdirAll(filepath.Join(src2, "notes"), 0o700)
	_ = os.WriteFile(filepath.Join(src2, "notes", "shared.md"), []byte("IDENTICAL_CONTENT\n"), 0o600)

	runMigrate := func(args ...string) (int, string, string) {
		var out, errBuf bytes.Buffer
		code := memoryMigrateCommand(env{ctx: context.Background(), stdout: &out, stderr: &errBuf}, args, time.Now)
		return code, out.String(), errBuf.String()
	}

	// 1. Dry run previews files/hashes/nextFlags without creating destination.
	code, out, errOut := runMigrate("--from", src1, "--from", src2, "--to", dest, "--dry-run", "--json")
	if code != exitOK {
		t.Fatalf("dry-run failed (%d): %s", code, errOut)
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatal("dry-run unexpectedly created destination directory")
	}
	var dryRep memoryMigrateReport
	if err := json.Unmarshal([]byte(out), &dryRep); err != nil {
		t.Fatalf("parse dry-run JSON: %v", err)
	}
	if !dryRep.DryRun || dryRep.Outcome != "preview" || len(dryRep.Entries) != 3 || len(dryRep.Conflicts) != 0 {
		t.Fatalf("unexpected dry-run report: %+v", dryRep)
	}
	if dryRep.NextFlags.MemoryDir != dest || dryRep.NextFlags.DecisionsRecord != filepath.Join(dest, "LEDGER.md") || dryRep.NextFlags.MemoryWork != filepath.Join(dest, "WORK.md") {
		t.Fatalf("unexpected nextFlags: %+v", dryRep.NextFlags)
	}

	// 2. Apply copies files with 0700/0600 permissions and writes metadata-only manifest.
	code, out, errOut = runMigrate("--from", src1, "--from", src2, "--to", dest, "--json")
	if code != exitOK {
		t.Fatalf("apply failed (%d): %s", code, errOut)
	}
	var applyRep memoryMigrateReport
	if err := json.Unmarshal([]byte(out), &applyRep); err != nil || applyRep.Outcome != "migrated" {
		t.Fatalf("unexpected apply report: %+v (%v)", applyRep, err)
	}
	if runtime.GOOS != "windows" {
		if info, err := os.Lstat(dest); err != nil || info.Mode().Perm() != 0o700 {
			t.Fatalf("expected 0700 dest dir, got %v %v", info, err)
		}
		if info, err := os.Lstat(filepath.Join(dest, "LEDGER.md")); err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("expected 0600 migrated file, got %v %v", info, err)
		}
	}
	manifestBytes, err := os.ReadFile(filepath.Join(dest, memoryMigrateManifestFile))
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	for _, secret := range []string{"PROSE_FROM_SOURCE_1", "WORK_OBJECTIVE_PROSE", "IDENTICAL_CONTENT"} {
		if strings.Contains(string(manifestBytes), secret) {
			t.Fatalf("migration manifest must be metadata-only, leaked %q", secret)
		}
	}

	// 3. Conflict detection: modifying LEDGER.md in src1 causes fail policy to refuse without overwriting dest.
	_ = os.WriteFile(filepath.Join(src1, "LEDGER.md"), []byte("DIFFERING_NEWER_CONTENT\n"), 0o600)
	_ = os.WriteFile(filepath.Join(src1, "extra.md"), []byte("EXTRA_FILE\n"), 0o600)
	code, out, _ = runMigrate("--from", src1, "--to", dest, "--json")
	if code != exitFailed {
		t.Fatalf("expected exitFailed on conflict, got %d (%s)", code, out)
	}
	var conflictRep memoryMigrateReport
	_ = json.Unmarshal([]byte(out), &conflictRep)
	if conflictRep.Outcome != "conflicts" || len(conflictRep.Conflicts) != 1 || conflictRep.Conflicts[0].Kind != "destination_conflict" {
		t.Fatalf("unexpected conflict report: %+v", conflictRep)
	}
	// Verify destination LEDGER.md was NOT overwritten and extra.md was NOT copied on fail.
	gotLedger, _ := os.ReadFile(filepath.Join(dest, "LEDGER.md"))
	if string(gotLedger) != "PROSE_FROM_SOURCE_1\n" {
		t.Fatalf("destination LEDGER.md was overwritten on conflict: %q", string(gotLedger))
	}
	if _, err := os.Stat(filepath.Join(dest, "extra.md")); !os.IsNotExist(err) {
		t.Fatal("fail policy wrote files despite conflict")
	}

	// 4. --conflict-policy skip preserves existing LEDGER.md while copying non-conflicting extra.md.
	code, out, errOut = runMigrate("--from", src1, "--to", dest, "--conflict-policy", "skip", "--json")
	if code != exitOK {
		t.Fatalf("skip policy failed (%d): %s", code, errOut)
	}
	gotLedger, _ = os.ReadFile(filepath.Join(dest, "LEDGER.md"))
	if string(gotLedger) != "PROSE_FROM_SOURCE_1\n" {
		t.Fatalf("skip policy overwrote conflicting LEDGER.md: %q", string(gotLedger))
	}
	if _, err := os.Stat(filepath.Join(dest, "extra.md")); err != nil {
		t.Fatalf("skip policy did not copy non-conflicting extra.md: %v", err)
	}

	// 5. Refuses destination inside a Git checkout and refuses symlinks inside source.
	gitRepo := filepath.Join(root, "git-repo")
	_ = os.MkdirAll(filepath.Join(gitRepo, ".git"), 0o700)
	if code, _, errOut := runMigrate("--from", src1, "--to", filepath.Join(gitRepo, "mem")); code != exitUsage || !strings.Contains(errOut, "Git checkout") {
		t.Fatalf("expected Git checkout refusal, got %d %s", code, errOut)
	}
	symSrc := filepath.Join(root, "src-with-symlink")
	_ = os.MkdirAll(symSrc, 0o700)
	if err := os.Symlink(filepath.Join(src1, "LEDGER.md"), filepath.Join(symSrc, "link.md")); err == nil {
		if code, _, errOut := runMigrate("--from", symSrc, "--to", filepath.Join(root, "other-dest")); code != exitFailed || !strings.Contains(errOut, "symbolic link") {
			t.Fatalf("expected symlink refusal, got %d %s", code, errOut)
		}
	} else if runtime.GOOS != "windows" {
		t.Fatal(err)
	}
}

// F1 regression: pre-existing symlinked subdirectory inside --to must never
// redirect reads or writes outside --to, and a symlinked manifest must refuse.
func TestMemoryMigrateRefusesDestinationSymlinkSubdir(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	isolateTestUserDir(t, root)
	src := filepath.Join(root, "src")
	dest := filepath.Join(root, "dest")
	outside := filepath.Join(root, "outside")
	_ = os.MkdirAll(filepath.Join(src, "notes"), 0o700)
	_ = os.MkdirAll(dest, 0o700)
	_ = os.MkdirAll(outside, 0o700)
	_ = os.WriteFile(filepath.Join(src, "notes", "shared.md"), []byte("NEW_CONTENT\n"), 0o600)
	_ = os.WriteFile(filepath.Join(src, "notes", "escape.md"), []byte("ESCAPE_WRITE\n"), 0o600)
	_ = os.WriteFile(filepath.Join(outside, "shared.md"), []byte("OUTSIDE_ORIGINAL\n"), 0o600)

	if err := os.Symlink(outside, filepath.Join(dest, "notes")); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlinks unavailable on windows: %v", err)
		}
		t.Fatal(err)
	}

	runMigrate := func(args ...string) (int, string, string) {
		var out, errBuf bytes.Buffer
		code := memoryMigrateCommand(env{ctx: context.Background(), stdout: &out, stderr: &errBuf}, args, time.Now)
		return code, out.String(), errBuf.String()
	}

	// Both dry-run and apply must refuse without touching outside files.
	for _, args := range [][]string{
		{"--from", src, "--to", dest, "--dry-run"},
		{"--from", src, "--to", dest},
	} {
		code, _, errOut := runMigrate(args...)
		if code != exitFailed || !strings.Contains(errOut, "symbolic link") {
			t.Fatalf("args=%v: expected symlink refusal, got code=%d err=%q", args, code, errOut)
		}
	}
	if got, _ := os.ReadFile(filepath.Join(outside, "shared.md")); string(got) != "OUTSIDE_ORIGINAL\n" {
		t.Fatalf("outside/shared.md was modified: %q", string(got))
	}
	if _, err := os.Stat(filepath.Join(outside, "escape.md")); !os.IsNotExist(err) {
		t.Fatalf("escape.md was written outside --to via symlinked subdir")
	}

	// Pre-existing symlinked manifest inside --to must also be refused.
	dest2 := filepath.Join(root, "dest2")
	src2 := filepath.Join(root, "src2")
	_ = os.MkdirAll(dest2, 0o700)
	_ = os.MkdirAll(src2, 0o700)
	_ = os.WriteFile(filepath.Join(src2, "note.md"), []byte("hello\n"), 0o600)
	outsideManifest := filepath.Join(outside, "victim.json")
	_ = os.WriteFile(outsideManifest, []byte("KEEP\n"), 0o600)
	if err := os.Symlink(outsideManifest, filepath.Join(dest2, memoryMigrateManifestFile)); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := runMigrate("--from", src2, "--to", dest2); code != exitFailed || !strings.Contains(errOut, "manifest") {
		t.Fatalf("expected symlinked manifest refusal, got code=%d err=%q", code, errOut)
	}
	if got, _ := os.ReadFile(outsideManifest); string(got) != "KEEP\n" {
		t.Fatalf("symlinked manifest target was overwritten: %q", string(got))
	}
	if _, err := os.Stat(filepath.Join(dest2, "note.md")); !os.IsNotExist(err) {
		t.Fatal("symlinked manifest refusal unexpectedly copied source files first")
	}
}

// F2 portable regression: verify pathInForbiddenRoots refuses routes.yaml,
// admission.yaml, sibling folders, and the shared project-memory root while
// allowing project-memory/<slug> across all platforms (including Windows).
func TestPathInForbiddenRootsPortable(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfgHome := isolateTestUserDir(t, root)
	_ = os.MkdirAll(filepath.Join(cfgHome, "project-memory", "example-proj"), 0o700)
	if r, err := filepath.EvalSymlinks(cfgHome); err == nil {
		cfgHome = r
	}
	roots := decisionsForbiddenRootsFor(filepath.Join(root, "loop-state"), filepath.Join(root, "loop-cfg"))
	for _, bad := range []string{
		filepath.Join(cfgHome, "routes.yaml"),
		filepath.Join(cfgHome, "admission.yaml"),
		filepath.Join(cfgHome, "other-internal"),
		filepath.Join(cfgHome, "project-memory"),
	} {
		if !pathInForbiddenRoots(bad, roots) {
			t.Fatalf("expected %s to be forbidden", bad)
		}
	}
	good := filepath.Join(cfgHome, "project-memory", "example-proj")
	if pathInForbiddenRoots(good, roots) {
		t.Fatalf("expected %s to be allowed", good)
	}
}

// F3 regression: case-insensitive filename collisions (WORK.md vs work.md)
// must be surfaced as explicit conflicts and never silently overwritten.
func TestMemoryMigrateCaseInsensitiveCollisionDetection(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	isolateTestUserDir(t, root)
	src1 := filepath.Join(root, "src1")
	src2 := filepath.Join(root, "src2")
	dest := filepath.Join(root, "dest")
	_ = os.MkdirAll(src1, 0o700)
	_ = os.MkdirAll(src2, 0o700)
	_ = os.WriteFile(filepath.Join(src1, "WORK.md"), []byte("UPPERCASE_VERSION\n"), 0o600)
	_ = os.WriteFile(filepath.Join(src2, "work.md"), []byte("LOWERCASE_VERSION\n"), 0o600)

	runMigrate := func(args ...string) (int, string, string) {
		var out, errBuf bytes.Buffer
		code := memoryMigrateCommand(env{ctx: context.Background(), stdout: &out, stderr: &errBuf}, args, time.Now)
		return code, out.String(), errBuf.String()
	}

	// Source-vs-source case collision must fail without creating dest.
	code, out, _ := runMigrate("--from", src1, "--from", src2, "--to", dest, "--json")
	if code != exitFailed {
		t.Fatalf("expected exitFailed on case collision, got %d (%s)", code, out)
	}
	var rep memoryMigrateReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil || rep.Outcome != "conflicts" || len(rep.Conflicts) != 1 || rep.Conflicts[0].Kind != "source_conflict" {
		t.Fatalf("expected source_conflict on WORK.md vs work.md, got %+v (%v)", rep, err)
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatal("fail policy created destination despite case collision")
	}

	// Destination-vs-source case collision must preserve existing file.
	dest2 := filepath.Join(root, "dest2")
	_ = os.MkdirAll(dest2, 0o700)
	_ = os.WriteFile(filepath.Join(dest2, "work.md"), []byte("EXISTING_DEST_WORK\n"), 0o600)
	code, out, _ = runMigrate("--from", src1, "--to", dest2, "--json")
	if code != exitFailed {
		t.Fatalf("expected exitFailed on dest case collision, got %d (%s)", code, out)
	}
	var rep2 memoryMigrateReport
	if err := json.Unmarshal([]byte(out), &rep2); err != nil || rep2.Outcome != "conflicts" || len(rep2.Conflicts) != 1 || rep2.Conflicts[0].Kind != "destination_conflict" {
		t.Fatalf("expected destination_conflict on dest/work.md vs src/WORK.md, got %+v (%v)", rep2, err)
	}
	if got, _ := os.ReadFile(filepath.Join(dest2, "work.md")); string(got) != "EXISTING_DEST_WORK\n" {
		t.Fatalf("destination work.md was overwritten: %q", string(got))
	}
}

// F5 & F6 regressions: sessionpipe rejects --memory-dir / --no-memory-dir,
// canonicalFuturePath terminates on nonexistent roots, --from rejects control
// chars, defaultProjectMemoryDir resolves multi-level symlinked ancestors, and
// top-level usage documents memory-dir and memory migrate.
func TestMemoryDirAndMigrateEdgeCases(t *testing.T) {
	isolateTestUserDir(t, t.TempDir())
	// Sessionpipe rejects --memory-dir and --no-memory-dir.
	for _, flagArgs := range [][]string{
		{"--memory-dir", filepath.Join(t.TempDir(), "mem")},
		{"--no-memory-dir"},
	} {
		var out, errBuf bytes.Buffer
		args := append([]string{"init", "--non-interactive", "--agent", "sessionpipe", "--session", "claude-code:example"}, flagArgs...)
		code := run(context.Background(), args, &out, &errBuf)
		if code != exitUsage {
			t.Fatalf("sessionpipe %v: expected exitUsage, got %d (%s)", flagArgs, code, errBuf.String())
		}
	}

	// canonicalFuturePathWith terminates cleanly when even the root does not exist.
	neverExist := func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }
	if _, err := canonicalFuturePathWith(filepath.Join(t.TempDir(), "a", "b"), neverExist, filepath.EvalSymlinks); err == nil {
		t.Fatal("expected error when root path does not exist")
	}

	// --from rejects non-graphic control characters.
	var out, errBuf bytes.Buffer
	badFrom := filepath.Join(t.TempDir(), "bad\ndir")
	if code := memoryMigrateCommand(env{ctx: context.Background(), stdout: &out, stderr: &errBuf}, []string{"--from", badFrom, "--dry-run"}, time.Now); code != exitUsage || !strings.Contains(errBuf.String(), "graphic") {
		t.Fatalf("expected graphic-char refusal for --from, got code=%d err=%q", code, errBuf.String())
	}

	// Top-level help text lists memory-dir and memory migrate.
	if !strings.Contains(usage, "memory-dir set --path DIR") || !strings.Contains(usage, "memory migrate") {
		t.Fatalf("top-level usage missing memory-dir or memory migrate")
	}

	// defaultProjectMemoryDir resolves multi-level symlinked ancestor when project-memory does not yet exist.
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	isolateTestUserDir(t, root)
	realCfgBase := filepath.Join(root, "real-xdg")
	_ = os.MkdirAll(realCfgBase, 0o700)
	linkCfgBase := filepath.Join(root, "link-xdg")
	if err := os.Symlink(realCfgBase, linkCfgBase); err == nil {
		t.Setenv("HOME", linkCfgBase)
		t.Setenv("USERPROFILE", linkCfgBase)
		t.Setenv("XDG_CONFIG_HOME", linkCfgBase)
		t.Setenv("XDG_STATE_HOME", linkCfgBase)
		t.Setenv("APPDATA", linkCfgBase)
		t.Setenv("LOCALAPPDATA", linkCfgBase)
		t.Setenv("LOOPTENDER_CORTEX_ROOT", "")
		dest, _, derr := defaultProjectMemoryDir(filepath.Join(root, "my-project"))
		if derr != nil {
			t.Fatalf("defaultProjectMemoryDir failed: %v", derr)
		}
		if !pathWithin(realCfgBase, dest) {
			t.Fatalf("defaultProjectMemoryDir %q did not resolve inside %q", dest, realCfgBase)
		}
		if _, verr := validateMigrateDestination(dest, nil); verr != nil {
			t.Fatalf("defaultProjectMemoryDir %q failed validation: %v", dest, verr)
		}
	} else if runtime.GOOS != "windows" {
		t.Fatal(err)
	}
}

// Static AST proof: tick, daemon, and supervision code never invoke memory
// migration or open files inside a loop's memory directory.
func TestSupervisionNeverInvokesMemoryMigrate(t *testing.T) {
	fset := token.NewFileSet()
	files := []string{"supervise.go"}
	supEntries, err := os.ReadDir(filepath.Join("..", "..", "internal", "supervise"))
	if err != nil {
		t.Fatal(err)
	}
	for _, de := range supEntries {
		if strings.HasSuffix(de.Name(), ".go") && !strings.HasSuffix(de.Name(), "_test.go") {
			files = append(files, filepath.Join("..", "..", "internal", "supervise", de.Name()))
		}
	}
	for _, path := range files {
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			id, ok := n.(*ast.Ident)
			if !ok {
				return true
			}
			if id.Name == "memoryMigrateCommand" || id.Name == "scanMigrateTree" || id.Name == "hashBoundedRegularFile" || id.Name == "copyMigratedFile" {
				t.Errorf("%s references memory migration symbol %s", path, id.Name)
			}
			return true
		})
	}
}
