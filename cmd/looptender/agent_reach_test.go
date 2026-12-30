package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/userdir"
)

func agentReachConfig(t *testing.T, sandbox string) (cfg *config.Config, work, repo string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "home")
	work, repo = filepath.Join(home, "work"), filepath.Join(home, "work", "example-app")
	if err := os.MkdirAll(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("LOCALAPPDATA", filepath.Join(home, "local"))
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	if out, err := exec.Command("git", "-C", repo, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	cfg = &config.Config{Loop: config.Loop{Name: "example-loop", StateDir: filepath.Join(root, "state"), Agent: config.Agent{Adapter: "codex", Codex: &config.Codex{Workdir: work, Sandbox: sandbox}}}}
	cfg.Loop.Progress.Repositories = []string{repo}
	return cfg, work, repo
}

func reachChecks(cfg *config.Config) map[string]doctorCheck {
	var r doctorReport
	doctorAgentReach(context.Background(), &r, cfg)
	out := map[string]doctorCheck{}
	for _, c := range r.Checks {
		out[c.ID] = c
	}
	return out
}

func TestTheGitFolderAnAgentCanWriteIsNamedWithTheFix(t *testing.T) {
	cfg, work, repo := agentReachConfig(t, config.CodexWorkspaceWrite)
	problems := agentReachProblems(context.Background(), cfg)
	if len(problems) != 1 || problems[0].Kind != agentReachGit || problems[0].Folder != work || problems[0].Path != filepath.Join(repo, ".git") {
		t.Fatalf("problems %+v", problems)
	}
	if c := reachChecks(cfg)["sandbox.git_folder"]; c.Status != "warning" || !strings.Contains(c.Message, repo) || !strings.Contains(c.Fix, "codex.workdir") {
		t.Fatalf("doctor %+v", c)
	}
	if c := reachChecks(cfg)["sandbox.state_folder"]; c.Status != "ok" {
		t.Fatalf("doctor %+v", c)
	}
	var review bytes.Buffer
	lanesWriteGitFolderReview(&review, cfg, false)
	if !strings.Contains(review.String(), "Not started") || !strings.Contains(review.String(), "--lane-git") {
		t.Fatalf("review %q", review.String())
	}
	review.Reset()
	if lanesWriteGitFolderReview(&review, cfg, true); review.Len() != 0 {
		t.Fatalf("review with lane Git %q", review.String())
	}
	cfg.Loop.Agent.Codex.Workdir = repo
	if problems := agentReachProblems(context.Background(), cfg); len(problems) != 0 {
		t.Fatalf("the repository is the working folder: %+v", problems)
	}
	if c := reachChecks(cfg)["sandbox.git_folder"]; c.Status != "ok" {
		t.Fatalf("doctor %+v", c)
	}
	cfg.Loop.Progress.Repositories = []string{filepath.Join(work, "missing")}
	if c := reachChecks(cfg)["sandbox.git_folder"]; c.Status != "unavailable" {
		t.Fatalf("doctor on an unreadable repository %+v", c)
	}
}

func TestAnAgentThatCanWriteTheStateDirectoryIsRefusedAtSetupAndReported(t *testing.T) {
	cfg, _, repo := agentReachConfig(t, config.CodexWorkspaceWrite)
	if err := refuseAgentWritingState(cfg); err != nil {
		t.Fatal(err)
	}
	cfg.Loop.Agent.Codex.WritableRoots = []string{os.Getenv("HOME")}
	shared, err := userdir.State()
	if err != nil {
		t.Fatal(err)
	}
	if err := refuseAgentWritingState(cfg); err == nil || !strings.Contains(err.Error(), shared) || !strings.Contains(err.Error(), "codex.writable_roots") {
		t.Fatalf("got %v", err)
	}
	if c := reachChecks(cfg)["sandbox.state_folder"]; c.Status != "warning" || !strings.Contains(c.Message, shared) {
		t.Fatalf("doctor %+v", c)
	}
	cfg.Loop.Agent.Codex.Sandbox = ""
	if err := refuseAgentWritingState(cfg); err != nil {
		t.Fatalf("a sandbox that is not set only warns: %v", err)
	}
	if c := reachChecks(cfg)["sandbox.state_folder"]; c.Status != "warning" || !strings.Contains(c.Message, "codex.sandbox is not set") {
		t.Fatalf("doctor %+v", c)
	}
	cfg.Loop.Agent.Codex.WritableRoots, cfg.Loop.Agent.Codex.Workdir, cfg.Loop.StateDir = nil, repo, filepath.Join(repo, "state")
	if c := reachChecks(cfg)["sandbox.state_folder"]; c.Status != "warning" || !strings.Contains(c.Message, cfg.Loop.StateDir) || !strings.Contains(c.Fix, "loop.state_dir") {
		t.Fatalf("doctor on the loop's own state %+v", c)
	}
	if err := refuseAgentWritingState(cfg); err != nil {
		t.Fatalf("a sandbox that is not set only warns: %v", err)
	}
	cfg.Loop.Agent.Codex.Sandbox = config.CodexWorkspaceWrite
	if err := refuseAgentWritingState(cfg); err == nil || !strings.Contains(err.Error(), cfg.Loop.StateDir) || !strings.Contains(err.Error(), "loop.state_dir") {
		t.Fatalf("the loop's own state: %v", err)
	}
	cfg.Loop.Agent.Codex.Sandbox = "read-only"
	if got := reachChecks(cfg); len(got) != 0 {
		t.Fatalf("a read-only sandbox: %+v", got)
	}
}
