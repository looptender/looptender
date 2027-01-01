package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/testtemp"
	"github.com/looptender/looptender/internal/userdir"
)

func agentReachConfig(t *testing.T, sandbox string) (cfg *config.Config, work, repo string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	testtemp.Elsewhere(t)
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
	if err := refuseAgentWritingState(cfg); err == nil || !strings.Contains(err.Error(), shared) || !strings.Contains(err.Error(), "home folder") || strings.Contains(err.Error(), "XDG_STATE_HOME") == (runtime.GOOS == "darwin" || runtime.GOOS == "windows") {
		t.Fatalf("got %v", err)
	}
	if c := reachChecks(cfg)["sandbox.state_folder"]; c.Status != "warning" || !strings.Contains(c.Message, shared) {
		t.Fatalf("doctor %+v", c)
	}
	cfg.Loop.Agent.Codex.Sandbox = ""
	if err := refuseAgentWritingState(cfg); err != nil {
		t.Fatalf("a sandbox that is not set only warns: %v", err)
	}
	if c := reachChecks(cfg)["sandbox.state_folder"]; c.Status != "warning" || !strings.Contains(c.Message, "does not say whether") {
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
	if err := refuseAgentWritingState(cfg); err == nil || !strings.Contains(err.Error(), cfg.Loop.StateDir) || !strings.Contains(err.Error(), "--directory") {
		t.Fatalf("the loop's own state: %v", err)
	}
	cfg.Loop.Agent.Codex.Sandbox = "read-only"
	if got := reachChecks(cfg); len(got) != 0 {
		t.Fatalf("a read-only sandbox: %+v", got)
	}
}

func TestTheStateDirectoryIsCheckedForEverySandbox(t *testing.T) {
	cfg, _, repo := agentReachConfig(t, "")
	outside := cfg.Loop.StateDir
	inside := filepath.Join(repo, "state")
	temporary := filepath.Join(os.TempDir(), "example-state")
	codex := func(sandbox string) config.Agent {
		return config.Agent{Adapter: "codex", Codex: &config.Codex{Workdir: repo, Sandbox: sandbox}}
	}
	antigravity := func(sandbox bool) config.Agent {
		return config.Agent{Adapter: "antigravity", Antigravity: &config.Antigravity{Workdir: repo, Sandbox: sandbox}}
	}
	bb := config.Agent{Adapter: "bb", Provider: "codex", BB: &config.BB{Thread: "thr_example"}}
	for _, tc := range []struct {
		name    string
		agent   config.Agent
		state   string
		status  string
		refused bool
		fix     string
	}{
		{"workspace-write in the project", codex(config.CodexWorkspaceWrite), inside, "warning", true, "outside the folders"},
		{"workspace-write in a temporary folder", codex(config.CodexWorkspaceWrite), temporary, "warning", true, "outside the temporary folders"},
		{"workspace-write outside", codex(config.CodexWorkspaceWrite), outside, "ok", false, ""},
		{"not set in the project", codex(""), inside, "warning", false, "outside the folders"},
		{"not set in a temporary folder", codex(""), temporary, "warning", false, "outside the temporary folders"},
		{"read-only in the project", codex("read-only"), inside, "", false, ""},
		{"no sandbox in the project", codex("danger-full-access"), inside, "", false, ""},
		{"Antigravity's sandbox in the project", antigravity(true), inside, "warning", true, "outside the folders"},
		{"Antigravity's sandbox outside", antigravity(true), outside, "ok", false, ""},
		{"Antigravity without a sandbox", antigravity(false), inside, "", false, ""},
		{"BB thread in the project", bb, inside, "warning", false, "outside the folders"},
		{"BB thread outside", bb, outside, "", false, ""},
	} {
		cfg.Loop.Agent, cfg.Loop.StateDir = tc.agent, tc.state
		c := reachChecks(cfg)["sandbox.state_folder"]
		if c.Status != tc.status || !strings.Contains(c.Fix, tc.fix) || tc.status == "warning" && (!strings.Contains(c.Message, tc.state) || !strings.Contains(c.Fix, "Set up the loop again")) {
			t.Errorf("%s: doctor %+v", tc.name, c)
		}
		if unsure := strings.Contains(c.Message, "does not say whether"); unsure != (tc.status == "warning" && !tc.refused) {
			t.Errorf("%s: %q", tc.name, c.Message)
		}
		if err := refuseAgentWritingState(cfg); (err != nil) != tc.refused || tc.refused && !strings.Contains(err.Error(), tc.fix) {
			t.Errorf("%s: setup %v", tc.name, err)
		}
	}
}

func TestTheStateDirectoryIsCheckedAgainstEnabledRoutes(t *testing.T) {
	cfg, _, repo := agentReachConfig(t, config.CodexWorkspaceWrite)
	outside, own := cfg.Loop.StateDir, t.TempDir()
	inherited := filepath.Join(os.TempDir(), "example-state")
	route := func(sandbox, temporary string) config.Agent {
		c := &config.Codex{Workdir: repo, Sandbox: sandbox}
		if temporary != "" {
			c.Env = map[string]string{"TMPDIR": temporary, "TMP": temporary, "TEMP": temporary}
		}
		return config.Agent{Adapter: "codex", Codex: c}
	}
	const workspace, unchecked = config.CodexWorkspaceWrite, "A route without a sandbox was not checked"
	for _, tc := range []struct {
		name     string
		first    config.Agent
		fallback config.Agent
		disabled bool
		state    string
		status   string
		partly   bool
	}{
		{"the inherited folder", route(workspace, ""), route("read-only", ""), false, inherited, "warning", false},
		{"an inherited folder no route uses", route(workspace, own), route("read-only", ""), false, inherited, "ok", false},
		{"a route's own folder", route(workspace, own), route("read-only", ""), false, filepath.Join(own, "state"), "warning", false},
		{"a fallback's own folder", route("read-only", ""), route(workspace, own), false, filepath.Join(own, "state"), "warning", false},
		{"a disabled fallback's own folder", route("read-only", ""), route(workspace, own), true, filepath.Join(own, "state"), "", false},
		{"every route sandboxed", route("read-only", ""), route(workspace, own), false, outside, "ok", false},
		{"a first route without a sandbox", route("danger-full-access", ""), route(workspace, own), false, outside, "ok", true},
	} {
		cfg.Loop.Agent, cfg.Loop.StateDir = tc.first, tc.state
		cfg.FallbackSet = &config.Fallbacks{Candidates: []config.Candidate{{ID: "example-fallback", Agent: tc.fallback, Disabled: tc.disabled}}}
		c := reachChecks(cfg)["sandbox.state_folder"]
		if c.Status != tc.status || strings.Contains(c.Message, unchecked) != tc.partly {
			t.Errorf("%s: %+v", tc.name, c)
		}
	}
}

func TestSetupRefusesAStateDirectoryInATemporaryFolder(t *testing.T) {
	old := coordinatorProfileByPerson
	t.Cleanup(func() { coordinatorProfileByPerson = old })
	coordinatorProfileByPerson = func() bool { return true }
	f := newSetupFixture(t)
	f.destination = filepath.Join(os.TempDir(), "example-loop")
	args := append(f.args(), "--agent-permissions", "edit")
	code, _, errOut := f.run(t, args, "")
	if code != exitUsage || !strings.Contains(errOut, "Choose another --directory outside the temporary folders") || strings.Contains(errOut, "loop.state_dir") {
		t.Fatalf("%d: %s", code, errOut)
	}
	if _, err := os.Lstat(f.destination); !os.IsNotExist(err) {
		t.Fatalf("a refused setup left a folder: %v", err)
	}
	f.destination = filepath.Join(f.root, "private", "example-loop")
	if code, _, errOut := f.run(t, append(f.args(), "--agent-permissions", "edit"), ""); code != exitOK {
		t.Fatalf("outside: %d: %s", code, errOut)
	}
}
