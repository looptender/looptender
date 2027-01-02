package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/supervise"
	"github.com/looptender/looptender/internal/userdir"
)

type goalFixture struct {
	setupFixture
	goal, name, dir, cfgPath string
	starts                   *int
}

const goalFixtureText = "Add a fictional greeting page.\n\nDone when the page says hello and the example tests pass.\n"

func newGoalFixture(t *testing.T, name string) goalFixture {
	t.Helper()
	f := goalFixture{setupFixture: newSetupFixture(t), name: name, starts: new(int)}
	f.goal = filepath.Join(f.project, "plan.txt")
	if err := os.WriteFile(f.goal, []byte(goalFixtureText), 0o600); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(f.root, "home")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	dir, err := userdir.Config("loops", name)
	if err != nil {
		t.Fatal(err)
	}
	f.dir, f.cfgPath = dir, filepath.Join(dir, config.FileName)
	oldTerminal, oldPerson, oldDetached, oldFirst := initInputIsTerminal, coordinatorProfileByPerson, startDetached, startFirstSessionByPerson
	t.Cleanup(func() {
		initInputIsTerminal, coordinatorProfileByPerson, startDetached, startFirstSessionByPerson = oldTerminal, oldPerson, oldDetached, oldFirst
	})
	initInputIsTerminal = func(io.Reader) bool { return true }
	coordinatorProfileByPerson = func() bool { return true }
	startFirstSessionByPerson = func() bool { return true }
	starts := f.starts
	startDetached = func(env, string, string, bool) int { *starts++; return exitOK }
	return f
}

func (f goalFixture) start(t *testing.T, o startGoalOptions, typed string) (int, string, string) {
	t.Helper()
	if o.goal == "" {
		o.goal = f.goal
	}
	if o.name == "" {
		o.name = f.name
	}
	var out, errOut bytes.Buffer
	lines := strings.Split(typed, "\n")
	code := startFromGoal(env{context.Background(), &out, &errOut}, o, &typedLines{lines[:len(lines)-1]}, f.lookPath)
	return code, out.String(), errOut.String()
}

func (f goalFixture) wroteNothing(t *testing.T) {
	t.Helper()
	if _, err := os.Lstat(f.dir); !os.IsNotExist(err) {
		t.Fatalf("setup folder exists: %v", err)
	}
	if *f.starts != 0 {
		t.Fatalf("a supervisor was started %d time(s)", *f.starts)
	}
	if b, err := os.ReadFile(f.goal); err != nil || string(b) != goalFixtureText {
		t.Fatalf("the goal file changed: %q %v", b, err)
	}
}

