//go:build darwin || linux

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
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
)

const (
	sandboxedCodex = "  adapter: codex\n  codex: {workdir: %s, sandbox: workspace-write}\n"
	openCodex      = "  adapter: codex\n  codex: {workdir: %s, sandbox: danger-full-access}\n"
)

type locationFixture struct {
	project, state, inside, outside string
}

func newLocationFixture(t *testing.T) locationFixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "home")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("TMPDIR", filepath.Join(root, "temporary"))
	t.Setenv(registryDirEnv, filepath.Join(home, "registry"))
	f := locationFixture{project: filepath.Join(root, "example-project"), state: filepath.Join(home, "state"), outside: filepath.Join(home, "loop")}
	f.inside = filepath.Join(f.project, "loop")
	for _, dir := range []string{f.inside, f.outside, f.state, os.TempDir()} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	programs := filepath.Join(home, "programs")
	if err := os.MkdirAll(programs, 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(programs, "codex"), "#!/bin/sh\nexit 1\n", 0o700)
	t.Setenv("PATH", programs+":/usr/bin:/bin")
	return f
}

func (f locationFixture) config(t *testing.T, dir, agent, extra string) string {
	t.Helper()
	path := filepath.Join(dir, "looptender.yaml")
	write(t, path, "version: 1\nloop:\n  name: example-loop\n  state_dir: "+f.state+"\n  prompt_file: prompt.md\n"+strings.ReplaceAll(agent, "%s", f.project)+extra, 0o600)
	write(t, filepath.Join(dir, "prompt.md"), "Continue the example task.\n", 0o600)
	return path
}

func mustLoad(t *testing.T, path string) *config.Config {
	t.Helper()
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestConfigurationInAFolderTheSandboxedAgentWrites(t *testing.T) {
	f := newLocationFixture(t)
	fallbacks := "version: 1\ncandidates:\n  - {id: other, provider: claude-code, group: other, adapter: claude, claude: {workdir: " + f.project + "}}\n"
	write(t, filepath.Join(f.inside, "fallbacks.yaml"), fallbacks, 0o600)
	write(t, filepath.Join(f.outside, "fallbacks.yaml"), fallbacks, 0o600)
	link := filepath.Join(f.outside, "linked")
	if err := os.Symlink(f.inside, link); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, dir, agent, extra string
		refused, warned         int
	}{
		{"inside", f.inside, sandboxedCodex, "", 1, 1},
		{"with fallbacks", f.inside, sandboxedCodex, "  fallbacks: fallbacks.yaml\n", 2, 1},
		{"through a link", link, sandboxedCodex, "", 1, 1},
		{"only fallbacks", f.outside, sandboxedCodex, "  fallbacks: " + f.inside + "/fallbacks.yaml\n", 1, 0},
		{"temporary folder", os.TempDir(), sandboxedCodex, "", 1, 1},
		{"sandbox set by an argument", f.inside, "  adapter: codex\n  codex: {workdir: %s, extra_args: [-s, workspace-write]}\n", "", 1, 1},
		{"antigravity", f.inside, "  adapter: antigravity\n  antigravity: {workdir: %s, sandbox: true}\n", "", 1, 1},
		{"outside", f.outside, sandboxedCodex, "  fallbacks: fallbacks.yaml\n", 0, 0},
		{"no sandbox", f.inside, openCodex, "", 0, 0},
		{"read-only", f.inside, "  adapter: codex\n  codex: {workdir: %s, sandbox: read-only}\n", "", 0, 0},
		{"sandbox not set", f.inside, "  adapter: codex\n  codex: {workdir: %s}\n", "", 0, 2},
		{"two different settings", f.inside, "  adapter: codex\n  codex: {workdir: %s, sandbox: workspace-write, extra_args: [-c, sandbox_mode=danger-full-access]}\n", "", 0, 2},
		{"two different arguments", f.inside, "  adapter: codex\n  codex: {workdir: %s, extra_args: [-s, danger-full-access, -c, sandbox_mode=workspace-write]}\n", "", 0, 2},
		{"sandbox bypassed", f.inside, "  adapter: codex\n  codex: {workdir: %s, sandbox: workspace-write, extra_args: [--dangerously-bypass-approvals-and-sandbox]}\n", "", 0, 0},
		{"claude", f.inside, "  adapter: claude\n  claude: {workdir: %s}\n", "", 0, 0},
		{"bb thread", f.inside, "  adapter: bb\n  provider: codex\n  bb: {thread: thr_example}\n  progress: {repositories: [%s]}\n", "", 0, 2},
	} {
		l := locateConfig(mustLoad(t, f.config(t, tc.dir, tc.agent, tc.extra)))
		if len(l.refused) != tc.refused || len(l.warned) != tc.warned || (len(l.commands) > 0) != (tc.refused > 0) {
			t.Errorf("%s: %+v", tc.name, l)
		}
	}
}

