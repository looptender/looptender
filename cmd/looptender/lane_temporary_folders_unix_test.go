//go:build unix

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/gitexec"
	"github.com/looptender/looptender/internal/gittest"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/testtemp"
)

func TestAnObservedLoopsCodexLanesCountTheirTemporaryFolders(t *testing.T) {
	inherited := testtemp.Elsewhere(t)
	f := gittest.FreshWorktreeWithAContentFilter(t)
	own, programs, state := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "state")
	for _, folder := range []string{inherited, own, programs} {
		if err := os.WriteFile(filepath.Join(folder, "example-filter"), []byte("#!/bin/sh\nexec tr A-Z a-z\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(programs, filepath.Join(own, "out")); err != nil {
		t.Fatal(err)
	}
	loop := func(stateDir string) *config.Config {
		cfg := &config.Config{Loop: config.Loop{Name: "example-observed", StateDir: stateDir,
			Agent: config.Agent{Adapter: config.SessionpipeAdapter, Sessionpipe: &config.Sessionpipe{}},
			LaneRoutes: []config.LaneRoute{{ID: "lane-codex", Agent: config.Agent{Adapter: "codex",
				Codex: &config.Codex{Workdir: programs, Sandbox: config.CodexWorkspaceWrite, Env: map[string]string{"TMPDIR": own}}}}}}}
		cfg.Loop.Progress.Repositories = []string{f.Repo}
		writeStudioLanes(t, stateDir, []nativelane.Lane{{ID: "docs", Loop: "example-observed", Route: "lane-codex", Adapter: "codex", Backend: nativelane.BackendHeadless,
			Repo: f.Repo, Base: "main", Branch: "lt/docs", Worktree: filepath.Join(nativelane.LaneDir(stateDir, "docs"), "worktree"), SpawnedAt: time.Now(), State: nativelane.Settled}})
		return cfg
	}
	for folder, want := range map[string]string{state: "ok", filepath.Join(inherited, "state"): "ok", filepath.Join(own, "state"): "warning"} {
		c := reachChecks(loop(folder))["sandbox.state_folder"]
		if c.Status != want || want == "ok" && !strings.Contains(c.Message, "The observed coordinator was not checked") {
			t.Errorf("state in %s: %+v", folder, c)
		}
	}
	reach := cleanupReach(loop(state), transferInventory{})
	for _, filter := range []string{filepath.Join(own, "example-filter"), filepath.Join(own, "out", "example-filter")} {
		personalSettings(t, "filter.example.clean", filter)
		var refused *gitexec.Refusal
		if err := gitWorktreeRemove(context.Background(), reach, f.Repo, f.Tree); !errors.As(err, &refused) || !strings.Contains(refused.Reason, "is inside") {
			t.Fatalf("%s: %v", filter, err)
		}
	}
	personalSettings(t, "filter.example.clean", filepath.Join(inherited, "example-filter"))
	if err := gitWorktreeRemove(context.Background(), reach, f.Repo, f.Tree); err != nil {
		t.Fatalf("an inherited folder no lane uses: %v", err)
	}
}