func TestStartGoalReviewsThenSetsUpAndStarts(t *testing.T) {
	for _, agent := range []string{"claude", "codex"} {
		t.Run(agent, func(t *testing.T) {
			f := newGoalFixture(t, "example-goal-"+agent)
			code, out, errOut := f.start(t, startGoalOptions{agent: agent, project: f.project}, "yes\n")
			if code != exitOK {
				t.Fatalf("%d %s\n%s", code, errOut, out)
			}
			if *f.starts != 1 {
				t.Fatalf("supervisor starts: %d", *f.starts)
			}
			for _, want := range []string{"Review: start loop " + f.name, f.goal, "Project\n  " + f.project, "Permissions", "Folders the agent may write", f.project + " (the agent's working folder)", "First message", "Limits", "never retried", "Progress\n  " + progressFilePath(f.cfgPath), "Type yes to start the agent"} {
				if !strings.Contains(out, want) {
					t.Errorf("review lacks %q\n%s", want, out)
				}
			}
			cfg, err := config.Load(f.cfgPath)
			if err != nil {
				t.Fatal(err)
			}
			switch agent {
			case "claude":
				if cfg.Loop.Claude.PermissionMode != "acceptEdits" || !strings.Contains(out, "permission_mode: acceptEdits") {
					t.Errorf("claude permissions: %+v", cfg.Loop.Claude)
				}
				if strings.Contains(strings.Join(cfg.Loop.Claude.ExtraArgs, " "), "Read(") {
					t.Errorf("a goal file inside the project needs no read rule: %v", cfg.Loop.Claude.ExtraArgs)
				}
			case "codex":
				if cfg.Loop.Codex.Sandbox != config.CodexWorkspaceWrite || !strings.Contains(out, "sandbox: workspace-write") {
					t.Errorf("codex permissions: %+v", cfg.Loop.Codex)
				}
			}
			if cfg.FallbackSet != nil || cfg.Loop.Limits.MaxSends != 0 {
				t.Errorf("unexpected routes or limits: %+v", cfg.Loop.Limits)
			}
			if got := progressGoalFile(cfg.Loop.StateDir, cfg.Loop.Name); got != f.goal {
				t.Errorf("goal refers to %q, want the goal file", got)
			}
			if _, err := os.Lstat(filepath.Join(f.dir, "task.md")); !os.IsNotExist(err) {
				t.Errorf("a copy of the goal was written: %v", err)
			}
			text, err := cfg.Loop.PromptText()
			if err != nil || !strings.Contains(text, initGoalFileTask) || strings.Contains(text, "fictional greeting page") {
				t.Errorf("prompt: %v\n%s", err, text)
			}
			progress, err := os.ReadFile(progressFilePath(f.cfgPath))
			if err != nil || !strings.Contains(string(progress), "Goal file: "+f.goal) || !strings.Contains(string(progress), "Not started") {
				t.Errorf("progress file: %v\n%s", err, progress)
			}
			if b, _ := os.ReadFile(f.goal); string(b) != goalFixtureText {
				t.Errorf("the goal file changed: %q", b)
			}
			if entries, _ := os.ReadDir(f.project); len(entries) != 2 {
				t.Errorf("the project gained files: %v", entries)
			}
		})
	}
}

func TestStartGoalShowsTheFirstMessageOnRequest(t *testing.T) {
	f := newGoalFixture(t, "example-goal-show")
	code, out, _ := f.start(t, startGoalOptions{agent: "codex", project: f.project}, "show\nno\n")
	if code != exitFailed {
		t.Fatalf("code %d\n%s", code, out)
	}
	for _, want := range []string{"----- first message -----", "complete -c", initGoalFileTask, "as the objective and acceptance reference", "Cancelled: the answer was not yes"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q", want)
		}
	}
	f.wroteNothing(t)
}

func TestStartGoalWritesNothingWithoutAYes(t *testing.T) {
	for _, typed := range []string{"", "\n", "y\n", "Yes\n", "no\n", "example-goal-no\n"} {
		t.Run(strings.TrimSpace(typed), func(t *testing.T) {
			f := newGoalFixture(t, "example-goal-no")
			if code, out, errOut := f.start(t, startGoalOptions{agent: "codex", project: f.project}, typed); code != exitFailed || !strings.Contains(out, "Cancelled") {
				t.Fatalf("%d %s %s", code, out, errOut)
			}
			f.wroteNothing(t)
		})
	}
}

func TestStartGoalIsAPersonsStepFromATerminal(t *testing.T) {
	t.Run("agent session", func(t *testing.T) {
		f := newGoalFixture(t, "example-goal-agent")
		startFirstSessionByPerson = func() bool { return false }
		code, out, errOut := f.start(t, startGoalOptions{agent: "codex", project: f.project}, "yes\n")
		if code != exitFailed || !strings.Contains(errOut, "only a person may do") || strings.Contains(out, "Review: start loop") {
			t.Fatalf("%d %s %s", code, out, errOut)
		}
		f.wroteNothing(t)
	})
	t.Run("no terminal", func(t *testing.T) {
		f := newGoalFixture(t, "example-goal-pipe")
		initInputIsTerminal = func(io.Reader) bool { return false }
		code, out, errOut := f.start(t, startGoalOptions{agent: "codex", project: f.project}, "yes\n")
		if code != exitFailed || !strings.Contains(errOut, "needs a terminal") || strings.Contains(out, "Review: start loop") {
			t.Fatalf("%d %s %s", code, out, errOut)
		}
		f.wroteNothing(t)
	})
	t.Run("permission step refused", func(t *testing.T) {
		f := newGoalFixture(t, "example-goal-chain")
		coordinatorProfileByPerson = func() bool { return false }
		code, out, errOut := f.start(t, startGoalOptions{agent: "codex", project: f.project}, "yes\n")
		if code == exitOK || !strings.Contains(errOut, "a person's step") || strings.Contains(out, "Review: start loop") {
			t.Fatalf("%d %s %s", code, out, errOut)
		}
		f.wroteNothing(t)
	})
}

