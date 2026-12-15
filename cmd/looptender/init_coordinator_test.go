package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/nativelane"
)

var permissionSkipping = []string{"bypassPermissions", "dangerously", "danger-full-access", "--yolo", "--full-auto", "--approve-for-me", "dontAsk"}

func coordinatorArgs(f setupFixture, agent string, extra ...string) []string {
	args := []string{"--non-interactive", "--name", "example-loop", "--agent", agent, "--role", "coordinator", "--project", f.project, "--directory", f.destination, "--task", "Coordinate the fictional example task."}
	return append(args, extra...)
}

func runSetupWith(t *testing.T, args []string, lookPath func(string) (string, error)) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := setupLoop(env{context.Background(), &out, &errOut}, args, strings.NewReader(""), lookPath)
	return code, out.String(), errOut.String()
}

func writeProjectFile(t *testing.T, f setupFixture, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.project, name), []byte("example\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func checkNoPermissionSkipping(t *testing.T, raw string) {
	t.Helper()
	for _, s := range permissionSkipping {
		if strings.Contains(raw, s) {
			t.Fatalf("the profile carries %q:\n%s", s, raw)
		}
	}
}

func extraArgValue(args []string, flag string) []string {
	var values []string
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag {
			values = append(values, args[i+1])
		}
	}
	return values
}

