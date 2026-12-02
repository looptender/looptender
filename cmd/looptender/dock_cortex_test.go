//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
)

func TestDockCortexCanonicalBindingWithoutLinkedTargets(t *testing.T) {
	for _, tc := range []struct {
		name         string
		createTarget bool
		drift        bool
		wantState    string
		wantTargets  int
		wantDrifted  int
	}{
		{name: "absent", wantState: "bound"},
		{name: "empty", createTarget: true, wantState: "bound", wantTargets: 1},
		{name: "drifted", createTarget: true, drift: true, wantState: "drifted", wantTargets: 1, wantDrifted: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			cfgHome := isolateTestUserDir(t, root)
			t.Setenv("BB_THREAD_ID", "")
			t.Setenv(control.SupervisedLoopVar, "")
			repo := filepath.Join(root, "work", "app-canonical")
			if err := os.MkdirAll(repo, 0o700); err != nil {
				t.Fatal(err)
			}
			var out, errBuf bytes.Buffer
			if code := cortexCommand(env{ctx: context.Background(), stdout: &out, stderr: &errBuf}, []string{"init", "--project", repo}); code != exitOK {
				t.Fatalf("cortex init failed (%d): %s", code, errBuf.String())
			}
			canonical := filepath.Join(cfgHome, "projects", "app-canonical", "memory")
			if tc.createTarget {
				target := filepath.Join(root, "home", ".claude", "projects", encodeClaudeProjectPath(repo), "memory")
				if err := os.MkdirAll(target, 0o700); err != nil {
					t.Fatal(err)
				}
				if tc.drift {
					if err := os.WriteFile(filepath.Join(target, "MEMORY.md"), []byte("PRIVATE_FIXTURE_PROSE\n"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
			}
			regDir := filepath.Join(root, "registry")
			cfgPath, stateDir := registerTestLoopForRepo(t, root, regDir, "loop-canonical", repo)
			now := time.Now().UTC()
			if err := control.SaveMemoryDir(stateDir, control.MemoryDir{Path: canonical, By: "person", NamedAt: now, Baseline: control.MemoryDirStamp{ModTime: now}}); err != nil {
				t.Fatal(err)
			}
			cfg, err := config.Load(cfgPath)
			if err != nil {
				t.Fatal(err)
			}
			view := dockCortexOf(cfg, filepath.Join(root, "accounts"))
			if view == nil || view.State != tc.wantState || view.Slug != "app-canonical" || view.LinkedCount != 0 || view.DriftedCount != tc.wantDrifted || view.TargetCount != tc.wantTargets || view.ChangedAt.IsZero() {
				t.Fatalf("unexpected canonical binding view: %+v", view)
			}
			raw, err := json.Marshal(view)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(raw), `"slug":"app-canonical"`) || strings.Contains(string(raw), root) || strings.Contains(string(raw), "PRIVATE_FIXTURE_PROSE") {
				t.Fatalf("canonical binding JSON lost slug or leaked private data: %s", raw)
			}
		})
	}
}

func TestDockCortexStatOnlyStatesAndNoPathLeak(t *testing.T) {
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

	fakeCLI := filepath.Join(root, "bin", "claude")
	_ = os.MkdirAll(filepath.Dir(fakeCLI), 0o700)
	_ = os.WriteFile(fakeCLI, []byte("#!/bin/sh\nexit 0\n"), 0o700)

	accDir, err := accountsDirectory("")
	if err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(accDir, 0o700)
	acctExtra := filepath.Join(root, "claude-extra")
	_ = os.MkdirAll(acctExtra, 0o700)
	addTestClaudeAccount(t, accDir, "Claude Extra", "claude-code", "explicit_directory", acctExtra, fakeCLI, root)

	defaultClaude := filepath.Join(home, ".claude")
	_ = os.MkdirAll(defaultClaude, 0o700)

	runCortex := func(args ...string) {
		t.Helper()
		var out, errBuf bytes.Buffer
		if code := cortexCommand(env{ctx: context.Background(), stdout: &out, stderr: &errBuf}, args); code != exitOK {
			t.Fatalf("cortex %v failed (%d): %s", args, code, errBuf.String())
		}
	}

	now := time.Now().UTC()
	saveMem := func(stateDir, memDir string) {
		t.Helper()
		if err := control.SaveMemoryDir(stateDir, control.MemoryDir{
			Path:     memDir,
			By:       "person",
			NamedAt:  now,
			Baseline: control.MemoryDirStamp{ModTime: now},
		}); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Linked loop: registered Cortex + memory-dir matches canonical + both Claude targets linked.
	repoLinked := filepath.Join(root, "work", "app-linked")
	_ = os.MkdirAll(repoLinked, 0o700)
	runCortex("init", "--project", repoLinked)
	runCortex("link", "--project", repoLinked)
	canonLinked := filepath.Join(cfgHome, "projects", "app-linked", "memory")
	_ = os.WriteFile(filepath.Join(canonLinked, "MEMORY.md"), []byte("SECRET_CORTEX_PROSE\n"), 0o600)
	cfgLinked, stateLinked := registerTestLoopForRepo(t, root, regDir, "loop-linked", repoLinked)
	saveMem(stateLinked, canonLinked)

	// 2. Drifted loop: registered Cortex + memory-dir matches canonical + default linked, extra has unlinked_data.
	repoDrifted := filepath.Join(root, "work", "app-drifted")
	_ = os.MkdirAll(repoDrifted, 0o700)
	runCortex("init", "--project", repoDrifted)
	canonDrifted := filepath.Join(cfgHome, "projects", "app-drifted", "memory")
	encDrifted := encodeClaudeProjectPath(repoDrifted)
	_ = os.MkdirAll(filepath.Join(defaultClaude, "projects", encDrifted), 0o700)
	_ = os.Symlink(canonDrifted, filepath.Join(defaultClaude, "projects", encDrifted, "memory"))
	_ = os.MkdirAll(filepath.Join(acctExtra, "projects", encDrifted, "memory"), 0o700)
	_ = os.WriteFile(filepath.Join(acctExtra, "projects", encDrifted, "memory", "drift.md"), []byte("DRIFT_PROSE\n"), 0o600)
	cfgDrifted, stateDrifted := registerTestLoopForRepo(t, root, regDir, "loop-drifted", repoDrifted)
	saveMem(stateDrifted, canonDrifted)

	// 3. Bound (non-Cortex) loop: present memory-dir outside Cortex registry.
	repoBound := filepath.Join(root, "work", "app-bound")
	_ = os.MkdirAll(repoBound, 0o700)
	plainMem := filepath.Join(root, "plain-memory-folder")
	_ = os.MkdirAll(plainMem, 0o700)
	cfgBound, stateBound := registerTestLoopForRepo(t, root, regDir, "loop-bound", repoBound)
	saveMem(stateBound, plainMem)

	// 4. Unlinked loop: repo registered in Cortex, loop has no memory-dir.json yet.
	repoUnlinked := filepath.Join(root, "work", "app-unlinked")
	_ = os.MkdirAll(repoUnlinked, 0o700)
	runCortex("init", "--project", repoUnlinked)
	cfgUnlinked, _ := registerTestLoopForRepo(t, root, regDir, "loop-unlinked", repoUnlinked)

	// 5. Missing loop: memory-dir.json points to a folder that was removed.
	repoMissing := filepath.Join(root, "work", "app-missing")
	_ = os.MkdirAll(repoMissing, 0o700)
	goneMem := filepath.Join(root, "deleted-memory-folder")
	_ = os.MkdirAll(goneMem, 0o700)
	cfgMissing, stateMissing := registerTestLoopForRepo(t, root, regDir, "loop-missing", repoMissing)
	saveMem(stateMissing, goneMem)
	_ = os.RemoveAll(goneMem)

	// 6. Unused loop: neither memory-dir nor Cortex project -> nil.
	repoUnused := filepath.Join(root, "work", "app-unused")
	_ = os.MkdirAll(repoUnused, 0o700)
	cfgUnused, _ := registerTestLoopForRepo(t, root, regDir, "loop-unused", repoUnused)

	// Direct unit check on dockCortexOf for all 6 cases.
	loadCfg := func(p string) *config.Config {
		t.Helper()
		c, err := config.Load(p)
		if err != nil {
			t.Fatalf("config.Load(%s): %v", p, err)
		}
		return c
	}

	vLinked := dockCortexOf(loadCfg(cfgLinked), accDir)
	if vLinked == nil || vLinked.State != "linked" || vLinked.Slug != "app-linked" || vLinked.LinkedCount != 2 || vLinked.DriftedCount != 0 || vLinked.TargetCount != 2 || vLinked.ChangedAt.IsZero() {
		t.Fatalf("unexpected linked view: %+v", vLinked)
	}
	vDrifted := dockCortexOf(loadCfg(cfgDrifted), accDir)
	if vDrifted == nil || vDrifted.State != "drifted" || vDrifted.Slug != "app-drifted" || vDrifted.LinkedCount != 1 || vDrifted.DriftedCount != 1 || vDrifted.TargetCount != 2 {
		t.Fatalf("unexpected drifted view: %+v", vDrifted)
	}
	vBound := dockCortexOf(loadCfg(cfgBound), accDir)
	if vBound == nil || vBound.State != "bound" || vBound.Slug != "" || vBound.ChangedAt.IsZero() {
		t.Fatalf("unexpected bound view: %+v", vBound)
	}
	vUnlinked := dockCortexOf(loadCfg(cfgUnlinked), accDir)
	if vUnlinked == nil || vUnlinked.State != "unlinked" || vUnlinked.Slug != "app-unlinked" {
		t.Fatalf("unexpected unlinked view: %+v", vUnlinked)
	}
	vMissing := dockCortexOf(loadCfg(cfgMissing), accDir)
	if vMissing == nil || vMissing.State != "missing" {
		t.Fatalf("unexpected missing view: %+v", vMissing)
	}
	if vUnused := dockCortexOf(loadCfg(cfgUnused), accDir); vUnused != nil {
		t.Fatalf("expected nil for unused loop, got %+v", vUnused)
	}

	// End-to-end dockReader JSON check: verify all 6 loops serialize with expected
	// cortex states and ZERO host paths or file prose anywhere in the JSON payload.
	reader := &dockReader{
		ctx:           context.Background(),
		directory:     regDir,
		accountsDir:   accDir,
		refresh:       dockDefaultRefresh,
		staleAfter:    defaultStaleAfter,
		query:         func(context.Context, string, string, bool) daemonStatus { return daemonStatus{} },
		routerOffline: true,
	}
	raw, err := reader.json(false)
	if err != nil {
		t.Fatalf("dockReader.json: %v", err)
	}
	rawStr := string(raw)
	for _, secret := range []string{root, cfgHome, canonLinked, canonDrifted, plainMem, defaultClaude, acctExtra, "SECRET_CORTEX_PROSE", "DRIFT_PROSE"} {
		if strings.Contains(rawStr, secret) {
			t.Fatalf("dock JSON leaked %q", secret)
		}
	}
	var parsed struct {
		Loops []struct {
			Name   string          `json:"name"`
			Cortex *dockCortexView `json:"cortex"`
		} `json:"loops"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("unmarshal dock JSON: %v", err)
	}
	byName := map[string]*dockCortexView{}
	for _, l := range parsed.Loops {
		byName[l.Name] = l.Cortex
	}
	if byName["loop-linked"] == nil || byName["loop-linked"].State != "linked" ||
		byName["loop-drifted"] == nil || byName["loop-drifted"].State != "drifted" ||
		byName["loop-bound"] == nil || byName["loop-bound"].State != "bound" ||
		byName["loop-unlinked"] == nil || byName["loop-unlinked"].State != "unlinked" ||
		byName["loop-missing"] == nil || byName["loop-missing"].State != "missing" ||
		byName["loop-unused"] != nil {
		t.Fatalf("unexpected dock JSON cortex map: %+v", byName)
	}
}
