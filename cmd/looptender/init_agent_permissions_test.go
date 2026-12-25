package main

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/prompt"
)

const permissionTask = "Write hello to greeting.txt. Done when the fictional file holds it."

func loadSetup(t *testing.T, f setupFixture) *config.Config {
	t.Helper()
	cfg, err := config.Load(filepath.Join(f.destination, config.FileName))
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func expectedCompletionRules(f setupFixture) []string {
	head := commandQuote(keepgoingExecutable())
	tail := " -c " + commandQuote(filepath.Join(f.destination, config.FileName))
	return []string{
		"Bash(" + head + " complete" + tail + " --note 'Task completed and verified')",
		"Bash(" + head + " await-user" + tail + " --note 'Human input required; see the conversation')",
	}
}

func TestInitGivesPermissionsOnlyAfterAYes(t *testing.T) {
	onTerminal(t, true)
	for _, c := range []struct {
		agent  string
		answer []string
		given  bool
	}{
		{"claude", []string{"yes"}, true},
		{"claude", []string{"Y"}, true},
		{"claude", []string{""}, false},
		{"claude", []string{"no"}, false},
		{"claude", []string{"example-loop", "no"}, false},
		{"codex", []string{"yes"}, true},
		{"codex", []string{""}, false},
	} {
		t.Run(c.agent+"/"+strings.Join(c.answer, ","), func(t *testing.T) {
			f := newSetupFixture(t)
			answers := append([]string{"example-loop", permissionTask, c.agent}, c.answer...)
			code, out, errOut := f.typed(t, f.shortArgs(), append(answers, "example-loop")...)
			if code != exitOK {
				t.Fatalf("%d %s %s", code, out, errOut)
			}
			for _, want := range []string{"cannot stop to ask for permission", "Not given:", f.project, "Give the agent these permissions? (yes/no) [no]: "} {
				if !strings.Contains(out, want) {
					t.Errorf("missing %q:\n%s", want, out)
				}
			}
			a := loadSetup(t, f).Loop.Agent
			if c.agent == "codex" {
				if want := map[bool]string{true: "workspace-write"}[c.given]; a.Codex.Sandbox != want {
					t.Errorf("sandbox %q, want %q", a.Codex.Sandbox, want)
				}
				return
			}
			wantMode, wantArgs := "", []string(nil)
			if c.given {
				wantMode = "acceptEdits"
				if runtime.GOOS != "windows" {
					wantArgs = append([]string{"--allowedTools"}, expectedCompletionRules(f)...)
				}
			}
			if a.Claude.PermissionMode != wantMode || !slices.Equal(a.Claude.ExtraArgs, wantArgs) {
				t.Errorf("mode %q args %q, want %q %q", a.Claude.PermissionMode, a.Claude.ExtraArgs, wantMode, wantArgs)
			}
			if refusal := strings.Contains(out, "the agent cannot change files"); refusal == c.given {
				t.Errorf("given %t, said it will not work %t:\n%s", c.given, refusal, out)
			}
		})
	}
}

func TestInitPermissionFlag(t *testing.T) {
	for _, c := range []struct {
		name, agent, value string
		agentSession       bool
		extra              []string
		code               int
		given              bool
		err                string
	}{
		{name: "not given", agent: "claude"},
		{name: "none", agent: "claude", value: "none"},
		{name: "none from an agent", agent: "claude", value: "none", agentSession: true},
		{name: "edit", agent: "claude", value: "edit", given: true},
		{name: "edit from an agent", agent: "claude", value: "edit", agentSession: true, code: exitUsage, err: "a person's step"},
		{name: "unknown value", agent: "claude", value: "full", code: exitUsage, err: "edit or none"},
		{name: "another agent", agent: "cursor", value: "edit", code: exitUsage, err: "headless --agent claude or codex"},
		{name: "a coordinator", agent: "claude", value: "edit", extra: []string{"--role", "coordinator"}, code: exitUsage, err: "whose profile sets the permissions"},
	} {
		t.Run(c.name, func(t *testing.T) {
			old := coordinatorProfileByPerson
			t.Cleanup(func() { coordinatorProfileByPerson = old })
			coordinatorProfileByPerson = func() bool { return !c.agentSession }
			f := newSetupFixture(t)
			args := append(f.args(), "--agent", c.agent, "--json")
			if c.value != "" {
				args = append(args, "--agent-permissions", c.value)
			}
			code, out, errOut := f.run(t, append(args, c.extra...), "")
			if code != c.code || !strings.Contains(errOut, c.err) {
				t.Fatalf("%d %s", code, errOut)
			}
			if c.code != exitOK {
				wroteNothing(t, f)
				return
			}
			if got := decodeInitReport(t, out).AgentPermissions; (got != nil) != c.given || (got != nil && got.PermissionMode != "acceptEdits") {
				t.Errorf("reported %+v", got)
			}
			if got := loadSetup(t, f).Loop.Claude.PermissionMode != ""; got != c.given {
				t.Errorf("wrote a permission: %t", got)
			}
		})
	}
}

func TestInitDoesNotAskForPermissionsWithoutAPersonsTerminal(t *testing.T) {
	old := coordinatorProfileByPerson
	t.Cleanup(func() { coordinatorProfileByPerson = old })
	coordinatorProfileByPerson = func() bool { return false }
	onTerminal(t, true)
	f := newSetupFixture(t)
	code, out, errOut := f.typed(t, f.shortArgs(), "example-loop", permissionTask, "claude", "example-loop")
	if code != exitOK || strings.Contains(out, "Give the agent these permissions?") {
		t.Fatalf("%d %s %s", code, out, errOut)
	}
	if c := loadSetup(t, f).Loop.Claude; c.PermissionMode != "" || len(c.ExtraArgs) > 0 {
		t.Fatalf("wrote a permission: %+v", c)
	}
}

func TestInitAlwaysGivesAClaudeAgentItsTask(t *testing.T) {
	long := permissionTask + strings.Repeat("\n- A fictional reference line.", initInlineTaskLimit/20)
	for _, c := range []struct {
		name, folder, task string
		args               []string
		inline, rule       bool
	}{
		{name: "short", folder: "example-loop", task: permissionTask, inline: true},
		{name: "at the limit", folder: "example-loop", task: strings.Repeat("x", initInlineTaskLimit), inline: true},
		{name: "long and permitted", folder: "example loop", task: long, args: []string{"--agent-permissions", "edit"}, rule: true},
		{name: "long and not permitted", folder: "example-loop", task: long},
		{name: "long at a path no rule can name", folder: "example (1)", task: long, inline: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			if runtime.GOOS == "windows" && !c.inline {
				t.Skip("on Windows the task is always sent, because the form of a rule for a path is not verified")
			}
			f := newSetupFixture(t)
			f.destination = filepath.Join(f.root, "private", c.folder)
			code, out, errOut := f.run(t, append(append(f.args(), "--agent", "claude", "--with-goal", "--task", c.task), c.args...), "")
			if code != exitOK {
				t.Fatalf("%d %s", code, errOut)
			}
			cfg := loadSetup(t, f)
			m, err := prompt.ComposeWake(cfg.Loop)
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Contains(m.Text, c.task); got != c.inline {
				t.Errorf("task sent with the turn: %t, want %t", got, c.inline)
			}
			taskFile := filepath.Join(f.destination, "task.md")
			if got := slices.Contains(cfg.Loop.Claude.ExtraArgs, "Read(/"+taskFile+")"); got != c.rule {
				t.Errorf("read rule %t, want %t: %q", got, c.rule, cfg.Loop.Claude.ExtraArgs)
			}
			if got := strings.Contains(out, "Claude Code refuses that without a rule"); got != (!c.inline && !c.rule) {
				t.Errorf("said the task cannot be read: %t\n%s", got, out)
			}
			d := &doctorFixture{root: f.root, config: filepath.Join(f.destination, config.FileName)}
			_, r, _ := d.run(t, nil, "--offline")
			status := ""
			for _, check := range r.Checks {
				if check.ID == "agent.primary.task_access" {
					status = check.Status
				}
			}
			want := map[bool]string{true: "ok", false: "warning"}[c.inline]
			if c.rule {
				want = ""
			}
			if status != want {
				t.Errorf("doctor's task check %q, want %q", status, want)
			}
		})
	}
}