func TestInitCoordinatorProfileClaude(t *testing.T) {
	f := newSetupFixture(t)
	writeProjectFile(t, f, "go.mod")
	notes := filepath.Join(f.root, "example-notes")
	if err := os.Mkdir(notes, 0o700); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := f.run(t, coordinatorArgs(f, "claude", "--model", "example-model", "--effort", "high", "--memory-dir", notes), "")
	if code != 0 {
		t.Fatalf("%d: %s", code, errOut)
	}
	cfgPath := filepath.Join(f.destination, config.FileName)
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	c := cfg.Loop.Claude
	bin := filepath.Join(f.root, "not-executable")
	briefs := filepath.Join(f.destination, "briefs")
	if c.PermissionMode != "acceptEdits" || c.Effort != "high" || c.Model != "example-model" || c.Workdir != f.project {
		t.Fatalf("claude %+v", c)
	}
	allowed := extraArgValue(c.ExtraArgs, "--allowedTools")
	if len(allowed) != 1 {
		t.Fatalf("allowed tools %v", c.ExtraArgs)
	}
	rules := strings.Split(allowed[0], ",")
	looptender, _ := filepath.Abs(keepgoingExecutable())
	lanes := "//" + strings.TrimPrefix(filepath.ToSlash(filepath.Join(cfg.Loop.StateDir, "native-lanes")), "/")
	for _, want := range []string{"Bash(git:*)", "Bash(" + filepath.Join(bin, "git") + ":*)", "Bash(gh:*)", "Bash(" + filepath.Join(bin, "gh") + ":*)",
		"Bash(looptender:*)", "Bash(" + looptender + ":*)", "Bash(go:*)", "Bash(" + filepath.Join(bin, "go") + ":*)", "Bash(gofmt:*)",
		"Edit(" + lanes + "/*/out/handoff.json)", "Edit(" + lanes + "/*/out/report.md)"} {
		if !slices.Contains(rules, want) {
			t.Fatalf("missing %s in %v", want, rules)
		}
	}
	if slices.Contains(rules, "Bash(node:*)") || slices.Contains(rules, "Bash(cargo:*)") {
		t.Fatalf("a toolchain without its root file was allowed: %v", rules)
	}
	if got := extraArgValue(c.ExtraArgs, "--add-dir"); !slices.Equal(got, []string{notes, briefs}) {
		t.Fatalf("add-dir %v", got)
	}
	path := filepath.SplitList(c.Env["PATH"])
	if !slices.Contains(path, bin) || !slices.Contains(path, filepath.Dir(looptender)) {
		t.Fatalf("PATH %v", path)
	}
	if !cfg.Loop.LanesOwnFoldersOnly {
		t.Fatal("the coordinator profile did not opt its lanes out of the route's folders")
	}
	lane, err := nativelane.LaneAgentWith(cfg.Loop.Agent, filepath.Join(cfg.Loop.StateDir, "native-lanes", "docs", "worktree"), filepath.Join(cfg.Loop.StateDir, "native-lanes", "docs", "out", "handoff.json"), "docs", cfg.Loop.LanesOwnFoldersOnly)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(lane.Claude.ExtraArgs, "--add-dir") || slices.Contains(lane.Claude.ExtraArgs, notes) || slices.Contains(lane.Claude.ExtraArgs, briefs) {
		t.Fatalf("the lane inherited the coordinator's folders: %v", lane.Claude.ExtraArgs)
	}
	laneRules := strings.Join(extraArgValue(lane.Claude.ExtraArgs, "--allowedTools"), ",")
	if !strings.Contains(laneRules, "Edit("+lanes+"/docs/out/handoff.json)") || !strings.Contains(laneRules, "Edit("+lanes+"/docs/out/report.md)") || strings.Contains(laneRules, lanes+"/*") {
		t.Fatalf("lane allowed tools %v", laneRules)
	}
	if info, err := os.Lstat(briefs); err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Fatalf("briefs folder: %v %v", info, err)
	}
	if cfg.Loop.Progress.IdleSpacing == nil {
		t.Fatal("idle spacing was dropped")
	}
	raw, _ := os.ReadFile(cfgPath)
	checkNoPermissionSkipping(t, string(raw))
	for _, want := range []string{"Role: coordinator", "Permission mode: acceptEdits", "No other command is allowed by the profile", "Toolchains: go (from files in the project root", "Also writable: " + notes + ", " + briefs, "Created the coordinator's briefs folder"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestInitCoordinatorProfileCodex(t *testing.T) {
	f := newSetupFixture(t)
	notes := filepath.Join(f.root, "example-notes")
	if err := os.Mkdir(notes, 0o700); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := f.run(t, coordinatorArgs(f, "codex", "--effort", "medium", "--toolchain", "node", "--memory-dir", notes), "")
	if code != 0 {
		t.Fatalf("%d: %s", code, errOut)
	}
	cfgPath := filepath.Join(f.destination, config.FileName)
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	c := cfg.Loop.Codex
	briefs := filepath.Join(f.destination, "briefs")
	if c.Sandbox != "workspace-write" || !c.NetworkAccess || !slices.Equal(c.WritableRoots, []string{notes, briefs}) || c.Workdir != f.project {
		t.Fatalf("codex %+v", c)
	}
	if !slices.Equal(c.ExtraArgs, []string{"-c", `model_reasoning_effort="medium"`}) {
		t.Fatalf("extra args %v", c.ExtraArgs)
	}
	if !slices.Contains(filepath.SplitList(c.Env["PATH"]), filepath.Join(f.root, "not-executable")) {
		t.Fatalf("PATH %q", c.Env["PATH"])
	}
	raw, _ := os.ReadFile(cfgPath)
	checkNoPermissionSkipping(t, string(raw))
	if strings.Contains(string(raw), "allowedTools") || strings.Contains(string(raw), "permission_mode") {
		t.Fatalf("a Claude setting on a Codex route:\n%s", raw)
	}
	for _, want := range []string{"Sandbox: workspace-write, network on", "Toolchains: node (chosen with --toolchain)", "Command: npx at ", "Codex has no command list: its sandbox governs what runs."} {
		if !strings.Contains(out, want) {
			t.Fatalf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "No other command is allowed") || strings.Contains(out, "Allowed commands:") {
		t.Fatalf("a command list is claimed for Codex:\n%s", out)
	}
}

func TestInitCoordinatorToolchains(t *testing.T) {
	missing := func(names ...string) func(string) (string, error) {
		return func(name string) (string, error) {
			if slices.Contains(names, name) {
				return "", errors.New("not found")
			}
			return filepath.Join("/example/bin", name), nil
		}
	}
	for _, c := range []struct {
		name   string
		files  []string
		flags  []string
		look   func(string) (string, error)
		want   []string
		source string
		fail   string
	}{
		{name: "nothing in the root", want: []string{}, source: toolchainsFromProject},
		{name: "every root file", files: []string{"go.mod", "package.json", "Cargo.toml", "pyproject.toml"}, want: []string{"go", "node", "cargo", "python"}, source: toolchainsFromProject},
		{name: "python without uv", files: []string{"pyproject.toml"}, look: missing("uv"), want: []string{"python"}, source: toolchainsFromProject},
		{name: "a root file whose tool is missing is left out", files: []string{"Cargo.toml", "go.mod"}, look: missing("cargo"), want: []string{"go"}, source: toolchainsFromProject},
		{name: "the flag replaces the root files", files: []string{"go.mod"}, flags: []string{"--toolchain", "node,python", "--toolchain", "node"}, want: []string{"node", "python"}, source: toolchainsFromFlag},
		{name: "none", files: []string{"go.mod"}, flags: []string{"--toolchain", "none"}, want: []string{}, source: toolchainsFromFlag},
		{name: "unknown", flags: []string{"--toolchain", "ruby"}, fail: `--toolchain "ruby" is not one of`},
		{name: "none with another", flags: []string{"--toolchain", "none,go"}, fail: "--toolchain none cannot be combined"},
		{name: "a named tool is missing", flags: []string{"--toolchain", "cargo"}, look: missing("cargo"), fail: "--toolchain cargo: cargo not found on PATH"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newSetupFixture(t)
			for _, name := range c.files {
				writeProjectFile(t, f, name)
			}
			look := c.look
			if look == nil {
				look = missing()
			}
			args := append(coordinatorArgs(f, "claude", c.flags...), "--dry-run", "--json")
			code, out, errOut := runSetupWith(t, args, look)
			if c.fail != "" {
				if code == 0 || !strings.Contains(errOut, c.fail) {
					t.Fatalf("%d: %s", code, errOut)
				}
				return
			}
			if code != 0 {
				t.Fatalf("%d: %s", code, errOut)
			}
			var r initReport
			if err := json.Unmarshal([]byte(out), &r); err != nil {
				t.Fatal(err)
			}
			p := r.CoordinatorProfile
			if p == nil || !slices.Equal(p.Toolchains, c.want) || p.ToolchainSource != c.source {
				t.Fatalf("profile %+v", p)
			}
			names := map[string]bool{}
			for _, cmd := range p.Commands {
				names[cmd.Name] = true
			}
			if c.name == "python without uv" && (names["uv"] || !names["python3"]) {
				t.Fatalf("commands %v", p.Commands)
			}
			if c.name == "a root file whose tool is missing is left out" && (len(p.Notes) != 1 || !strings.Contains(p.Notes[0], "cargo was chosen from Cargo.toml")) {
				t.Fatalf("notes %v", p.Notes)
			}
		})
	}
}

func TestInitCoordinatorRefusesOtherAdapters(t *testing.T) {
	for _, c := range []struct {
		name string
		args []string
		want string
	}{
		{"bb", []string{"--agent", "bb", "--thread", "thr_example123", "--provider", "claude-code"}, "--role coordinator needs a headless --agent claude or codex; bb is not supported"},
		{"cursor", []string{"--agent", "cursor"}, "cursor is not supported"},
		{"antigravity", []string{"--agent", "antigravity"}, "antigravity is not supported"},
		{"sessionpipe", []string{"--agent", "sessionpipe", "--session", "claude-code:example"}, "sessionpipe is not supported"},
		{"process", []string{"--agent", "process"}, "process is not supported"},
		{"custom", []string{"--agent", "custom"}, "custom is not supported"},
		{"a fallback", []string{"--agent", "claude", "--fallback", "codex"}, "--role coordinator and --fallback exclude each other"},
		{"an unknown role", []string{"--agent", "claude", "--role", "lead"}, "--role is task or coordinator"},
		{"a codex effort on claude", []string{"--agent", "claude", "--effort", "minimal"}, `--effort "minimal" is not a claude effort`},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newSetupFixture(t)
			args := append([]string{"--non-interactive", "--name", "example-loop", "--role", "coordinator", "--project", f.project, "--directory", f.destination, "--task", "Coordinate the fictional example task."}, c.args...)
			code, _, errOut := f.run(t, args, "")
			if code == 0 || !strings.Contains(errOut, c.want) {
				t.Fatalf("%d: %s", code, errOut)
			}
			if _, err := os.Lstat(f.destination); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("something was written: %v", err)
			}
		})
	}
	f := newSetupFixture(t)
	for _, flagArgs := range [][]string{{"--toolchain", "go"}, {"--effort", "high"}} {
		code, _, errOut := f.run(t, append(f.args(), flagArgs...), "")
		if code == 0 || !strings.Contains(errOut, "apply only with --role coordinator") {
			t.Fatalf("%v: %d %s", flagArgs, code, errOut)
		}
	}
}