func TestStartGoalReadOnlyAddsNoPermission(t *testing.T) {
	f := newGoalFixture(t, "example-goal-read-only")
	code, out, errOut := f.start(t, startGoalOptions{agent: "claude", project: f.project, readOnly: true}, "yes\n")
	if code != exitOK || !strings.Contains(out, "None added") {
		t.Fatalf("%d %s %s", code, out, errOut)
	}
	cfg, err := config.Load(f.cfgPath)
	if err != nil || cfg.Loop.Claude.PermissionMode != "" || len(cfg.Loop.Claude.ExtraArgs) != 0 {
		t.Fatalf("permissions were added: %v %+v", err, cfg.Loop.Claude)
	}
}

func TestStartGoalFindsTheProjectAndTheName(t *testing.T) {
	f := newGoalFixture(t, "project-plan")
	t.Chdir(f.root)
	var out, errOut bytes.Buffer
	code := startFromGoal(env{context.Background(), &out, &errOut}, startGoalOptions{goal: filepath.Join("project", "plan.txt"), agent: "codex"}, strings.NewReader("yes\n"), f.lookPath)
	if code != exitOK || !strings.Contains(out.String(), "Review: start loop project-plan ") || !strings.Contains(out.String(), "Project\n  "+f.project) {
		t.Fatalf("%d %s %s", code, out.String(), errOut.String())
	}
	if got := startGoalName("/example/My Project", "/example/My Project/To Do.txt"); got != "my-project-to-do" {
		t.Errorf("name %q", got)
	}
}