func TestConfigurationIsOnlyWarnedAboutWhenNoFolderIsLeft(t *testing.T) {
	f := newLocationFixture(t)
	f.project = os.Getenv("HOME")
	l := locateConfig(mustLoad(t, f.config(t, f.outside, sandboxedCodex, "")))
	if len(l.refused) != 0 || len(l.warned) != 2 || !strings.Contains(l.warned[0], "smaller working folder") {
		t.Fatalf("%+v", l)
	}
}

func TestStartAndDaemonRefuseTheConfigurationAndTheCommandFixesIt(t *testing.T) {
	f := newLocationFixture(t)
	path := f.config(t, f.inside, sandboxedCodex, "  progress: {repositories: [..]}\n")
	real := mustLoad(t, path)
	entry, err := registry.Add(os.Getenv(registryDirEnv), "example-loop", path, f.state)
	if err != nil {
		t.Fatal(err)
	}
	e := func() (env, *bytes.Buffer, *bytes.Buffer) {
		var out, errs bytes.Buffer
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		t.Cleanup(cancel)
		return env{ctx, &out, &errs}, &out, &errs
	}
	for _, background := range []bool{false, true} {
		run, _, errs := e()
		if code := startResolved(run, path, background, false, nil); code != exitFailed || !strings.Contains(errs.String(), "start refused, nothing changed: the configuration") || !strings.Contains(errs.String(), " config move -c ") {
			t.Fatalf("background %v: %d %s", background, code, errs)
		}
	}
	run, _, errs := e()
	if code := daemon(run, real, path, false); code != exitFailed || !strings.Contains(errs.String(), "daemon refused") {
		t.Fatalf("daemon: %d %s", code, errs)
	}
	if r := loadStartRefusal(f.state); r == nil || r.Reason != configLocationReason {
		t.Fatalf("refusal record: %+v", r)
	}
	run, _, _ = e()
	if code := daemonAs(run, real, path, false, false, "service", f.state); code != exitOK || !loadStartRefusal(f.state).ServiceStopped {
		t.Fatalf("service daemon: %d", code)
	}
	var r doctorReport
	doctorConfigLocation(&r, real)
	if len(r.Checks) != 2 || r.Checks[0].ID != configLocationCheck || r.Checks[0].Status != "warning" || !strings.HasPrefix(r.Checks[0].Fix, "Run: ") {
		t.Fatalf("doctor: %+v", r.Checks)
	}

	command := strings.TrimPrefix(r.Checks[0].Fix, "Run: "+initCommandPrefix()+" config move -c '"+path+"' --to '")
	to := strings.TrimSuffix(command, "'")
	if !filepath.IsAbs(to) {
		t.Fatalf("command: %s", r.Checks[0].Fix)
	}
	run, out, errs := e()
	if code := configCommand(run, []string{"move", "-c", path, "--to", to, "--json"}); code != exitOK {
		t.Fatalf("move: %d %s", code, errs)
	}
	var moved configMoveOut
	if err := json.Unmarshal(out.Bytes(), &moved); err != nil || !moved.RegistryUpdated || moved.ServiceInstalled || len(moved.Copied) != 2 {
		t.Fatalf("%v %s", err, out)
	}
	after := mustLoad(t, moved.Config)
	if l := locateConfig(after); len(l.refused)+len(l.warned) != 0 {
		t.Fatalf("still in the agent's folder: %+v", l)
	}
	if after.Loop.Progress.Repositories[0] != f.project || after.Loop.PromptFile != filepath.Join(filepath.Dir(moved.Config), "prompt.md") {
		t.Fatalf("paths changed: %+v", after.Loop)
	}
	reg, err := registry.Load(os.Getenv(registryDirEnv))
	if err != nil || len(reg.Entries) != 1 || reg.Entries[0].ID != entry.ID || reg.Entries[0].ConfigPath != moved.Config {
		t.Fatalf("registry: %v %+v", err, reg)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("the old configuration was removed")
	}
	if err := checkConfigLocation(run, after, "start"); err != nil {
		t.Fatal(err)
	}
}

func moveForTest(t *testing.T, path, to string) (configMoveOut, string) {
	t.Helper()
	var out, errs bytes.Buffer
	if code := configCommand(env{context.Background(), &out, &errs}, []string{"move", "-c", path, "--to", to, "--json"}); code != exitOK {
		t.Fatalf("move: %d %s", code, errs.String())
	}
	var moved configMoveOut
	if err := json.Unmarshal(out.Bytes(), &moved); err != nil {
		t.Fatal(err)
	}
	return moved, out.String()
}

