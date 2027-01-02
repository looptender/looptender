package main

import (
	"bytes"
	"context"
	"errors"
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
	"github.com/looptender/looptender/internal/lock"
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
	oldTerminal, oldPerson, oldDetached, oldFirst, oldOutput := initInputIsTerminal, coordinatorProfileByPerson, startDetached, startFirstSessionByPerson, startGoalOutputIsTerminal
	t.Cleanup(func() {
		initInputIsTerminal, coordinatorProfileByPerson, startDetached, startFirstSessionByPerson, startGoalOutputIsTerminal = oldTerminal, oldPerson, oldDetached, oldFirst, oldOutput
	})
	oldLaunches, oldOffers, oldPlain := coordinatorLaunchesDir, goalOffersDir, plainStartLaunch
	t.Cleanup(func() { coordinatorLaunchesDir, goalOffersDir, plainStartLaunch = oldLaunches, oldOffers, oldPlain })
	plainStartLaunch = productionPlainStartLaunch
	ownState := filepath.Join(f.root, "own-state")
	coordinatorLaunchesDir = func() (string, error) { return filepath.Join(ownState, "coordinator-launches"), nil }
	goalOffersDir = func() (string, error) { return filepath.Join(ownState, "goal-offers"), nil }
	initInputIsTerminal = func(io.Reader) bool { return true }
	startGoalOutputIsTerminal = func(io.Writer) bool { return true }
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
			for _, want := range []string{"Review: start loop " + f.name, f.goal, "Project\n  " + f.project, "PERMISSIONS THE AGENT GETS", "which can be days for a weekly limit", "Folders the agent may write", f.project + " (the agent's working folder)", "First message", "Limits", "never retried", "Progress\n  " + progressFilePath(f.cfgPath), "Type yes to start the agent"} {
				if !strings.Contains(out, want) {
					t.Errorf("review lacks %q\n%s", want, out)
				}
			}
			if strings.Index(out, "PERMISSIONS THE AGENT GETS") > strings.Index(out, "Goal file\n") {
				t.Errorf("the permissions are not first in the review\n%s", out)
			}
			if strings.Contains(errOut, "single route") || strings.Contains(errOut, "init:") {
				t.Errorf("setup's own wording reached the person: %s", errOut)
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
			if got := loopGoalFile(cfg.Loop.StateDir, cfg.Loop.Name); got != f.goal {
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
			if err != nil || !strings.Contains(string(progress), "Goal file: "+f.goal) || !strings.Contains(string(progress), "Status: NOT STARTED") {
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
	for _, want := range []string{"----- first message -----", "complete -c", initGoalFileTask, "Current keepgoing goal context", "\"id\": \"" + startGoalIDPlaceholder + "\"", "that id is made when you answer yes", "Cancelled: the answer was not yes"} {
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
		if code != exitFailed || !strings.Contains(errOut, "a person's step") || strings.Contains(out, "Review: start loop") {
			t.Fatalf("%d %s %s", code, out, errOut)
		}
		f.wroteNothing(t)
	})
	t.Run("no terminal", func(t *testing.T) {
		f := newGoalFixture(t, "example-goal-pipe")
		initInputIsTerminal = func(io.Reader) bool { return false }
		code, out, errOut := f.start(t, startGoalOptions{agent: "codex", project: f.project}, "yes\n")
		if code != exitFailed || !strings.Contains(errOut, "must run in a terminal window") || strings.Contains(out, "Review: start loop") {
			t.Fatalf("%d %s %s", code, out, errOut)
		}
		f.wroteNothing(t)
	})
	t.Run("review not on the screen", func(t *testing.T) {
		f := newGoalFixture(t, "example-goal-hidden")
		startGoalOutputIsTerminal = func(w io.Writer) bool { return outputIsTerminal(w) }
		code, out, errOut := f.start(t, startGoalOptions{agent: "codex", project: f.project}, "yes\n")
		if code != exitFailed || !strings.Contains(errOut, "must appear on your screen") || strings.Contains(out, "Review: start loop") {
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
	for _, c := range [][3]string{
		{"/example/My Project", "/example/My Project/To Do.txt", "my-project-to-do"},
		{"/example/项目", "/example/项目/计划.txt", "goal"},
		{"/example/" + strings.Repeat("long-", 20), "/example/plan.txt", strings.TrimRight((strings.Repeat("long-", 20) + "-plan")[:64], "-")},
	} {
		if got := startGoalName(c[0], c[1]); got != c[2] || !initNameValid(got) {
			t.Errorf("name %q, want %q", got, c[2])
		}
	}
}

func TestStartGoalRefusesWhatItCannotUse(t *testing.T) {
	f := newGoalFixture(t, "example-goal-refused")
	empty := filepath.Join(f.project, "empty.txt")
	if err := os.WriteFile(empty, []byte("  \n"), 0o600); err != nil {
		t.Fatal(err)
	}
	notText := filepath.Join(f.project, "utf16.txt")
	if err := os.WriteFile(notText, []byte{0xff, 0xfe, 'h', 0, 'i', 0}, 0o600); err != nil {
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
		{"empty file", startGoalOptions{goal: empty, agent: "codex", project: f.project}, "the goal file is empty"},
		{"not UTF-8", startGoalOptions{goal: notText, agent: "codex", project: f.project}, "Save it again as UTF-8"},
		{"no project", startGoalOptions{goal: loose, agent: "codex"}, "change to your project's folder with cd"},
		{"another agent", startGoalOptions{agent: "cursor", project: f.project}, "--agent is claude or codex"},
		{"bad name", startGoalOptions{agent: "codex", project: f.project, name: "Bad Name"}, "--name"},
	} {
		t.Run(c.name, func(t *testing.T) {
			code, out, errOut := f.start(t, c.o, "yes\n")
			if code == exitOK || !strings.Contains(errOut, c.err) || strings.Contains(errOut, "init:") {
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
	if code != exitFailed || !strings.Contains(out, "its agent has not started yet") || !strings.Contains(out, "Review: start loop") || !strings.Contains(out, "sandbox: workspace-write") || !strings.Contains(out, "First message, exactly as the agent receives it") || !strings.Contains(out, initGoalFileTask) || strings.Contains(out, startGoalIDPlaceholder) || *f.starts != 1 {
		t.Fatalf("a loop with no session starts without a yes: %d %d %s %s", code, *f.starts, out, errOut)
	}
	startFirstSessionByPerson = func() bool { return false }
	if code, _, errOut := f.start(t, startGoalOptions{project: f.project}, "yes\n"); code != exitFailed || !strings.Contains(errOut, "a person's step") || *f.starts != 1 {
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
	if code, _, errOut := f.start(t, startGoalOptions{agent: "claude", project: f.project}, ""); code != exitUsage || !strings.Contains(errOut, "with codex, not claude") {
		t.Fatalf("%d %s", code, errOut)
	}
	if code, _, errOut := f.start(t, startGoalOptions{readOnly: true, project: f.project}, ""); code != exitUsage || !strings.Contains(errOut, "--read-only cannot take them away") {
		t.Fatalf("%d %s", code, errOut)
	}
	if code, out, errOut := f.start(t, startGoalOptions{agent: "codex", project: f.project}, ""); code != exitOK || *f.starts != 3 {
		t.Fatalf("the same command again was refused: %d %s %s", code, out, errOut)
	}
	if code, _, errOut := f.start(t, startGoalOptions{project: f.root}, ""); code == exitOK || *f.starts != 3 {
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
		{[]string{"--progress-beside"}, "apply only with --goal"},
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
		if got := loopGoalFile(cfg.Loop.StateDir, cfg.Loop.Name); got != goal {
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
		if runtime.GOOS == "windows" {
			if code == exitOK || !strings.Contains(errOut, "on Windows looptender cannot allow Claude Code to read just one file there") {
				t.Fatalf("%d %s", code, errOut)
			}
			wroteNothing(t, f)
		} else {
			if code != exitOK {
				t.Fatalf("%d %s", code, errOut)
			}
			if args := strings.Join(loadSetup(t, f).Loop.Claude.ExtraArgs, " "); !strings.Contains(args, claudeReadRule(goal)) {
				t.Errorf("no read rule for the goal file: %s", args)
			}
		}
		g := newSetupFixture(t)
		other := filepath.Join(g.root, "plan.txt")
		if err := os.WriteFile(other, []byte(goalFixtureText), 0o600); err != nil {
			t.Fatal(err)
		}
		code, _, errOut = g.run(t, base(g, other), "")
		if code == exitOK || !strings.Contains(errOut, "is outside the project") || !strings.Contains(errOut, "Move the goal file into the project folder "+g.project) {
			t.Fatalf("a loop that cannot read its goal was set up: %d %s", code, errOut)
		}
		wroteNothing(t, g)
		h := newSetupFixture(t)
		codexGoal := filepath.Join(h.root, "plan.txt")
		if err := os.WriteFile(codexGoal, []byte(goalFixtureText), 0o600); err != nil {
			t.Fatal(err)
		}
		args := []string{"--non-interactive", "--json", "--name", "example-loop", "--agent", "codex", "--project", h.project, "--directory", h.destination, "--goal-file", codexGoal}
		if code, _, errOut := h.run(t, args, ""); code != exitOK {
			t.Fatalf("codex reads outside the project, so its setup is not refused: %d %s", code, errOut)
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

func startedGoalLoop(t *testing.T, name string) (goalFixture, *config.Config) {
	t.Helper()
	f := newGoalFixture(t, name)
	if code, out, errOut := f.start(t, startGoalOptions{agent: "codex", project: f.project}, "yes\n"); code != exitOK {
		t.Fatalf("%d %s %s", code, out, errOut)
	}
	cfg, err := config.Load(f.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := control.Update(cfg.Loop.StateDir, func(c *control.File) { c.Enabled = true }); err != nil {
		t.Fatal(err)
	}
	return f, cfg
}

func readText(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

var progressTestNow = time.Date(2027, 1, 2, 14, 3, 0, 0, time.Local)

func TestProgressFileSaysWhatTheRecordsSay(t *testing.T) {
	f, cfg := startedGoalLoop(t, "example-progress")
	path := progressFilePath(f.cfgPath)
	woke := "The agent is working. Looptender woke the agent."
	res := supervise.Result{State: "active", Action: "wake", Reason: "lane example-lane failed: fictional git error text."}
	refreshProgressFile(cfg, res, nil, progressTestNow)
	text := readText(t, path)
	for _, want := range []string{"Progress of example-progress\n\nStatus: RUNNING.", "At the last check: " + woke, "Last checked: 2027-01-02 14:03", "more than 15 minutes ago, Looptender is not running; start it again with: looptender start -c ", "Last change seen in Git: none yet", "Goal file: " + f.goal, "Project: " + f.project, "2027-01-02 14:03  " + woke} {
		if !strings.Contains(text, want) {
			t.Errorf("lacks %q\n%s", want, text)
		}
	}
	if strings.Contains(text, "example-lane") || strings.Contains(text, "fictional git error") {
		t.Errorf("a check's free text reached the file\n%s", text)
	}
	if info, err := os.Lstat(path); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
		t.Fatalf("mode: %v %v", info, err)
	}
	refreshProgressFile(cfg, res, nil, progressTestNow.Add(5*time.Minute))
	text = readText(t, path)
	if !strings.Contains(text, "Last checked: 2027-01-02 14:08") || strings.Count(text, "  "+woke) != 1 {
		t.Errorf("an unchanged check must move the time and add no line\n%s", text)
	}
	if err := os.WriteFile(path, []byte(text+"2026-01-01 10:00  injected fictional line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	refreshProgressFile(cfg, supervise.Result{State: "idle", Action: "none"}, nil, progressTestNow.Add(10*time.Minute))
	text = readText(t, path)
	idle := "2027-01-02 14:13  The agent's turn has ended. Nothing was sent."
	if strings.Contains(text, "injected") || !strings.Contains(text, idle+"\n2027-01-02 14:03  "+woke) {
		t.Errorf("the history must come from looptender's record, newest first\n%s", text)
	}
	refreshProgressFile(cfg, supervise.Result{State: "unheard-of", Action: "unheard-of", Reason: "fictional reason"}, errors.New("fictional failure text"), progressTestNow.Add(11*time.Minute))
	text = readText(t, path)
	if !strings.Contains(text, "The agent's state is not known. "+progressNeedsALook) || strings.Contains(text, "fictional") {
		t.Errorf("an unknown check must use the fixed sentence\n%s", text)
	}
	if _, err := control.Update(cfg.Loop.StateDir, func(c *control.File) { c.Enabled, c.Completed = true, true }); err != nil {
		t.Fatal(err)
	}
	refreshProgressFile(cfg, supervise.Result{State: "idle", Action: "none"}, nil, progressTestNow.Add(12*time.Minute))
	text = readText(t, path)
	if !strings.Contains(text, "Progress of example-progress\n\nStatus: DONE. The agent marked the goal complete") || !strings.Contains(text, "No more checks are needed") || strings.Contains(text, "Looptender is not running") {
		t.Errorf("a completed loop must say so first\n%s", text)
	}
	if got := readText(t, f.goal); got != goalFixtureText {
		t.Errorf("the goal file changed: %q", got)
	}
	var checks []progressCheck
	for i := 0; i < progressChecksKept+5; i++ {
		checks = progressChecksWith(checks, progressCheck{At: progressTestNow, State: strings.Repeat("x", i+1)})
	}
	if len(checks) != progressChecksKept || checks[0].State != strings.Repeat("x", progressChecksKept+5) {
		t.Errorf("kept %d checks", len(checks))
	}
	rec := loadProgressRecord(cfg.Loop.StateDir)
	if rec == nil {
		t.Fatal("no record")
	}
	rec.Checks = []progressCheck{{At: progressTestNow, State: "fictional text\nStatus: DONE", Action: "fictional action " + strings.Repeat("y", 5000)}}
	if err := saveProgressRecord(cfg.Loop.StateDir, *rec); err != nil {
		t.Fatal(err)
	}
	if _, err := control.Update(cfg.Loop.StateDir, func(c *control.File) { c.Completed = false }); err != nil {
		t.Fatal(err)
	}
	refreshProgressFile(cfg, supervise.Result{State: "idle", Action: "none"}, nil, progressTestNow.Add(13*time.Minute))
	text = readText(t, path)
	if strings.Contains(text, "fictional") || strings.Contains(text, "yyyy") || strings.Count(text, "\nStatus: ") != 1 || !strings.Contains(text, "2027-01-02 14:03  The agent's state is not known. "+progressNeedsALook+"\n") {
		t.Errorf("text stored in the record reached the file\n%s", text)
	}
}

func TestProgressTextStates(t *testing.T) {
	base := progressFacts{Loop: "example-loop", Project: "example-project", GoalFile: "plan.txt\nStatus: DONE", ConfigPath: "example-loop.yaml", Control: "enabled", Interval: 10 * time.Minute, Now: progressTestNow}
	for _, c := range []struct {
		name string
		edit func(*progressFacts)
		want []string
	}{
		{"running", func(*progressFacts) {}, []string{"Status: RUNNING.\n", "Goal file: plan.txt Status: DONE\n", "more than 30 minutes ago"}},
		{"git change", func(f *progressFacts) { f.GitChangeAt = progressTestNow.Add(-time.Hour) }, []string{"Last change seen in Git: 2027-01-02 13:03"}},
		{"limit", func(f *progressFacts) { f.LimitResets = progressTestNow.Add(30 * time.Minute) }, []string{"A usage limit was reported; it resets at 14:33"}},
		{"held", func(f *progressFacts) { f.Control = "awaiting user" }, []string{"Status: WAITING FOR YOU.", "To see why, run: looptender status -c example-loop.yaml", "looptender resume -c example-loop.yaml"}},
		{"paused", func(f *progressFacts) { f.Control = "paused" }, []string{"Status: PAUSED."}},
		{"long goal path", func(f *progressFacts) { f.GoalFile = strings.Repeat("a", 400) }, []string{"Goal file: " + strings.Repeat("a", progressGoalLineRunes) + "…\n"}},
	} {
		f := base
		c.edit(&f)
		text := progressText(f)
		for _, want := range c.want {
			if !strings.Contains(text, want) {
				t.Errorf("%s: lacks %q\n%s", c.name, want, text)
			}
		}
		if strings.Count(text, "\nStatus: ") != 1 {
			t.Errorf("%s: a value made a second status line\n%s", c.name, text)
		}
	}
}

func TestProgressFileIsOnlyOneLooptenderMade(t *testing.T) {
	res := supervise.Result{State: "active", Action: "wake"}
	t.Run("a person's file beside a configuration elsewhere", func(t *testing.T) {
		f := newSetupFixture(t)
		if code, _, errOut := f.run(t, f.args(), ""); code != exitOK {
			t.Fatalf("init: %d %s", code, errOut)
		}
		cfgPath := filepath.Join(f.destination, config.FileName)
		cfg, err := config.Load(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		path, own := progressFilePath(cfgPath), "My own fictional notes.\n"
		if err := os.WriteFile(path, []byte(own), 0o600); err != nil {
			t.Fatal(err)
		}
		refreshProgressFile(cfg, res, nil, progressTestNow)
		if err := os.MkdirAll(cfg.Loop.StateDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := saveProgressRecord(cfg.Loop.StateDir, progressRecord{Version: 1, Loop: cfg.Loop.Name, Path: path, GoalFile: "plan.txt"}); err != nil {
			t.Fatal(err)
		}
		refreshProgressFile(cfg, res, nil, progressTestNow)
		if got := readText(t, path); got != own {
			t.Fatalf("a person's own file was rewritten: %q", got)
		}
		if _, err := createProgressFile(cfg, "plan.txt", progressTestNow); err == nil {
			t.Fatal("a progress file was accepted outside looptender's own folder")
		}
	})
	t.Run("a file something else made in looptender's folder", func(t *testing.T) {
		f := newGoalFixture(t, "example-made")
		args := []string{"--non-interactive", "--name", f.name, "--agent", "codex", "--project", f.project, "--task", "Complete and verify the fictional example task."}
		if code, _, errOut := f.run(t, args, ""); code != exitOK {
			t.Fatalf("init: %d %s", code, errOut)
		}
		cfg, err := config.Load(f.cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		path, made := progressFilePath(f.cfgPath), "Made by something else.\n"
		if err := os.WriteFile(path, []byte(made), 0o600); err != nil {
			t.Fatal(err)
		}
		refreshProgressFile(cfg, res, nil, progressTestNow)
		if got := readText(t, path); got != made {
			t.Fatalf("a file's presence switched the progress file on: %q", got)
		}
		if _, err := createProgressFile(cfg, f.goal, progressTestNow); err == nil || loadProgressRecord(cfg.Loop.StateDir) != nil {
			t.Fatalf("a file that was already there was adopted: %v", err)
		}
	})
	t.Run("inside a repository", func(t *testing.T) {
		f, cfg := startedGoalLoop(t, "example-in-repository")
		before := readText(t, progressFilePath(f.cfgPath))
		if err := os.Mkdir(filepath.Join(filepath.Dir(f.dir), ".git"), 0o700); err != nil {
			t.Fatal(err)
		}
		refreshProgressFile(cfg, res, nil, progressTestNow)
		if got := readText(t, progressFilePath(f.cfgPath)); got != before {
			t.Fatalf("written inside a repository: %q", got)
		}
	})
	t.Run("a linked folder inside a repository", func(t *testing.T) {
		f, cfg := startedGoalLoop(t, "example-linked-repository")
		before := readText(t, progressFilePath(f.cfgPath))
		checkout := filepath.Join(f.root, "checkout")
		if err := os.MkdirAll(filepath.Join(checkout, ".git"), 0o700); err != nil {
			t.Fatal(err)
		}
		moved := filepath.Join(checkout, "loop")
		if err := os.Rename(f.dir, moved); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(moved, f.dir); err != nil {
			t.Skip("no symlinks here")
		}
		refreshProgressFile(cfg, res, nil, progressTestNow)
		if got := readText(t, filepath.Join(moved, progressFileName)); got != before {
			t.Fatalf("written through a link into a repository: %q", got)
		}
		if err := repositoryProblem(f.dir); !errors.Is(err, errInsideRepository) {
			t.Fatalf("a linked folder inside a repository: %v", err)
		}
		if err := repositoryProblem(f.root); err != nil {
			t.Fatalf("a folder outside any repository: %v", err)
		}
		if err := repositoryProblem(filepath.Join(f.root, "absent", "loop")); !errors.Is(err, errFolderUnresolved) || strings.Contains(err.Error(), "is inside a Git repository") {
			t.Fatalf("a folder whose real place cannot be found: %v", err)
		}
	})
	t.Run("a link", func(t *testing.T) {
		f, cfg := startedGoalLoop(t, "example-link")
		path, target := progressFilePath(f.cfgPath), filepath.Join(f.root, "elsewhere.md")
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, path); err != nil {
			t.Skip("no symlinks here")
		}
		refreshProgressFile(cfg, res, nil, progressTestNow)
		if _, err := os.Lstat(target); !os.IsNotExist(err) {
			t.Fatalf("wrote through a link: %v", err)
		}
		if info, err := os.Lstat(path); err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("the link was replaced: %v", err)
		}
	})
	t.Run("a second name", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("link counts are not read on Windows")
		}
		f, cfg := startedGoalLoop(t, "example-second-name")
		path := progressFilePath(f.cfgPath)
		before := readText(t, path)
		if err := os.Link(path, filepath.Join(f.root, "second-name.md")); err != nil {
			t.Skip("no hard links here")
		}
		refreshProgressFile(cfg, res, nil, progressTestNow)
		if got := readText(t, path); got != before {
			t.Fatalf("a file with two names was rewritten: %q", got)
		}
	})
	t.Run("a deleted file comes back", func(t *testing.T) {
		f, cfg := startedGoalLoop(t, "example-deleted")
		path := progressFilePath(f.cfgPath)
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		refreshProgressFile(cfg, res, nil, progressTestNow)
		if got := readText(t, path); !strings.Contains(got, "Status: ") {
			t.Fatalf("not written again: %q", got)
		}
		entries, err := os.ReadDir(f.dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), "."+progressFileName) {
				t.Errorf("a temporary file was left: %s", entry.Name())
			}
		}
	})
}

func TestStartGoalAgainShowsWhatIsSaved(t *testing.T) {
	f := newGoalFixture(t, "example-goal-saved")
	args := []string{"--non-interactive", "--name", f.name, "--agent", "codex", "--project", f.project, "--goal-file", f.goal}
	if code, _, errOut := f.run(t, args, ""); code != exitOK {
		t.Fatalf("init: %d %s", code, errOut)
	}
	cfg, err := config.Load(f.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := saveProgressRecord(cfg.Loop.StateDir, progressRecord{Version: 1, Loop: "another-example-loop", Path: progressFilePath(f.cfgPath), GoalFile: f.goal}); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := f.start(t, startGoalOptions{project: f.project}, "show\n")
	if code != exitFailed || *f.starts != 0 {
		t.Fatalf("%d %s %s", code, out, errOut)
	}
	for _, want := range []string{"no record that start --goal set it up", "PERMISSIONS THE AGENT GETS", "None added", "First message, exactly as the agent receives it", initGoalFileTask, "Current keepgoing goal context", "Type yes to start the agent. Anything else cancels"} {
		if !strings.Contains(out, want) {
			t.Errorf("review lacks %q\n%s", want, out)
		}
	}
	if cli := cfg.Loop.Codex.CLI; cli != "" && !strings.Contains(out, "Program: "+cli) {
		t.Errorf("the saved program is not shown\n%s", out)
	}
	if strings.Contains(out, "Progress\n") {
		t.Errorf("a progress file is promised for a loop that has none\n%s", out)
	}
	if lines := savedRouteLines(config.Agent{Codex: &config.Codex{CLI: "example-codex", Env: map[string]string{"EXAMPLE_B": "fictional-value", "EXAMPLE_A": "fictional-value"}}}); len(lines) != 2 || lines[1] != "Environment variables set for it (names only): EXAMPLE_A, EXAMPLE_B" {
		t.Errorf("route lines: %q", lines)
	}
}

func TestStartGoalSaysStartsOwnRefusalsInPlainWords(t *testing.T) {
	cfgPath := filepath.Join("example", "looptender.yaml")
	for _, c := range []struct{ line, want string }{
		{"start: configuration or fallbacks cannot be read or validated; run doctor for diagnostics\n", "start --goal: the loop's saved settings cannot be read, so nothing was started. To see what is wrong, run: looptender doctor -c " + shellQuote(cfgPath) + "\n"},
		{"start: another daemon is running for example-loop; use status to inspect it\n", "start --goal: this loop's supervisor is already running, so nothing more was started. To see what it is doing, run: looptender status -c " + shellQuote(cfgPath) + "\n"},
		{"warning: This loop has a single route: it has no other route to hand off to.\n", ""},
		{"init: the example problem; no setup written\n", "start --goal: the example problem; no setup written\n"},
		{"warning: another example warning\n", "warning: another example warning\n"},
	} {
		var out bytes.Buffer
		w := &startGoalErrors{&out, cfgPath}
		if n, err := w.Write([]byte(c.line)); err != nil || n != len(c.line) || out.String() != c.want {
			t.Errorf("%q became %q (%d, %v)", c.line, out.String(), n, err)
		}
	}
	var out bytes.Buffer
	env{context.Background(), io.Discard, &startGoalErrors{&out, cfgPath}}.errf("start: another daemon is running for %s; use status to inspect it", "example-loop")
	if !strings.Contains(out.String(), "already running") || strings.Contains(out.String(), "daemon") {
		t.Errorf("a refusal printed by start was not reworded: %q", out.String())
	}
}

func TestStartGoalAgainSaysWhenTheLoopAlreadyRuns(t *testing.T) {
	f, cfg := startedGoalLoop(t, "example-goal-running")
	held, err := lock.AcquireNamed(cfg.Loop.StateDir, lock.Daemon)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	initInputIsTerminal = func(io.Reader) bool { return false }
	code, out, errOut := f.start(t, startGoalOptions{project: f.project}, "")
	if code != exitOK || *f.starts != 1 || errOut != "" {
		t.Fatalf("%d %d %s %s", code, *f.starts, out, errOut)
	}
	for _, want := range []string{"Loop example-goal-running is already running, so there is nothing to start.", progressFilePath(f.cfgPath)} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q\n%s", want, out)
		}
	}
	if strings.Contains(out, "Review: start loop") || strings.Contains(out, "Starting it") {
		t.Errorf("a running loop was reviewed or started again\n%s", out)
	}
}

func TestStartGoalAgainRecoversASetupThatDidNotStart(t *testing.T) {
	f := newGoalFixture(t, "example-goal-stopped")
	startDetached = func(env, string, string, bool) int { return exitFailed }
	if code, out, errOut := f.start(t, startGoalOptions{agent: "codex", project: f.project}, "yes\n"); code != exitFailed || !strings.Contains(errOut, "ended without a clear result. The loop is held for you") {
		t.Fatalf("%d %s %s", code, out, errOut)
	}
	cfg, err := config.Load(f.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	path := progressFilePath(f.cfgPath)
	if rec := loadProgressRecord(cfg.Loop.StateDir); rec == nil || rec.GoalFile != f.goal {
		t.Fatalf("no record that start --goal set this loop up: %+v", rec)
	}
	if err := os.Remove(path); err != nil {
		t.Fatalf("the first run made no progress file: %v", err)
	}
	starts := f.starts
	startDetached = func(env, string, string, bool) int { *starts++; return exitOK }
	startFirstSessionByPerson = func() bool { return false }
	if code, _, _ := f.start(t, startGoalOptions{agent: "codex", project: f.project}, "yes\n"); code != exitFailed {
		t.Fatalf("an agent's session was not refused: %d", code)
	}
	startFirstSessionByPerson = func() bool { return true }
	if code, out, _ := f.start(t, startGoalOptions{agent: "codex", project: f.project}, "no\n"); code != exitFailed || !strings.Contains(out, "Progress\n  "+path) {
		t.Fatalf("%d %s", code, out)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("a refused or declined run made the progress file again: %v", err)
	}
	code, out, errOut := f.start(t, startGoalOptions{agent: "codex", project: f.project}, "yes\n")
	if code != exitOK || *f.starts != 1 {
		t.Fatalf("%d %d %s %s", code, *f.starts, out, errOut)
	}
	if !strings.Contains(out, "was set up for this goal file earlier") || strings.Contains(out, "no record that start --goal set it up") || !strings.Contains(out, "Progress\n  "+path) {
		t.Errorf("the second run does not know its own setup\n%s", out)
	}
	if text := readText(t, path); !strings.Contains(text, "Goal file: "+f.goal) {
		t.Errorf("the progress file was not made again\n%s", text)
	}
	for _, c := range []struct {
		name string
		edit func(*control.File)
		want string
	}{
		{"held after the unclear start", func(c *control.File) { c.Enabled = true }, "Status: WAITING FOR YOU."},
		{"running", func(c *control.File) { c.AwaitingUser, c.Note = false, "" }, "Status: RUNNING."},
		{"paused", func(c *control.File) { c.Paused = true }, "Status: PAUSED."},
		{"complete", func(c *control.File) { c.Paused, c.Completed = false, true }, "Status: DONE."},
	} {
		if _, err := control.Update(cfg.Loop.StateDir, c.edit); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		remakeProgressFile(cfg, progressTestNow)
		if text := readText(t, path); !strings.Contains(text, c.want) || strings.Contains(text, "NOT STARTED") {
			t.Errorf("%s: a file made again must say where the loop stands\n%s", c.name, text)
		}
	}
	if text := progressText(progressFacts{Loop: "example-loop", ConfigPath: "example-loop.yaml", Interval: time.Minute, Now: progressTestNow}); !strings.Contains(text, "Status: NOT KNOWN.") {
		t.Errorf("unreadable controls must not read as running or not started\n%s", text)
	}
}

func TestStartGoalPreviewRefusesWhatItCannotShow(t *testing.T) {
	cfg := &config.Config{Loop: config.Loop{Name: "example-loop"}}
	spec := control.GoalSpec{Title: "example-loop", ObjectiveRefs: []string{"plan.txt"}, AcceptanceRefs: []string{"plan.txt"}}
	for _, c := range []struct {
		name string
		plan initOptions
		want string
	}{
		{"a decisions record", initOptions{decisions: &initDecisionsPlan{}}, "cannot show in the first message"},
		{"feedback records", initOptions{feedbackRecords: &initFeedbackRecordsPlan{}}, "cannot show in the first message"},
		{"a carried review level", initOptions{reviewCarry: &reviewLevelCarryPlan{}}, "cannot show in the first message"},
		{"a new working agreement", initOptions{agreement: &initAgreementPlan{State: initAgreementPlanned}}, "cannot show in the first message"},
		{"a memory folder that cannot be named", initOptions{memoryDir: &initMemoryDirPlan{Path: filepath.Join("relative", "memory")}}, "memory folder cannot be named"},
	} {
		var out, errOut bytes.Buffer
		text, err := startGoalPreview(env{context.Background(), &out, &errOut}, c.plan, cfg, "Example standing text.", spec, "")
		if err == nil || !strings.Contains(err.Error(), c.want) || text != "" {
			t.Errorf("%s: %q %v", c.name, text, err)
		}
		if out.Len() != 0 || errOut.Len() != 0 {
			t.Errorf("%s: the preview printed %q %q", c.name, out.String(), errOut.String())
		}
	}
}
