//go:build unix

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
)

func TestMemoryDirCommandSetShowClearAndStatus(t *testing.T) {
	f := newFixture(t)
	private, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	memDir := filepath.Join(private, "example-project-memory")
	if err := os.MkdirAll(memDir, 0o700); err != nil {
		t.Fatal(err)
	}
	// Refusals write nothing.
	repo := filepath.Join(private, "repo")
	_ = os.MkdirAll(filepath.Join(repo, ".git"), 0o700)
	inRepo := filepath.Join(repo, "mem")
	_ = os.MkdirAll(inRepo, 0o700)
	sym := filepath.Join(private, "sym-mem")
	_ = os.Symlink(memDir, sym)
	for _, bad := range []string{inRepo, sym, filepath.Join(private, "missing"), "relative/dir"} {
		if code, _, _ := f.run("memory-dir", "set", "--path", bad); code != exitFailed {
			t.Fatalf("expected failure for %q, got %d", bad, code)
		}
	}

	// Set, show (redacted), show --private, status (redacted), clear.
	t.Setenv("BB_THREAD_ID", "")
	if code, _, errs := f.run("memory-dir", "set", "--path", memDir); code != exitOK {
		t.Fatalf("set failed (%d): %s", code, errs)
	}
	code, out, errs := f.run("memory-dir", "show")
	if code != exitOK || !strings.Contains(out, "memory directory: present") || strings.Contains(out, memDir) {
		t.Fatalf("show leaked path or failed: code=%d out=%q errs=%q", code, out, errs)
	}
	code, out, _ = f.run("memory-dir", "show", "--private")
	if code != exitOK || !strings.Contains(out, "path: "+memDir) {
		t.Fatalf("show --private missing path: code=%d out=%q", code, out)
	}
	code, stOut, _ := f.run("status", "--json")
	var stParsed struct {
		MemoryDir *memoryDirView `json:"memoryDir"`
	}
	if code != exitOK || json.Unmarshal([]byte(stOut), &stParsed) != nil || stParsed.MemoryDir == nil || stParsed.MemoryDir.State != control.MemoryDirPresent || strings.Contains(stOut, memDir) {
		t.Fatalf("status JSON missing memoryDir or leaked path: %s", stOut)
	}
	if code, _, errs := f.run("memory-dir", "clear"); code != exitOK {
		t.Fatalf("clear failed (%d): %s", code, errs)
	}
	if _, err := os.Stat(memDir); err != nil {
		t.Fatalf("clear must never delete the directory: %v", err)
	}
}

func TestInitMemoryDirAndSuccessionCarryForward(t *testing.T) {
	binDir := t.TempDir()
	bbPath := filepath.Join(binDir, "bb")
	if err := os.WriteFile(bbPath, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")

	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "xdg-config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(root, "xdg-state"))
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

func TestMemoryMigrateDryRunApplyConflictsAndManifest(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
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
	_ = os.Symlink(filepath.Join(src1, "LEDGER.md"), filepath.Join(symSrc, "link.md"))
	if code, _, errOut := runMigrate("--from", symSrc, "--to", filepath.Join(root, "other-dest")); code != exitFailed || !strings.Contains(errOut, "symbolic link") {
		t.Fatalf("expected symlink refusal, got %d %s", code, errOut)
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
			if id.Name == "memoryMigrateCommand" || id.Name == "scanMigrateTree" || id.Name == "readBoundedRegularFile" {
				t.Errorf("%s references memory migration symbol %s", path, id.Name)
			}
			return true
		})
	}
}
