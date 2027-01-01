//go:build unix

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/codexreach"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/supervise"
	"github.com/looptender/looptender/internal/testexec"
)

func TestLaneRoutesCountAmongTheLoopsAgents(t *testing.T) {
	for name, requested := range map[string]bool{"lanes spawn": false, "supervisor request": true} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(claudeCodeSessionVar, "")
			t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
			f := newFixture(t)
			fake, work := filepath.Join(f.dir, "fake"), filepath.Join(f.dir, "work")
			repo := filepath.Join(work, "repo")
			for _, dir := range []string{fake, work} {
				if err := os.Mkdir(dir, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			codex := filepath.Join(f.dir, "bin", "codex-lanes")
			testexec.Script(t, codex, fmt.Sprintf(fakeLaneCodex, fake))
			gitInit(t, repo)
			events := filepath.Join(f.dir, "events.jsonl")
			write(t, events, observedEvent("session.started", 1, time.Now().Add(-2*time.Minute), nil)+
				observedEvent("turn.started", 2, time.Now().Add(-time.Minute), nil), 0o600)
			path := filepath.Join(f.dir, "observed.yaml")
			write(t, path, fmt.Sprintf("version: 1\nloop:\n  name: example-observed\n  state_dir: observed-state\n  adapter: sessionpipe\n  sessionpipe: {session: %q, events_file: %s}\n  progress: {repositories: [%s]}\n  lane_routes:\n    - id: lane-codex\n      adapter: codex\n      codex: {workdir: %s, writable_roots: [%s], cli: %s, model: example-model, sandbox: workspace-write}\n",
				"claude-code:"+observedOwnSession, events, repo, work, work, codex), 0o600)
			stateDir, brief := filepath.Join(f.dir, "observed-state"), filepath.Join(f.dir, "brief.md")
			write(t, brief, "Fictional brief: update the example docs page.\n", 0o600)
			prevPerson, prevAdmit, prevLoad := lanesEnableByPerson, lanesAdmitted, supervise.LaneStartAdmitted
			t.Cleanup(func() {
				lanesEnableByPerson, lanesAdmitted, supervise.LaneStartAdmitted = prevPerson, prevAdmit, prevLoad
			})
			lanesAdmitted = func() (bool, string) { return true, "admitted" }
			supervise.LaneStartAdmitted = func() bool { return true }
			lanesEnableByPerson = func() bool { return true }
			cli := func(args ...string) (int, string) {
				var out bytes.Buffer
				code := run(context.Background(), args, &out, &out)
				return code, out.String()
			}
			for _, args := range [][]string{{"lanes", "enable", "-c", path, "--max-active", "1", "--max-per-day", "4", "--yes"}, {"enable", "-c", path}} {
				if code, out := cli(args...); code != exitOK {
					t.Fatalf("%v: %d %s", args, code, out)
				}
			}
			if requested {
				t.Setenv(claudeCodeSessionVar, observedOwnSession)
			}
			spawn := func(id string) (bool, string) {
				_, out := cli("lanes", "spawn", "-c", path, "--id", id, "--route", "lane-codex", "--repo", repo, "--base", "main", "--branch", "lt/"+id, "--prompt-file", brief)
				if requested {
					_, ticked := cli("tick", "-c", path)
					out += ticked
				}
				_, err := os.Stat(nativelane.LaneDir(stateDir, id))
				return err == nil, out
			}
			finish := func(id string) {
				waitUntil(t, "the lane's turn to end", func() bool {
					st, err := runner.Dir(nativelane.TurnDir(stateDir, id)).Status()
					return err == nil && st.Phase == runner.Finished
				})
				if code, out := cli("tick", "-c", path); code != exitOK {
					t.Fatalf("tick: %d %s", code, out)
				}
			}
			if started, out := spawn("docs"); !started {
				t.Fatalf("a lane was refused for the lane route's own folders: %s", out)
			}
			finish("docs")
			settings := filepath.Join(nativelane.LaneDir(stateDir, "docs"), "worktree", "project.gitconfig")
			gitT(t, repo, "config", "include.path", settings)
			if started, out := spawn("tests"); started || !strings.Contains(out, "a Git settings file this repository uses") || !strings.Contains(out, settings) {
				t.Fatalf("a settings file in a lane's folder: started %v: %s", started, out)
			}
			cfg := mustLoadObserved(t, path)
			if c := reachChecks(cfg)["sandbox.git_folder"]; c.Status != "warning" || !strings.Contains(c.Message, settings) {
				t.Errorf("doctor %+v", c)
			}
			var review bytes.Buffer
			if lanesWriteGitFolderReview(&review, cfg, false); !strings.Contains(review.String(), settings) {
				t.Errorf("review %q", review.String())
			}
			var exposed *codexreach.Exposure
			if err := gitWorktreeRemove(context.Background(), cleanupReach(cfg, transferInventory{}), repo, filepath.Dir(settings)); !errors.As(err, &exposed) {
				t.Errorf("cleanup: %v", err)
			}
			gitT(t, repo, "config", "--unset", "include.path")
			if err := gitWorktreeRemove(context.Background(), cleanupReach(cfg, transferInventory{}), repo, filepath.Dir(settings)); errors.As(err, &exposed) {
				t.Errorf("cleanup of an ordinary lane: %v", err)
			}
			if started, out := spawn("guide"); !started {
				t.Fatalf("a lane was refused after the setting was removed: %s", out)
			}
			finish("guide")
		})
	}
}

