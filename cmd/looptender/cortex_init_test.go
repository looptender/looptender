package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/handoff"
	"github.com/looptender/looptender/internal/prompt"
)

func setupCortexInitTestEnv(t *testing.T) {
	t.Helper()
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
}

func makeCortexTestRepo(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "-q"},
		{"config", "user.email", "test@example.com"},
		{"config", "user.name", "Test User"},
		{"config", "commit.gpgsign", "false"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("example\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "README.md"}, {"commit", "-q", "-m", "init"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

func runCLIForCortexInitTest(args ...string) (int, string, string) {
	var out, errBuf bytes.Buffer
	code := run(context.Background(), args, &out, &errBuf)
	return code, out.String(), errBuf.String()
}

func TestCortexInitAutoBindAndPrecedence(t *testing.T) {
	setupCortexInitTestEnv(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfgHome := isolateTestUserDir(t, root)
	if r, err := filepath.EvalSymlinks(cfgHome); err == nil {
		cfgHome = r
	}

	repo := filepath.Join(root, "workspace", "example-service")
	makeCortexTestRepo(t, repo)

	// 1. Register project with `looptender cortex init`.
	code, out, errOut := runCLIForCortexInitTest("cortex", "init", "--project", repo, "--slug", "example-svc", "--private", "--json")
	if code != exitOK {
		t.Fatalf("cortex init failed (%d): %s", code, errOut)
	}
	var cRep cortexInitReport
	if err := json.Unmarshal([]byte(out), &cRep); err != nil || cRep.Slug != "example-svc" || cRep.Canonical.Path == "" {
		t.Fatalf("unexpected cortex init report: %+v (%v) raw=%s", cRep, err, out)
	}
	cortexMemDir := cRep.Canonical.Path

	// 2. Dry-run text preview shows Cortex auto-bind and writes nothing.
	dryDir := filepath.Join(root, "loops", "loop-dry")
	code, out, errOut = runCLIForCortexInitTest(
		"init", "--non-interactive", "--dry-run",
		"--name", "loop-dry", "--agent", "bb", "--thread", "thr_example_dry", "--provider", "codex",
		"--project", repo, "--directory", dryDir, "--task", "Fictional dry-run task.",
	)
	if code != exitOK {
		t.Fatalf("init dry-run failed (%d): %s", code, errOut)
	}
	wantPreview := "Project memory directory (Cortex example-svc): " + cortexMemDir + "; looptender only checks that it is there and never opens files inside it. Decline it with --no-memory-dir."
	if !strings.Contains(out, wantPreview) {
		t.Fatalf("init dry-run preview missing Cortex line.\nwant substring: %s\ngot:\n%s", wantPreview, out)
	}
	if _, err := os.Stat(dryDir); !os.IsNotExist(err) {
		t.Fatalf("dry-run unexpectedly created loop directory: %v", err)
	}

	// 3. Text init auto-binds state/memory-dir.json and prints record confirmation.
	textDir := filepath.Join(root, "loops", "loop-text")
	code, out, errOut = runCLIForCortexInitTest(
		"init", "--non-interactive",
		"--name", "loop-text", "--agent", "bb", "--thread", "thr_example_text", "--provider", "codex",
		"--project", repo, "--directory", textDir, "--task", "Fictional text task.",
	)
	if code != exitOK {
		t.Fatalf("init text failed (%d): %s", code, errOut)
	}
	if !strings.Contains(out, "This loop names Cortex project example-svc's memory directory.") {
		t.Fatalf("init text missing Cortex confirmation:\n%s", out)
	}
	gotMem, err := control.LoadMemoryDir(filepath.Join(textDir, "state"))
	if err != nil || gotMem == nil || gotMem.Path != cortexMemDir || gotMem.By != "setup" {
		t.Fatalf("unexpected auto-bound memory-dir.json: %+v (%v)", gotMem, err)
	}

	// 4. JSON init reports source: "cortex", from: "<slug>".
	jsonDir := filepath.Join(root, "loops", "loop-json")
	code, out, errOut = runCLIForCortexInitTest(
		"init", "--non-interactive", "--json",
		"--name", "loop-json", "--agent", "bb", "--thread", "thr_example_json", "--provider", "codex",
		"--project", repo, "--directory", jsonDir, "--task", "Fictional json task.",
	)
	if code != exitOK {
		t.Fatalf("init json failed (%d): %s", code, errOut)
	}
	var repJSON struct {
		MemoryDir *initMemoryDirReport `json:"memoryDir"`
	}
	if err := json.Unmarshal([]byte(out), &repJSON); err != nil || repJSON.MemoryDir == nil ||
		repJSON.MemoryDir.Path != cortexMemDir || repJSON.MemoryDir.Source != memoryDirCortex || repJSON.MemoryDir.From != "example-svc" {
		t.Fatalf("unexpected init JSON memoryDir: %+v (%v) raw=%s", repJSON.MemoryDir, err, out)
	}

	// 5. --no-memory-dir declines Cortex auto-bind even without --succeeds.
	optOutDir := filepath.Join(root, "loops", "loop-optout")
	code, out, errOut = runCLIForCortexInitTest(
		"init", "--non-interactive", "--json",
		"--name", "loop-optout", "--agent", "bb", "--thread", "thr_example_optout", "--provider", "codex",
		"--project", repo, "--directory", optOutDir, "--task", "Fictional opt-out task.",
		"--no-memory-dir",
	)
	if code != exitOK {
		t.Fatalf("init --no-memory-dir failed (%d): %s", code, errOut)
	}
	var repOptOut struct {
		MemoryDir *initMemoryDirReport `json:"memoryDir"`
	}
	if err := json.Unmarshal([]byte(out), &repOptOut); err != nil || repOptOut.MemoryDir != nil {
		t.Fatalf("expected nil memoryDir with --no-memory-dir, got %+v (%v)", repOptOut.MemoryDir, err)
	}
	if m, err := control.LoadMemoryDir(filepath.Join(optOutDir, "state")); err != nil || m != nil {
		t.Fatalf("opt-out loop should have no memory-dir.json: %+v %v", m, err)
	}

	// 6. --no-memory-dir + --memory-dir remains mutually exclusive.
	customMemDir := filepath.Join(root, "private-custom-mem")
	if err := os.MkdirAll(customMemDir, 0o700); err != nil {
		t.Fatal(err)
	}
	conflictDir := filepath.Join(root, "loops", "loop-conflict")
	code, _, errOut = runCLIForCortexInitTest(
		"init", "--non-interactive",
		"--name", "loop-conflict", "--agent", "bb", "--thread", "thr_example_conflict", "--provider", "codex",
		"--project", repo, "--directory", conflictDir, "--task", "Fictional conflict task.",
		"--memory-dir", customMemDir, "--no-memory-dir",
	)
	if code == exitOK || !strings.Contains(errOut, "--no-memory-dir cannot be combined with --memory-dir") {
		t.Fatalf("expected mutual-exclusion error, got code=%d stderr=%q", code, errOut)
	}

	// 7. Explicit --memory-dir overrides Cortex auto-bind (source: "named").
	namedDir := filepath.Join(root, "loops", "loop-named")
	code, out, errOut = runCLIForCortexInitTest(
		"init", "--non-interactive", "--json",
		"--name", "loop-named", "--agent", "bb", "--thread", "thr_example_named", "--provider", "codex",
		"--project", repo, "--directory", namedDir, "--task", "Fictional named task.",
		"--memory-dir", customMemDir,
	)
	if code != exitOK {
		t.Fatalf("init --memory-dir override failed (%d): %s", code, errOut)
	}
	var repNamed struct {
		MemoryDir *initMemoryDirReport `json:"memoryDir"`
	}
	if err := json.Unmarshal([]byte(out), &repNamed); err != nil || repNamed.MemoryDir == nil ||
		repNamed.MemoryDir.Path != customMemDir || repNamed.MemoryDir.Source != memoryDirNamed || repNamed.MemoryDir.From != "" {
		t.Fatalf("expected named override, got %+v (%v) raw=%s", repNamed.MemoryDir, err, out)
	}

	// 8. --succeeds from predecessor WITH custom memory-dir preserves "inherited" precedence over Cortex.
	namedCfgPath := filepath.Join(namedDir, config.FileName)
	succInhDir := filepath.Join(root, "loops", "loop-succ-inh")
	code, out, errOut = runCLIForCortexInitTest(
		"init", "--non-interactive", "--json",
		"--name", "loop-succ-inh", "--agent", "bb", "--thread", "thr_example_succ_inh", "--provider", "codex",
		"--project", repo, "--directory", succInhDir, "--task", "Continue custom memory.",
		"--succeeds", namedCfgPath,
	)
	if code != exitOK {
		t.Fatalf("init --succeeds inherit failed (%d): %s", code, errOut)
	}
	var repSuccInh struct {
		MemoryDir *initMemoryDirReport `json:"memoryDir"`
	}
	if err := json.Unmarshal([]byte(out), &repSuccInh); err != nil || repSuccInh.MemoryDir == nil ||
		repSuccInh.MemoryDir.Path != customMemDir || repSuccInh.MemoryDir.Source != memoryDirInherited || repSuccInh.MemoryDir.From != "loop-named" {
		t.Fatalf("expected inherited memoryDir over Cortex, got %+v (%v) raw=%s", repSuccInh.MemoryDir, err, out)
	}

	// 9. --succeeds + --no-memory-dir declines both predecessor inheritance AND Cortex auto-bind.
	succDeclineDir := filepath.Join(root, "loops", "loop-succ-decline")
	code, out, errOut = runCLIForCortexInitTest(
		"init", "--non-interactive", "--json",
		"--name", "loop-succ-decline", "--agent", "bb", "--thread", "thr_example_succ_decline", "--provider", "codex",
		"--project", repo, "--directory", succDeclineDir, "--task", "Decline both.",
		"--succeeds", namedCfgPath, "--no-memory-dir",
	)
	if code != exitOK {
		t.Fatalf("init --succeeds --no-memory-dir failed (%d): %s", code, errOut)
	}
	var repSuccDec struct {
		MemoryDir *initMemoryDirReport `json:"memoryDir"`
	}
	if err := json.Unmarshal([]byte(out), &repSuccDec); err != nil || repSuccDec.MemoryDir != nil {
		t.Fatalf("expected nil memoryDir with --succeeds --no-memory-dir, got %+v (%v)", repSuccDec.MemoryDir, err)
	}

	// 10. --succeeds from predecessor WITHOUT memory-dir falls through to Cortex auto-bind.
	optOutCfgPath := filepath.Join(optOutDir, config.FileName)
	succFallthroughDir := filepath.Join(root, "loops", "loop-succ-cortex")
	code, out, errOut = runCLIForCortexInitTest(
		"init", "--non-interactive", "--json",
		"--name", "loop-succ-cortex", "--agent", "bb", "--thread", "thr_example_succ_cortex", "--provider", "codex",
		"--project", repo, "--directory", succFallthroughDir, "--task", "Fall through to Cortex.",
		"--succeeds", optOutCfgPath,
	)
	if code != exitOK {
		t.Fatalf("init --succeeds fallthrough failed (%d): %s", code, errOut)
	}
	var repSuccCortex struct {
		MemoryDir *initMemoryDirReport `json:"memoryDir"`
	}
	if err := json.Unmarshal([]byte(out), &repSuccCortex); err != nil || repSuccCortex.MemoryDir == nil ||
		repSuccCortex.MemoryDir.Path != cortexMemDir || repSuccCortex.MemoryDir.Source != memoryDirCortex || repSuccCortex.MemoryDir.From != "example-svc" {
		t.Fatalf("expected Cortex fallthrough when predecessor had no memory-dir, got %+v (%v) raw=%s", repSuccCortex.MemoryDir, err, out)
	}

	// 11. Symlinked project path resolves to the same canonical repo and auto-binds (Unix).
	if runtime.GOOS != "windows" {
		repoLink := filepath.Join(root, "workspace", "example-service-link")
		if err := os.Symlink(repo, repoLink); err != nil {
			t.Fatal(err)
		}
		symDir := filepath.Join(root, "loops", "loop-sym")
		code, out, errOut = runCLIForCortexInitTest(
			"init", "--non-interactive", "--json",
			"--name", "loop-sym", "--agent", "bb", "--thread", "thr_example_sym", "--provider", "codex",
			"--project", repoLink, "--directory", symDir, "--task", "Symlinked repo task.",
		)
		if code != exitOK {
			t.Fatalf("init symlinked repo failed (%d): %s", code, errOut)
		}
		var repSym struct {
			MemoryDir *initMemoryDirReport `json:"memoryDir"`
		}
		if err := json.Unmarshal([]byte(out), &repSym); err != nil || repSym.MemoryDir == nil ||
			repSym.MemoryDir.Path != cortexMemDir || repSym.MemoryDir.Source != memoryDirCortex || repSym.MemoryDir.From != "example-svc" {
			t.Fatalf("symlinked repo did not auto-bind Cortex: %+v (%v) raw=%s", repSym.MemoryDir, err, out)
		}
	}
}

func TestCortexInitAutoBindAmbiguousAndFaults(t *testing.T) {
	setupCortexInitTestEnv(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfgHome := isolateTestUserDir(t, root)
	if r, err := filepath.EvalSymlinks(cfgHome); err == nil {
		cfgHome = r
	}

	repoA := filepath.Join(root, "workspace", "alpha-repo")
	repoB := filepath.Join(root, "workspace", "beta-repo")
	makeCortexTestRepo(t, repoA)
	makeCortexTestRepo(t, repoB)

	// 1. Absent registry.json: init succeeds silently with nil memoryDir and no Cortex warning.
	noRegDir := filepath.Join(root, "loops", "loop-noreg")
	code, out, errOut := runCLIForCortexInitTest(
		"init", "--non-interactive", "--json",
		"--name", "loop-noreg", "--agent", "bb", "--thread", "thr_example_noreg", "--provider", "codex",
		"--project", repoA, "--directory", noRegDir, "--task", "No registry task.",
	)
	if code != exitOK {
		t.Fatalf("init without registry failed (%d): %s", code, errOut)
	}
	if strings.Contains(errOut, "Cortex project") || strings.Contains(errOut, "project memory") {
		t.Fatalf("unexpected Cortex warning when registry is absent: %q", errOut)
	}
	var repNoReg struct {
		MemoryDir *initMemoryDirReport `json:"memoryDir"`
	}
	if err := json.Unmarshal([]byte(out), &repNoReg); err != nil || repNoReg.MemoryDir != nil {
		t.Fatalf("expected nil memoryDir without registry, got %+v (%v)", repNoReg.MemoryDir, err)
	}

	// Register both repoA (alpha) and repoB (beta).
	if c, _, eOut := runCLIForCortexInitTest("cortex", "init", "--project", repoA, "--slug", "alpha"); c != exitOK {
		t.Fatalf("cortex init alpha failed (%d): %s", c, eOut)
	}
	if c, _, eOut := runCLIForCortexInitTest("cortex", "init", "--project", repoB, "--slug", "beta"); c != exitOK {
		t.Fatalf("cortex init beta failed (%d): %s", c, eOut)
	}

	// 1b. Multiple repo entries pointing to the same Cortex slug deduplicate cleanly and auto-bind (Unix).
	if runtime.GOOS != "windows" {
		repoALink := filepath.Join(root, "workspace", "alpha-repo-link")
		if err := os.Symlink(repoA, repoALink); err != nil {
			t.Fatal(err)
		}
		sameSlugDir := filepath.Join(root, "loops", "loop-same-slug")
		code, out, errOut = runCLIForCortexInitTest(
			"init", "--non-interactive", "--json",
			"--name", "loop-same-slug", "--agent", "bb", "--thread", "thr_example_same_slug", "--provider", "codex",
			"--project", repoA, "--repository", repoA, "--repository", repoALink, "--directory", sameSlugDir,
			"--task", "Same slug multi-repo task.",
		)
		if code != exitOK {
			t.Fatalf("init with duplicate-slug repos failed (%d): %s", code, errOut)
		}
		var repSame struct {
			MemoryDir *initMemoryDirReport `json:"memoryDir"`
		}
		wantAlphaMem := filepath.Join(cfgHome, "projects", "alpha", "memory")
		if err := json.Unmarshal([]byte(out), &repSame); err != nil || repSame.MemoryDir == nil ||
			repSame.MemoryDir.Path != wantAlphaMem || repSame.MemoryDir.Source != memoryDirCortex || repSame.MemoryDir.From != "alpha" {
			t.Fatalf("expected deduplicated Cortex auto-bind for alpha, got %+v (%v) raw=%s", repSame.MemoryDir, err, out)
		}
	}

	// 2. Ambiguous multi-repo matching two different Cortex slugs skips auto-bind cleanly.
	ambigDir := filepath.Join(root, "loops", "loop-ambig")
	code, out, errOut = runCLIForCortexInitTest(
		"init", "--non-interactive", "--json",
		"--name", "loop-ambig", "--agent", "bb", "--thread", "thr_example_ambig", "--provider", "codex",
		"--project", repoA, "--repository", repoA, "--repository", repoB, "--directory", ambigDir,
		"--task", "Ambiguous multi-repo task.",
	)
	if code != exitOK {
		t.Fatalf("init with ambiguous Cortex repos failed (%d): %s", code, errOut)
	}
	var repAmbig struct {
		MemoryDir *initMemoryDirReport `json:"memoryDir"`
	}
	if err := json.Unmarshal([]byte(out), &repAmbig); err != nil || repAmbig.MemoryDir != nil {
		t.Fatalf("expected nil memoryDir on ambiguous Cortex match, got %+v (%v)", repAmbig.MemoryDir, err)
	}
	if !strings.Contains(errOut, "alpha, beta") || !strings.Contains(errOut, "--memory-dir") {
		t.Fatalf("expected calm ambiguity warning naming slugs and --memory-dir, got: %q", errOut)
	}
	if strings.Contains(errOut, repoA) || strings.Contains(errOut, repoB) {
		t.Fatalf("ambiguity warning leaked private repo paths: %q", errOut)
	}

	// 3. Missing Cortex memory dir emits calm non-fatal warning and does not break init.
	alphaMemDir := filepath.Join(cfgHome, "projects", "alpha", "memory")
	if err := os.RemoveAll(alphaMemDir); err != nil {
		t.Fatal(err)
	}
	missDir := filepath.Join(root, "loops", "loop-missing-mem")
	code, out, errOut = runCLIForCortexInitTest(
		"init", "--non-interactive", "--json",
		"--name", "loop-missing-mem", "--agent", "bb", "--thread", "thr_example_miss", "--provider", "codex",
		"--project", repoA, "--directory", missDir, "--task", "Missing cortex dir task.",
	)
	if code != exitOK {
		t.Fatalf("init with missing Cortex dir failed (%d): %s", code, errOut)
	}
	var repMiss struct {
		MemoryDir *initMemoryDirReport `json:"memoryDir"`
	}
	if err := json.Unmarshal([]byte(out), &repMiss); err != nil || repMiss.MemoryDir != nil {
		t.Fatalf("expected nil memoryDir when Cortex dir is missing, got %+v (%v)", repMiss.MemoryDir, err)
	}
	if !strings.Contains(errOut, "Cortex project alpha's memory directory is not usable") {
		t.Fatalf("expected calm warning for missing Cortex dir, got: %q", errOut)
	}

	// 4. Tampered registry.json pointing outside canonical projects/<slug>/memory is refused cleanly.
	elsewhere := filepath.Join(root, "outside-tampered")
	if err := os.MkdirAll(elsewhere, 0o700); err != nil {
		t.Fatal(err)
	}
	regPath := filepath.Join(cfgHome, "projects", cortexRegistryFileName)
	tampered := cortexRegistry{
		SchemaVersion: cortexSchemaVersion,
		Projects: map[string]cortexProjectEntry{
			repoB: {Slug: "beta", RepoPath: repoB, MemoryDir: elsewhere, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()},
		},
	}
	rawTampered, _ := json.Marshal(tampered)
	if err := os.WriteFile(regPath, rawTampered, 0o600); err != nil {
		t.Fatal(err)
	}
	tampDir := filepath.Join(root, "loops", "loop-tampered")
	code, out, errOut = runCLIForCortexInitTest(
		"init", "--non-interactive", "--json",
		"--name", "loop-tampered", "--agent", "bb", "--thread", "thr_example_tamp", "--provider", "codex",
		"--project", repoB, "--directory", tampDir, "--task", "Tampered registry task.",
	)
	if code != exitOK {
		t.Fatalf("init with tampered registry failed (%d): %s", code, errOut)
	}
	var repTamp struct {
		MemoryDir *initMemoryDirReport `json:"memoryDir"`
	}
	if err := json.Unmarshal([]byte(out), &repTamp); err != nil || repTamp.MemoryDir != nil {
		t.Fatalf("expected nil memoryDir on tampered registry entry, got %+v (%v)", repTamp.MemoryDir, err)
	}
	if !strings.Contains(errOut, "outside its canonical location") {
		t.Fatalf("expected canonical-location warning, got: %q", errOut)
	}

	// 5. Corrupt registry.json never breaks init and never leaks private paths.
	if err := os.WriteFile(regPath, []byte("{corrupt json"), 0o600); err != nil {
		t.Fatal(err)
	}
	corruptDir := filepath.Join(root, "loops", "loop-corrupt")
	code, out, errOut = runCLIForCortexInitTest(
		"init", "--non-interactive", "--json",
		"--name", "loop-corrupt", "--agent", "bb", "--thread", "thr_example_corrupt", "--provider", "codex",
		"--project", repoB, "--directory", corruptDir, "--task", "Corrupt registry task.",
	)
	if code != exitOK {
		t.Fatalf("init with corrupt registry failed (%d): %s", code, errOut)
	}
	var repCorrupt struct {
		MemoryDir *initMemoryDirReport `json:"memoryDir"`
	}
	if err := json.Unmarshal([]byte(out), &repCorrupt); err != nil || repCorrupt.MemoryDir != nil {
		t.Fatalf("expected nil memoryDir on corrupt registry, got %+v (%v)", repCorrupt.MemoryDir, err)
	}
	if !strings.Contains(errOut, "Cortex projects registry could not be read") || strings.Contains(errOut, cfgHome) {
		t.Fatalf("expected path-free corrupt registry warning, got: %q", errOut)
	}

	// 6. Symlinked projects/ root is refused cleanly without breaking init (Unix).
	if runtime.GOOS != "windows" {
		projectsDir := filepath.Join(cfgHome, "projects")
		realProjects := filepath.Join(root, "real-projects")
		if err := os.RemoveAll(projectsDir); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(realProjects, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(realProjects, projectsDir); err != nil {
			t.Fatal(err)
		}
		symRootDir := filepath.Join(root, "loops", "loop-symroot")
		code, out, errOut = runCLIForCortexInitTest(
			"init", "--non-interactive", "--json",
			"--name", "loop-symroot", "--agent", "bb", "--thread", "thr_example_symroot", "--provider", "codex",
			"--project", repoB, "--directory", symRootDir, "--task", "Symlinked projects root task.",
		)
		if code != exitOK {
			t.Fatalf("init with symlinked projects root failed (%d): %s", code, errOut)
		}
		var repSymRoot struct {
			MemoryDir *initMemoryDirReport `json:"memoryDir"`
		}
		if err := json.Unmarshal([]byte(out), &repSymRoot); err != nil || repSymRoot.MemoryDir != nil {
			t.Fatalf("expected nil memoryDir on symlinked projects root, got %+v (%v)", repSymRoot.MemoryDir, err)
		}
		if !strings.Contains(errOut, "Cortex projects registry could not be read") || strings.Contains(errOut, realProjects) {
			t.Fatalf("expected path-free symlinked projects root warning, got: %q", errOut)
		}
	}
}

func TestCortexInitEndToEndPromptGoalAndHandoffStatOnly(t *testing.T) {
	setupCortexInitTestEnv(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfgHome := isolateTestUserDir(t, root)
	if r, err := filepath.EvalSymlinks(cfgHome); err == nil {
		cfgHome = r
	}

	repo := filepath.Join(root, "workspace", "example-e2e")
	makeCortexTestRepo(t, repo)

	// 1. cortex init creates canonical memory directory.
	code, out, errOut := runCLIForCortexInitTest("cortex", "init", "--project", repo, "--slug", "example-e2e", "--private", "--json")
	if code != exitOK {
		t.Fatalf("cortex init failed (%d): %s", code, errOut)
	}
	var cRep cortexInitReport
	if err := json.Unmarshal([]byte(out), &cRep); err != nil || cRep.Canonical.Path == "" {
		t.Fatalf("unexpected cortex init report: %+v (%v)", cRep, err)
	}
	memDir := cRep.Canonical.Path

	// Write a secret prose file inside the Cortex memory directory; looptender must never open or surface its contents.
	const secretSentinel = "SECRET_CORTEX_PROSE_NEVER_OPENED_BY_LOOPTENDER"
	if err := os.WriteFile(filepath.Join(memDir, "WORK.md"), []byte(secretSentinel+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 2. looptender init --with-goal auto-binds Cortex memory-dir.json.
	loopDir := filepath.Join(root, "loops", "loop-e2e")
	code, _, errOut = runCLIForCortexInitTest(
		"init", "--non-interactive", "--with-goal", "--json",
		"--name", "loop-e2e", "--agent", "bb", "--thread", "thr_example_e2e", "--provider", "codex",
		"--project", repo, "--directory", loopDir, "--task", "Complete the fictional end-to-end task.",
	)
	if code != exitOK {
		t.Fatalf("init --with-goal failed (%d): %s", code, errOut)
	}
	cfg, err := config.Load(filepath.Join(loopDir, config.FileName))
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	cfg.Loop.PromptGoal = true

	// 3. Turn-1 full prompt_goal wake surfaces the exact Cortex memoryDir pointer without opening any file.
	msg, err := prompt.ComposeGoal(cfg.Loop, "Continue the fictional task.")
	if err != nil {
		t.Fatalf("prompt.ComposeGoal: %v", err)
	}
	wantPointer := `"memoryDir": "` + memDir + `"`
	if !strings.Contains(msg.Text, wantPointer) {
		t.Fatalf("ComposeGoal missing Cortex memoryDir pointer %s\nfull:\n%s", wantPointer, msg.Text)
	}
	if strings.Contains(msg.Text, secretSentinel) {
		t.Fatal("ComposeGoal leaked secret file contents from Cortex memoryDir")
	}

	// 4. Handoff brief also surfaces the exact Cortex memoryDir pointer without opening any file
	// (JSON goal context when prompt_goal is enabled, plain pointer line when disabled).
	briefGoal, err := handoff.ComposeBrief(cfg.Loop, handoff.Facts{
		Loop:   cfg.Loop.Name,
		At:     time.Now().UTC(),
		From:   "primary",
		To:     "fallback",
		Reason: "rate_limit",
	})
	if err != nil {
		t.Fatalf("handoff.ComposeBrief (prompt_goal): %v", err)
	}
	if !strings.Contains(briefGoal.Text, wantPointer) {
		t.Fatalf("ComposeBrief (prompt_goal) missing Cortex memoryDir pointer:\n%s", briefGoal.Text)
	}
	if strings.Contains(briefGoal.Text, secretSentinel) {
		t.Fatal("ComposeBrief (prompt_goal) leaked secret file contents from Cortex memoryDir")
	}

	plainLoop := cfg.Loop
	plainLoop.PromptGoal = false
	briefPlain, err := handoff.ComposeBrief(plainLoop, handoff.Facts{
		Loop:   plainLoop.Name,
		At:     time.Now().UTC(),
		From:   "primary",
		To:     "fallback",
		Reason: "rate_limit",
	})
	if err != nil {
		t.Fatalf("handoff.ComposeBrief (plain): %v", err)
	}
	if !strings.Contains(briefPlain.Text, "Project memory directory: "+memDir) {
		t.Fatalf("ComposeBrief (plain) missing Cortex memoryDir pointer:\n%s", briefPlain.Text)
	}
	if strings.Contains(briefPlain.Text, secretSentinel) {
		t.Fatal("ComposeBrief (plain) leaked secret file contents from Cortex memoryDir")
	}
}