func TestDoctorFollowsAChangedTask(t *testing.T) {
	f := newSetupFixture(t)
	if code, _, errOut := f.run(t, append(f.args(), "--agent", "claude", "--with-goal"), ""); code != exitOK {
		t.Fatal(errOut)
	}
	taskFile := filepath.Join(f.destination, "task.md")
	d := &doctorFixture{root: f.root, config: filepath.Join(f.destination, config.FileName)}
	if err := os.WriteFile(taskFile, []byte("A changed fictional task."), 0o600); err != nil {
		t.Fatal(err)
	}
	_, r, _ := d.run(t, nil, "--offline")
	if got := doctorCheckByID(t, r, "agent.primary.task_access"); got.Status != "warning" || !strings.Contains(got.Message, "differ") {
		t.Errorf("an edited task file: %+v", got)
	}
	cfg := loadSetup(t, f)
	g, err := control.LoadGoal(cfg.Loop.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := control.WriteGoal(cfg.Loop.StateDir, cfg.Loop.Name, "", g.Revisions[0].Spec, g.ID, 1); err != nil {
		t.Fatal(err)
	}
	_, r, _ = d.run(t, nil, "--offline")
	if got := doctorCheckByID(t, r, "agent.primary.task_access"); got.Status != "warning" || !strings.Contains(got.Message, "outside the project") {
		t.Errorf("a revised goal: %+v", got)
	}
}

func TestDoctorAcceptsWhatInitWrites(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the rule form for a Windows path is reported as unchecked")
	}
	f := newSetupFixture(t)
	f.destination = filepath.Join(f.root, "private", "example loop")
	if code, _, errOut := f.run(t, append(f.args(), "--agent", "claude", "--with-goal", "--agent-permissions", "edit"), ""); code != exitOK {
		t.Fatal(errOut)
	}
	d := &doctorFixture{root: f.root, config: filepath.Join(f.destination, config.FileName)}
	_, r, _ := d.run(t, nil, "--offline")
	for _, id := range []string{"permission", "allow_list", "task_access"} {
		if got := doctorCheckByID(t, r, "agent.primary."+id); got.Status != "ok" {
			t.Errorf("%+v", got)
		}
	}
	if !onlyAllowsTools(loadSetup(t, f).Loop.Claude.ExtraArgs) {
		t.Error("the login check would be skipped")
	}
}

func TestOnlyAllowsTools(t *testing.T) {
	for _, c := range []struct {
		args []string
		want bool
	}{
		{nil, false},
		{[]string{"--allowedTools", "Edit", "Bash(git status)"}, true},
		{[]string{"--allowed-tools", "Edit"}, true},
		{[]string{"--allowedTools", "Edit", "--settings", "/opt/example/settings.json"}, false},
		{[]string{"--settings", "/opt/example/settings.json"}, false},
	} {
		if got := onlyAllowsTools(c.args); got != c.want {
			t.Errorf("%q: %t", c.args, got)
		}
	}
}