func TestInitCoordinatorDryRunAndJSONShowTheProfile(t *testing.T) {
	f := newSetupFixture(t)
	code, out, errOut := f.run(t, coordinatorArgs(f, "claude", "--dry-run"), "")
	if code != 0 {
		t.Fatalf("%d: %s", code, errOut)
	}
	for _, want := range []string{"Role: coordinator", "Allowed commands: Bash(looptender:*)", "Lane handoff: Edit(//", "Dry run: no files written."} {
		if !strings.Contains(out, want) {
			t.Fatalf("output lacks %q:\n%s", want, out)
		}
	}
	if _, err := os.Lstat(f.destination); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("dry run wrote files")
	}
	for _, c := range []struct {
		name    string
		args    []string
		role    string
		profile bool
	}{
		{"coordinator", coordinatorArgs(f, "codex", "--dry-run", "--json"), "coordinator", true},
		{"default", append(f.args(), "--dry-run", "--json"), "task", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			code, out, errOut := f.run(t, c.args, "")
			if code != 0 {
				t.Fatalf("%d: %s", code, errOut)
			}
			var r initReport
			if err := json.Unmarshal([]byte(out), &r); err != nil {
				t.Fatal(err)
			}
			if r.SchemaVersion != 1 || r.Role != c.role || (r.CoordinatorProfile != nil) != c.profile {
				t.Fatalf("report role %q profile %+v", r.Role, r.CoordinatorProfile)
			}
			if c.profile && (r.CoordinatorProfile.Sandbox != "workspace-write" || !r.CoordinatorProfile.NetworkAccess || len(r.CoordinatorProfile.WritableDirs) != 1) {
				t.Fatalf("profile %+v", r.CoordinatorProfile)
			}
			checkNoPermissionSkipping(t, out)
		})
	}
}