func gitT(t *testing.T, dir string, args ...string) {
	t.Helper()
	if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
}

func mustLoadObserved(t *testing.T, path string) *config.Config {
	t.Helper()
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestLaneRoutesNameTheirFoldersAndPrograms(t *testing.T) {
	root := t.TempDir()
	t.Setenv("TMPDIR", filepath.Join(root, "temporary"))
	shared := codexreach.SharedTemporaryFolder
	codexreach.SharedTemporaryFolder = filepath.Join(root, "shared")
	t.Cleanup(func() { codexreach.SharedTemporaryFolder = shared })
	at := func(name ...string) string { return filepath.Join(append([]string{root}, name...)...) }
	state := at("state")
	cfg := &config.Config{Loop: config.Loop{StateDir: state, Agent: config.Agent{Adapter: config.SessionpipeAdapter, Sessionpipe: &config.Sessionpipe{}}, LaneRoutes: []config.LaneRoute{
		{ID: "lane-codex", Agent: config.Agent{Adapter: "codex", Codex: &config.Codex{CLI: at("programs", "codex"), Workdir: at("codex"), Sandbox: config.CodexWorkspaceWrite, WritableRoots: []string{at("codex-root")}}}},
		{ID: "lane-docs", Agent: config.Agent{Adapter: "claude", Claude: &config.Claude{CLI: at("programs", "claude"), Workdir: at("claude"), ExtraArgs: []string{"--add-dir", at("notes")}}}},
	}}}
	check := func(f serviceFolders, held, free []string) {
		t.Helper()
		for _, dir := range held {
			if f.problem("the folder", dir) == "" {
				t.Errorf("%s was not covered", dir)
			}
		}
		for _, dir := range free {
			if p := f.problem("the folder", dir); p != "" {
				t.Errorf("%s was refused: %s", dir, p)
			}
		}
	}
	unwritten := []string{at("codex"), at("codex-root"), at("claude")}
	folders := agentWritableFolders(cfg)
	check(folders, []string{at("notes"), at("temporary"), at("shared")}, unwritten)
	if folders.project {
		t.Error("a lane route was taken for the loop's project")
	}
	cfg.Loop.LanesOwnFoldersOnly = true
	check(agentWritableFolders(cfg), nil, append(unwritten, at("notes")))
	for key, program := range map[string]string{"codex.cli of lane route lane-codex": at("programs", "codex"), "claude.cli of lane route lane-docs": at("programs", "claude")} {
		if !slices.ContainsFunc(configuredPrograms(cfg), func(p configuredProgram) bool { return p.key == key && p.path == program }) {
			t.Errorf("%s was not listed", key)
		}
	}

	cfg.Loop.LanesOwnFoldersOnly = false
	writable, _ := sandboxedFolders(cfg)
	check(writable, nil, []string{at("temporary"), at("shared")})
	if err := nativelane.Enable(state, 1, 1, "codex"); err != nil {
		t.Fatal(err)
	}
	writable, _ = sandboxedFolders(cfg)
	check(writable, []string{at("temporary"), at("shared"), nativelane.Dir(state)}, append(unwritten, at("notes")))

	if err := nativelane.Enable(state, 1, 1, "claude-code"); err != nil {
		t.Fatal(err)
	}
	if laneRouteFoldersAdvice(cfg) == "" {
		t.Error("the --add-dir of a Claude Code lane route was not named")
	}
}