func TestStartGoalRefusesWhatItCannotUse(t *testing.T) {
	f := newGoalFixture(t, "example-goal-refused")
	empty := filepath.Join(f.project, "empty.txt")
	if err := os.WriteFile(empty, []byte("  \n"), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	loose := filepath.Join(outside, "plan.txt")
	if err := os.WriteFile(loose, []byte(goalFixtureText), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(outside)
	for _, c := range []struct {
		name string
		o    startGoalOptions
		err  string
	}{
		{"missing file", startGoalOptions{goal: filepath.Join(f.project, "absent.txt"), agent: "codex", project: f.project}, "is not a file that can be read"},
		{"a folder", startGoalOptions{goal: f.project, agent: "codex", project: f.project}, "is not a file that can be read"},
		{"empty file", startGoalOptions{goal: empty, agent: "codex", project: f.project}, "goal file: it must not be empty"},
		{"no project", startGoalOptions{goal: loose, agent: "codex"}, "is a Git project with a commit"},
		{"another agent", startGoalOptions{agent: "cursor", project: f.project}, "--agent is claude or codex"},
		{"bad name", startGoalOptions{agent: "codex", project: f.project, name: "Bad Name"}, "--name"},
	} {
		t.Run(c.name, func(t *testing.T) {
			code, out, errOut := f.start(t, c.o, "yes\n")
			if code == exitOK || !strings.Contains(errOut, c.err) {
				t.Fatalf("%d %s %s", code, out, errOut)
			}
			if *f.starts != 0 {
				t.Fatal("a supervisor was started")
			}
		})
	}
	t.Run("no agent installed", func(t *testing.T) {
		var out, errOut bytes.Buffer
		none := func(string) (string, error) { return "", os.ErrNotExist }
		code := startFromGoal(env{context.Background(), &out, &errOut}, startGoalOptions{goal: f.goal, project: f.project, name: f.name}, strings.NewReader("yes\n"), none)
		if code == exitOK || !strings.Contains(errOut.String(), "neither claude") {
			t.Fatalf("%d %s", code, errOut.String())
		}
	})
	if _, err := os.Lstat(f.dir); !os.IsNotExist(err) {
		t.Fatalf("setup folder exists: %v", err)
	}
}

func TestStartGoalAsksWhichAgentOnlyWhenBothAreInstalled(t *testing.T) {
	f := newGoalFixture(t, "example-goal-ask")
	code, out, errOut := f.start(t, startGoalOptions{project: f.project}, "2\nyes\n")
	if code != exitOK || !strings.Contains(out, "Which agent should looptender keep going?") {
		t.Fatalf("%d %s %s", code, out, errOut)
	}
	if cfg, err := config.Load(f.cfgPath); err != nil || cfg.Loop.Adapter != "codex" {
		t.Fatalf("agent: %v", err)
	}
	g := newGoalFixture(t, "example-goal-one")
	onlyClaude := func(name string) (string, error) {
		if name == "codex" {
			return "", os.ErrNotExist
		}
		return g.lookPath(name)
	}
	var one, oneErr bytes.Buffer
	code = startFromGoal(env{context.Background(), &one, &oneErr}, startGoalOptions{goal: g.goal, project: g.project, name: g.name}, strings.NewReader("yes\n"), onlyClaude)
	if code != exitOK || strings.Contains(one.String(), "Which agent") {
		t.Fatalf("%d %s %s", code, one.String(), oneErr.String())
	}
}

func TestStartGoalAgainReviewsOnlyUntilTheAgentHasASession(t *testing.T) {
	f := newGoalFixture(t, "example-goal-again")
	if code, out, errOut := f.start(t, startGoalOptions{agent: "codex", project: f.project}, "yes\n"); code != exitOK {
		t.Fatalf("%d %s %s", code, out, errOut)
	}
	code, out, errOut := f.start(t, startGoalOptions{project: f.project}, "no\n")
	if code != exitFailed || !strings.Contains(out, "its agent has not started yet") || !strings.Contains(out, "Review: start loop") || !strings.Contains(out, "sandbox: workspace-write") || *f.starts != 1 {
		t.Fatalf("a loop with no session starts without a yes: %d %d %s %s", code, *f.starts, out, errOut)
	}
	startFirstSessionByPerson = func() bool { return false }
	if code, _, errOut := f.start(t, startGoalOptions{project: f.project}, "yes\n"); code != exitFailed || !strings.Contains(errOut, "only a person may do") || *f.starts != 1 {
		t.Fatalf("an agent session started the first session: %d %s", code, errOut)
	}
	cfg, err := config.Load(f.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := runner.Dir(filepath.Join(cfg.Loop.StateDir, "targets", state.Primary)).SaveSession("00000000-0000-4000-8000-000000000001"); err != nil {
		t.Fatal(err)
	}
	initInputIsTerminal = func(io.Reader) bool { return false }
	code, out, errOut = f.start(t, startGoalOptions{project: f.project}, "")
	if code != exitOK || strings.Contains(out, "Review: start loop") || !strings.Contains(out, "nothing to review") || *f.starts != 2 {
		t.Fatalf("%d %d %s %s", code, *f.starts, out, errOut)
	}
	if code, _, errOut := f.start(t, startGoalOptions{agent: "claude", project: f.project}, ""); code != exitUsage || !strings.Contains(errOut, "no longer apply") {
		t.Fatalf("%d %s", code, errOut)
	}
	if code, _, errOut := f.start(t, startGoalOptions{project: f.root}, ""); code == exitOK || *f.starts != 2 {
		t.Fatalf("another project was accepted: %d %s", code, errOut)
	}
	if _, err := control.Update(cfg.Loop.StateDir, func(c *control.File) { c.Enabled, c.Completed = true, true }); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := f.start(t, startGoalOptions{project: f.project}, ""); code != exitOK || !strings.Contains(out, "marked complete") || !strings.Contains(out, "looptender resume -c") {
		t.Fatalf("%d %s", code, out)
	}
}

func TestStartGoalLeavesAnotherLoopOfTheSameNameAlone(t *testing.T) {
	f := newGoalFixture(t, "example-goal-taken")
	args := []string{"--non-interactive", "--name", f.name, "--agent", "codex", "--project", f.project, "--task", "Complete and verify the fictional example task."}
	if code, _, errOut := f.run(t, args, ""); code != exitOK {
		t.Fatalf("init: %d %s", code, errOut)
	}
	before, err := os.ReadFile(f.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	code, out, errOut := f.start(t, startGoalOptions{agent: "codex", project: f.project}, "yes\n")
	if code != exitFailed || !strings.Contains(errOut, "not for this goal file") || *f.starts != 0 {
		t.Fatalf("%d %s %s", code, out, errOut)
	}
	if after, _ := os.ReadFile(f.cfgPath); !bytes.Equal(before, after) {
		t.Fatal("the other loop's configuration changed")
	}
	if _, err := os.Lstat(progressFilePath(f.cfgPath)); !os.IsNotExist(err) {
		t.Fatal("a progress file was added to another loop")
	}
}

func TestStartCommandGoalFlags(t *testing.T) {
	for _, c := range []struct {
		args []string
		err  string
	}{
		{[]string{"--agent", "codex"}, "apply only with --goal"},
		{[]string{"--read-only", "--background"}, "apply only with --goal"},
		{[]string{"--goal", "plan.txt", "-c", "looptender.yaml"}, "and nothing else"},
		{[]string{"--goal", "plan.txt", "--json", "--background"}, "and nothing else"},
		{[]string{"--goal", "plan.txt", "--foreground", "--background"}, "and nothing else"},
	} {
		var out, errOut bytes.Buffer
		if code := startCommand(env{context.Background(), &out, &errOut}, c.args, nil); code != exitUsage || !strings.Contains(errOut.String(), c.err) {
			t.Errorf("%v: %d %s", c.args, code, errOut.String())
		}
	}
}

func TestInitGoalFileRefersToTheFileWhereItIs(t *testing.T) {
	old := coordinatorProfileByPerson
	t.Cleanup(func() { coordinatorProfileByPerson = old })
	coordinatorProfileByPerson = func() bool { return true }
	base := func(f setupFixture, goal string) []string {
		return []string{"--non-interactive", "--json", "--name", "example-loop", "--agent", "claude", "--project", f.project, "--directory", f.destination, "--goal-file", goal}
	}
	t.Run("inside the project", func(t *testing.T) {
		f := newSetupFixture(t)
		goal := filepath.Join(f.project, "plan.txt")
		if err := os.WriteFile(goal, []byte(goalFixtureText), 0o600); err != nil {
			t.Fatal(err)
		}
		code, out, errOut := f.run(t, append(base(f, goal), "--agent-permissions", "edit"), "")
		if code != exitOK {
			t.Fatalf("%d %s", code, errOut)
		}
		r := decodeInitReport(t, out)
		if r.TaskPath != goal || r.TaskBinding != "reference" || r.TaskSource != "file" || r.Goal == nil || r.Goal.SpecificationSource != "goal_file" {
			t.Errorf("report: %+v %+v", r, r.Goal)
		}
		cfg := loadSetup(t, f)
		if strings.Contains(strings.Join(cfg.Loop.Claude.ExtraArgs, " "), "Read(") {
			t.Errorf("read rule for a file in the project: %v", cfg.Loop.Claude.ExtraArgs)
		}
		if _, err := os.Lstat(filepath.Join(f.destination, "task.md")); !os.IsNotExist(err) {
			t.Errorf("task.md: %v", err)
		}
		if got := progressGoalFile(cfg.Loop.StateDir, cfg.Loop.Name); got != goal {
			t.Errorf("goal reference %q", got)
		}
	})
	t.Run("beside the project", func(t *testing.T) {
		f := newSetupFixture(t)
		goal := filepath.Join(f.root, "plan.txt")
		if err := os.WriteFile(goal, []byte(goalFixtureText), 0o600); err != nil {
			t.Fatal(err)
		}
		code, _, errOut := f.run(t, append(base(f, goal), "--agent-permissions", "edit"), "")
		if code != exitOK {
			t.Fatalf("%d %s", code, errOut)
		}
		if args := strings.Join(loadSetup(t, f).Loop.Claude.ExtraArgs, " "); strings.Contains(args, claudeReadRule(goal)) == (runtime.GOOS == "windows") {
			t.Errorf("read rule for the goal file on %s: %s", runtime.GOOS, args)
		}
		g := newSetupFixture(t)
		other := filepath.Join(g.root, "plan.txt")
		if err := os.WriteFile(other, []byte(goalFixtureText), 0o600); err != nil {
			t.Fatal(err)
		}
		code, out, errOut := g.run(t, base(g, other), "")
		if code != exitOK || !strings.Contains(out, "is outside the project, and Claude Code refuses to read it") {
			t.Fatalf("%d %s %s", code, out, errOut)
		}
	})
	t.Run("refusals", func(t *testing.T) {
		f := newSetupFixture(t)
		goal := filepath.Join(f.project, "plan.txt")
		if err := os.WriteFile(goal, []byte(goalFixtureText), 0o600); err != nil {
			t.Fatal(err)
		}
		blank := filepath.Join(f.project, "blank.txt")
		if err := os.WriteFile(blank, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		for _, c := range []struct {
			args []string
			err  string
		}{
			{append(base(f, goal), "--task", "Another fictional task."), "not both"},
			{append(base(f, goal), "--with-goal=false"), "--with-goal=false"},
			{append(base(f, goal), "--role", "coordinator"), "--role coordinator"},
			{base(f, blank), "goal file: it must not be empty"},
			{base(f, filepath.Join(f.project, "absent.txt")), "goal file: it must be a readable regular file"},
			{[]string{"--name", "example-loop", "--agent", "claude", "--project", f.project, "--directory", f.destination, "--goal-file", goal}, "requires --non-interactive"},
		} {
			code, _, errOut := f.run(t, c.args, "")
			if code == exitOK || !strings.Contains(errOut, c.err) {
				t.Errorf("%v: %d %s", c.args, code, errOut)
			}
			wroteNothing(t, f)
		}
	})
}

func TestInitReviewDeclinedWritesNothing(t *testing.T) {
	f := newSetupFixture(t)
	var out, errOut bytes.Buffer
	seen := false
	review := func(o initOptions, cfg *config.Config, files map[string][]byte) error {
		seen = cfg.Loop.Name == "example-loop" && len(files["prompt.md"]) > 0
		return errInitReviewDeclined
	}
	code := setupLoopReviewed(env{context.Background(), &out, &errOut}, append(f.args(), "--json"), strings.NewReader(""), f.lookPath, nil, review)
	if code != exitFailed || !seen || out.Len() != 0 {
		t.Fatalf("%d %v %s %s", code, seen, out.String(), errOut.String())
	}
	wroteNothing(t, f)
}

func TestProgressTextSaysWhatTheRecordsSay(t *testing.T) {
	now := time.Date(2027, 1, 2, 14, 3, 0, 0, time.Local)
	base := progressFacts{Loop: "example-loop", Project: "/example/project", GoalFile: "/example/project/plan.txt", ConfigPath: "/example/loops/example-loop/looptender.yaml", Control: "enabled", State: "working", Did: "woke the agent (idle)", Now: now}
	for _, c := range []struct {
		name string
		edit func(*progressFacts)
		want []string
	}{
		{"running", func(*progressFacts) {}, []string{"Progress of example-loop", "Goal file: /example/project/plan.txt", "Now: Running. The agent's state at the last check: working.", "Last change seen in Git: none yet", "2027-01-02 14:03  working: woke the agent (idle)"}},
		{"git change", func(f *progressFacts) { f.GitChangeAt = now.Add(-time.Hour) }, []string{"Last change seen in Git: 2027-01-02 13:03"}},
		{"limit", func(f *progressFacts) { f.LimitResets = now.Add(30 * time.Minute) }, []string{"A usage limit was reported; it resets at 14:33"}},
		{"complete", func(f *progressFacts) { f.Control = "completed" }, []string{"Now: Done.", "looptender resume -c /example/loops/example-loop/looptender.yaml"}},
		{"held", func(f *progressFacts) { f.Control = "awaiting user" }, []string{"Now: Waiting for you."}},
		{"paused", func(f *progressFacts) { f.Control = "paused" }, []string{"Now: Paused."}},
	} {
		f := base
		c.edit(&f)
		text := progressText(f)
		for _, want := range c.want {
			if !strings.Contains(text, want) {
				t.Errorf("%s: lacks %q\n%s", c.name, want, text)
			}
		}
	}
	first := progressText(base)
	same := base
	same.Now, same.Earlier = now.Add(5*time.Minute), progressEarlier(first)
	if again := progressText(same); again != first {
		t.Errorf("an unchanged check rewrote the file:\n%s", again)
	}
	changed := same
	changed.State, changed.Did = "idle", "nothing sent (waiting)"
	lines := progressEarlier(progressText(changed))
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "2027-01-02 14:08  idle") || !strings.HasPrefix(lines[1], "2027-01-02 14:03  working") {
		t.Errorf("history: %q", lines)
	}
	many := base
	for i := 0; i < progressChecksKept+5; i++ {
		many.Earlier = append(many.Earlier, "2027-01-01 10:00  idle: earlier fictional line")
	}
	if got := len(progressEarlier(progressText(many))); got != progressChecksKept {
		t.Errorf("kept %d lines", got)
	}
	if got := progressEarlier("Progress\n\n" + progressChecksHead + "\nnot a line\n2027-01-02 14:03  idle: nothing sent\n"); len(got) != 1 {
		t.Errorf("parsed %q", got)
	}
}

func TestProgressFileIsRefreshedOnlyWhereItExists(t *testing.T) {
	f := newSetupFixture(t)
	if code, _, errOut := f.run(t, f.args(), ""); code != exitOK {
		t.Fatalf("init: %d %s", code, errOut)
	}
	cfgPath := filepath.Join(f.destination, config.FileName)
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	res := supervise.Result{State: "working", Action: "wake", Reason: "idle."}
	now := time.Date(2027, 1, 2, 14, 3, 0, 0, time.Local)
	refreshProgressFile(cfg, res, nil, now)
	path := progressFilePath(cfgPath)
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("a loop that never asked for a progress file got one: %v", err)
	}
	if _, err := createProgressFile(cfgPath, progressFacts{Loop: cfg.Loop.Name, ConfigPath: cfgPath, Control: "disabled", State: "not observed", Did: "no check has run yet", Now: now.Add(-time.Minute)}); err != nil {
		t.Fatal(err)
	}
	refreshProgressFile(cfg, res, nil, now)
	text, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(text), "2027-01-02 14:03  working: woke the agent (idle)") || !strings.Contains(string(text), "2027-01-02 14:02  not observed: no check has run yet") || !strings.Contains(string(text), "Project: "+f.project) {
		t.Fatalf("%v\n%s", err, text)
	}
	if info, err := os.Lstat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode: %v %v", info, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(f.project, "elsewhere.md"), path); err != nil {
		t.Skip("no symlinks here")
	}
	refreshProgressFile(cfg, res, nil, now)
	if _, err := os.Lstat(filepath.Join(f.project, "elsewhere.md")); !os.IsNotExist(err) {
		t.Fatalf("a link was followed into the project: %v", err)
	}
}