func TestInitCoordinatorRefusesRulePathsWithSpecialCharacters(t *testing.T) {
	for _, c := range []struct {
		name string
		args func(f setupFixture) []string
		look func(f setupFixture) func(string) (string, error)
		want string
	}{
		{name: "a memory directory with a glob", args: func(f setupFixture) []string {
			d := filepath.Join(f.root, "notes[1]")
			if err := os.Mkdir(d, 0o700); err != nil {
				t.Fatal(err)
			}
			return []string{"--memory-dir", d}
		}, want: "the writable folder at "},
		{name: "a tool path with a star", look: func(f setupFixture) func(string) (string, error) {
			return func(name string) (string, error) { return filepath.Join(f.root, "b*n", name), nil }
		}, want: "git at "},
		{name: "a setup directory with a question mark", args: func(f setupFixture) []string {
			return []string{"--directory", filepath.Join(f.root, "private", "loop?")}
		}, want: "the state folder at "},
		{name: "a setup directory with braces", args: func(f setupFixture) []string {
			return []string{"--directory", filepath.Join(f.root, "private", "{loop}")}
		}, want: "the state folder at "},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newSetupFixture(t)
			var extra []string
			if c.args != nil {
				extra = c.args(f)
			}
			look := f.lookPath
			if c.look != nil {
				look = c.look(f)
			}
			code, out, errOut := runSetupWith(t, append(coordinatorArgs(f, "claude"), extra...), look)
			if code == 0 || !strings.Contains(errOut, "which a Claude Code allow rule cannot name literally") || !strings.Contains(errOut, c.want) || !strings.Contains(errOut, "nothing was written") {
				t.Fatalf("%d: %s%s", code, out, errOut)
			}
			for _, d := range []string{f.destination, filepath.Join(f.root, "private", "loop?"), filepath.Join(f.root, "private", "{loop}")} {
				if _, err := os.Lstat(d); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("%s was written", d)
				}
			}
		})
	}
}