func TestConfigMoveUpdatesAGeneratedPrompt(t *testing.T) {
	for _, tc := range []struct {
		name     string
		apart    bool
		recorded bool
		version  int
		task     string
		named    int
	}{
		{"beside the configuration", false, true, prompt.CurrentPolicyVersion(), "Continue the example task.", 0},
		{"an earlier version", false, false, 1, "Continue the example task.", 0},
		{"in another folder", true, true, prompt.CurrentPolicyVersion(), "Continue the example task.", 0},
		{"a task naming the file", false, true, prompt.CurrentPolicyVersion(), "Read looptender.yaml first.", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLocationFixture(t)
			path := f.config(t, f.inside, sandboxedCodex, "")
			file := filepath.Join(f.inside, "prompt.md")
			if tc.apart {
				file = filepath.Join(f.outside, "prompt.md")
				raw, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				write(t, path, strings.Replace(string(raw), "prompt_file: prompt.md", "prompt_file: "+file, 1), 0o600)
			}
			text := prompt.GeneratedPromptVersion(tc.version, "/example/looptender", commandQuote(path), tc.task)
			write(t, file, text, 0o600)
			if tc.recorded {
				if err := prompt.RecordPolicy(file, []byte(text)); err != nil {
					t.Fatal(err)
				}
			}
			before, err := prompt.DescribePolicy(mustLoad(t, path).Loop)
			if err != nil {
				t.Fatal(err)
			}
			moved, _ := moveForTest(t, path, filepath.Join(filepath.Dir(f.outside), "moved"))
			after := mustLoad(t, moved.Config)
			policy, raw, err := prompt.ReadPolicy(after.Loop)
			if err != nil || policy != before {
				t.Fatalf("policy %+v, was %+v: %v", policy, before, err)
			}
			if want := prompt.GeneratedPromptVersion(tc.version, "/example/looptender", commandQuote(moved.Config), tc.task); string(raw) != want {
				t.Fatalf("prompt: %s", raw)
			}
			if len(moved.NamesPrevious) != tc.named {
				t.Fatalf("named: %v", moved.NamesPrevious)
			}
			if kept, err := os.ReadFile(file); err != nil || string(kept) != text {
				t.Fatalf("the old prompt changed: %v", err)
			}
		})
	}
}

func TestConfigMoveNamesTextThatStillMentionsTheOldFile(t *testing.T) {
	f := newLocationFixture(t)
	path := f.config(t, f.inside, sandboxedCodex, "")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	write(t, path, strings.Replace(string(raw), "sandbox: workspace-write", "sandbox: workspace-write, env: {EXAMPLE_FILE: "+path+"}", 1), 0o600)
	own := "When finished, run looptender complete -c " + path + "\n"
	write(t, filepath.Join(f.inside, "prompt.md"), own, 0o600)
	to := filepath.Join(filepath.Dir(f.outside), "moved")
	var out, errs bytes.Buffer
	if code := configCommand(env{context.Background(), &out, &errs}, []string{"move", "-c", path, "--to", to}); code != exitOK {
		t.Fatalf("%d %s", code, errs.String())
	}
	if strings.Count(out.String(), "Change this by hand: ") != 2 || !strings.Contains(out.String(), "by hand: "+filepath.Join(to, "prompt.md")) {
		t.Fatalf("%s", out.String())
	}
	if kept, err := os.ReadFile(filepath.Join(to, "prompt.md")); err != nil || string(kept) != own {
		t.Fatalf("%v %s", err, kept)
	}
}

func TestConfigMoveWorksWithAnInvalidRegistryEntryOfAnotherLoop(t *testing.T) {
	f := newLocationFixture(t)
	path := f.config(t, f.inside, sandboxedCodex, "")
	dir := os.Getenv(registryDirEnv)
	if _, err := registry.Add(dir, "example-loop", path, f.state); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, registry.FileName)
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	broken := strings.Replace(string(raw), "\"entries\": [", "\"entries\": [{\"id\": \"other\"},", 1)
	if broken == string(raw) {
		t.Fatal("the fixture did not change the registry")
	}
	write(t, file, broken, 0o600)
	moved, _ := moveForTest(t, path, filepath.Join(filepath.Dir(f.outside), "moved"))
	if moved.RegistryUpdated || moved.RegistryProblem == "" {
		t.Fatalf("%+v", moved)
	}
	if l := locateConfig(mustLoad(t, moved.Config)); len(l.refused) != 0 {
		t.Fatalf("%+v", l)
	}
	if kept, err := os.ReadFile(file); err != nil || string(kept) != broken {
		t.Fatalf("the registry changed: %v", err)
	}
}