func TestInitCoordinatorBriefsFailClosed(t *testing.T) {
	setup := t.TempDir()
	setup, _ = filepath.EvalSymlinks(setup)
	elsewhere := t.TempDir()
	if err := os.Symlink(elsewhere, filepath.Join(setup, coordinatorBriefsDir)); err != nil {
		t.Fatal(err)
	}
	if _, err := createCoordinatorBriefs(setup); err == nil {
		t.Fatal("a planted briefs link was accepted")
	}
	if info, err := os.Lstat(filepath.Join(setup, coordinatorBriefsDir)); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("the planted link was replaced")
	}
	if err := checkCoordinatorBriefs(filepath.Join(setup, coordinatorBriefsDir), setup); err == nil {
		t.Fatal("a briefs link passed the check")
	}
	open := filepath.Join(t.TempDir(), coordinatorBriefsDir)
	if err := os.Mkdir(open, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(open, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := checkCoordinatorBriefs(open, filepath.Dir(open)); err == nil || !strings.Contains(err.Error(), "not 0700") {
		t.Fatalf("a 0755 briefs folder passed: %v", err)
	}
	if err := checkCoordinatorBriefs(open, setup); err == nil {
		t.Fatal("a briefs folder outside the setup directory passed")
	}
	fresh := t.TempDir()
	p, err := createCoordinatorBriefs(fresh)
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(p); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("created briefs: %v %v", info, err)
	}
}

func TestInitCoordinatorRefusesALinkedMemoryDirectory(t *testing.T) {
	f := newSetupFixture(t)
	real := filepath.Join(f.root, "example-notes")
	if err := os.Mkdir(real, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(f.root, "example-notes-link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	code, _, errOut := f.run(t, coordinatorArgs(f, "codex", "--memory-dir", link), "")
	if code == 0 || !strings.Contains(errOut, "symbolic link") {
		t.Fatalf("%d: %s", code, errOut)
	}
	if _, err := os.Lstat(f.destination); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("something was written")
	}
}

func TestCoordinatorProfileChecksTheBoundMemoryDirectoryItself(t *testing.T) {
	f := newSetupFixture(t)
	real := filepath.Join(f.root, "example-notes")
	if err := os.Mkdir(real, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(f.root, "example-notes-link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Parse([]byte("version: 1\nloop:\n  name: example-loop\n  state_dir: " + filepath.Join(f.destination, "state") + "\n  adapter: claude\n  prompt: Coordinate the fictional example task.\n  claude:\n    workdir: " + f.project + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{link, real} {
		o := &initOptions{role: initRoleCoordinator, agent: "claude", project: f.project, directory: f.destination, configLoop: map[string]any{}, memoryDir: &initMemoryDirPlan{Path: path}}
		_, err := applyInitCoordinatorProfile(o, map[string][]byte{}, cfg, f.lookPath)
		if path == link && (err == nil || !strings.Contains(err.Error(), "symbolic link")) {
			t.Fatalf("a linked memory directory: %v", err)
		}
		if path == real && err != nil && strings.Contains(err.Error(), "memory directory") {
			t.Fatalf("a real memory directory: %v", err)
		}
	}
}

func TestCoordinatorRealDirectory(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "example-notes")
	file := filepath.Join(root, "example-file")
	link := filepath.Join(root, "example-link")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	if err := realDirectory(dir); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{file, link, filepath.Join(root, "missing")} {
		if realDirectory(p) == nil {
			t.Fatalf("%s passed as a real directory", p)
		}
	}
}

func TestInitCoordinatorIsAPersonsStep(t *testing.T) {
	if reflect.ValueOf(productionCoordinatorProfileByPerson).Pointer() != reflect.ValueOf(coordinatorProfilePersonCheck).Pointer() {
		t.Fatal("production does not use coordinatorProfilePersonCheck")
	}
	for _, marker := range []string{"BB_THREAD_ID", "LOOPTENDER_SUPERVISED_LOOP", "KEEPGOING_SUPERVISED_LOOP"} {
		t.Run(marker, func(t *testing.T) {
			f := newSetupFixture(t)
			t.Setenv(marker, "thr_example")
			for _, extra := range [][]string{nil, {"--dry-run", "--json"}} {
				code, out, errOut := f.run(t, append(coordinatorArgs(f, "claude"), extra...), "")
				if code == 0 || !strings.Contains(errOut, "--role coordinator is a person's step") || strings.Contains(out, "coordinatorProfile") {
					t.Fatalf("%d: %s%s", code, out, errOut)
				}
			}
			if _, err := os.Lstat(f.destination); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("something was written")
			}
			if code, _, errOut := f.run(t, f.args(), ""); code != 0 {
				t.Fatalf("a task loop was refused too: %s", errOut)
			}
		})
	}
}