func TestConfigurationIsStillRefusedWhenTheUsualFoldersAreTaken(t *testing.T) {
	f := newLocationFixture(t)
	cfg := mustLoad(t, f.config(t, f.inside, sandboxedCodex, ""))
	for {
		dir, usable := configMoveFolder("example-loop", serviceFolders{})
		if !usable {
			t.Fatal("no usable folder")
		}
		if dir == "" {
			break
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	l := locateConfig(cfg)
	if len(l.refused) != 1 || !strings.Contains(l.fix(), "--to 'DIR' (replace DIR with") || strings.Contains(strings.Join(l.warned, " "), "smaller working folder") {
		t.Fatalf("%+v", l)
	}
}

func TestAnArmedServiceFailsOnTheConfigurationLocation(t *testing.T) {
	f := newLocationFixture(t)
	cfg := mustLoad(t, f.config(t, f.inside, sandboxedCodex, ""))
	var out, errs bytes.Buffer
	e := env{context.Background(), &out, &errs}
	refusal := checkConfigLocation(e, cfg, modeArmedService)
	if code := configLocationRefused(e, f.state, "example-loop", modeArmedService, refusal); code != exitFailed {
		t.Fatal(code)
	}
	if r := loadStartRefusal(f.state); r == nil || r.ServiceStopped || r.Mode != modeArmedService || r.Reason != configLocationReason {
		t.Fatalf("%+v", r)
	}
}

func TestConfigMoveRefusesWithoutLeavingFiles(t *testing.T) {
	f := newLocationFixture(t)
	path := f.config(t, f.inside, sandboxedCodex, "")
	taken := filepath.Join(f.outside, "taken")
	if err := os.MkdirAll(taken, 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(taken, "prompt.md"), "Another loop's prompt.\n", 0o600)
	for _, to := range []string{filepath.Join(f.project, "elsewhere"), taken} {
		var out, errs bytes.Buffer
		if code := configCommand(env{context.Background(), &out, &errs}, []string{"move", "-c", path, "--to", to}); code != exitFailed || !strings.Contains(errs.String(), "refused, nothing changed") {
			t.Fatalf("%s: %d %s", to, code, errs.String())
		}
		if _, err := os.Stat(filepath.Join(to, "looptender.yaml")); err == nil {
			t.Fatalf("%s: a copy was left", to)
		}
	}
}

func TestTickAndStatusWarnAndTheCheckStillRuns(t *testing.T) {
	f := newLocationFixture(t)
	cfg := mustLoad(t, f.config(t, f.inside, sandboxedCodex, ""))
	if notes := tickOptions(env{ctx: context.Background()}, cfg, false).Notes; len(notes) != 1 || notes[0] != configLocationNote || strings.Contains(notes[0], f.project) {
		t.Fatalf("notes: %v", notes)
	}
	var out, errs bytes.Buffer
	tickOnce(env{context.Background(), &out, &errs}, cfg, awayT0, false, true)
	if saved, err := state.Load(f.state); err != nil || saved.LastCheck == nil {
		t.Fatalf("the check did not run: %v %s %s", err, out.String(), errs.String())
	}
	if runs, err := os.ReadFile(filepath.Join(f.state, "runs.jsonl")); err != nil || !strings.Contains(string(runs), configLocationNote) {
		t.Fatalf("run record: %v %s", err, runs)
	}
	out.Reset()
	status(env{context.Background(), &out, &errs}, cfg, awayT0, false, defaultStaleAfter)
	if !strings.Contains(out.String(), "config:    warning: the configuration") {
		t.Fatalf("status: %s", out.String())
	}
	open := mustLoad(t, f.config(t, f.inside, openCodex, ""))
	if notes := tickOptions(env{ctx: context.Background()}, open, false).Notes; notes != nil {
		t.Fatalf("an agent without a sandbox: %v", notes)
	}
}

func TestServiceInstallRefusesTheConfigurationTheAgentWrites(t *testing.T) {
	f := newServiceFixture(t)
	dir := filepath.Dir(f.f.cfg)
	write(t, f.f.cfg, "version: 1\nloop:\n  name: example-loop\n  state_dir: "+f.cfg.Loop.StateDir+"\n  prompt: Continue.\n  adapter: codex\n  codex: {workdir: "+dir+", sandbox: workspace-write}\n", 0o600)
	t.Setenv("HOME", filepath.Join(string(filepath.Separator), "example-home"))
	t.Setenv("XDG_CONFIG_HOME", "/example-home/.config")
	code, out, errs := f.call(t, "install", "--json")
	var refusal servicePathRefusal
	if err := json.Unmarshal([]byte(out), &refusal); err != nil || code != exitFailed || refusal.Reason != configLocationReason || refusal.Installed || !strings.Contains(errs, " config move -c ") || len(f.manager.calls) != 0 {
		t.Fatalf("%d %v %s %s", code, err, out, errs)
	}
}
