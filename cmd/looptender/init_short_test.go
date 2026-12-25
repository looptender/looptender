package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

func onTerminal(t *testing.T, terminal bool) {
	t.Helper()
	old := initInputIsTerminal
	initInputIsTerminal = func(io.Reader) bool { return terminal }
	t.Cleanup(func() { initInputIsTerminal = old })
}

func threadLookup(t *testing.T, provider string, err error) *[]string {
	t.Helper()
	importAsPerson(t, false)
	var asked []string
	old, oldOffer := initThreadProvider, detectNewThreadOffer
	initThreadProvider = func(_ context.Context, _ func(string) (string, error), thread string) (string, error) {
		asked = append(asked, thread)
		return provider, err
	}
	detectNewThreadOffer = func(context.Context, string, func(string) (string, error)) *newThreadOffer {
		t.Error("the short path asked BB for a takeover offer")
		return nil
	}
	t.Cleanup(func() { initThreadProvider, detectNewThreadOffer = old, oldOffer })
	return &asked
}

type typedLines struct{ lines []string }

func (r *typedLines) Read(b []byte) (int, error) {
	if len(r.lines) == 0 {
		return 0, io.EOF
	}
	n := copy(b, r.lines[0]+"\n")
	r.lines = r.lines[1:]
	return n, nil
}

func (f setupFixture) typed(t *testing.T, args []string, answers ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := setupLoop(env{context.Background(), &out, &errOut}, args, &typedLines{answers}, f.lookPath)
	return code, out.String(), errOut.String()
}

func (f setupFixture) shortArgs() []string {
	return []string{"--project", f.project, "--directory", f.destination}
}

func lines(s ...string) string { return strings.Join(s, "\n") + "\n" }

func wroteNothing(t *testing.T, f setupFixture) {
	t.Helper()
	if _, err := os.Stat(f.destination); !os.IsNotExist(err) {
		t.Fatalf("wrote %s", f.destination)
	}
}

func TestInitShortWizardAsksFourThingsAndConfirmsByName(t *testing.T) {
	onTerminal(t, true)
	f := newSetupFixture(t)
	code, out, errOut := f.typed(t, f.shortArgs(), "", "", "Add a fictional README. Done when it is committed.", "", "7", "claude", "maybe", "", "project")
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, errOut)
	}
	cfg, err := config.Load(filepath.Join(f.destination, config.FileName))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Loop.Name != "project" || cfg.Loop.Adapter != "claude" || !cfg.Loop.PromptGoal || cfg.FallbackSet != nil {
		t.Fatalf("defaults: %+v", cfg.Loop)
	}
	for _, want := range []string{"Four questions:", ") Claude Code, a new headless session", "Agent (number or name) []", "! task must not be empty", "! choose a number from 1 to", "Defaults used: the agent's current login; the model its CLI is configured with; no other routes; a goal recorded from the task; a check every", "! answer yes or no", "To create this setup, type its name, project"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
	for _, legacy := range []string{"Project directory", "Primary quota pool label", "Model and effort policy", "Next fallback agent", "Check interval"} {
		if strings.Contains(out, legacy) {
			t.Fatalf("short wizard asked %q", legacy)
		}
	}
}

func TestInitShortWizardWritesNothingWithoutTheName(t *testing.T) {
	onTerminal(t, true)
	for name, answers := range map[string][]string{
		"no":                            {"", "Fictional task, done when checked.", "2", "", "no"},
		"yes":                           {"", "Fictional task, done when checked.", "2", "", "yes"},
		"blank":                         {"", "Fictional task, done when checked.", "2", "", ""},
		"end of input":                  {"", "Fictional task, done when checked.", "2", ""},
		"only a yes to the permissions": {"", "Fictional task, done when checked.", "2", "yes"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSetupFixture(t)
			code, out, _ := f.typed(t, f.shortArgs(), answers...)
			if code == 0 {
				t.Fatalf("created without the name:\n%s", out)
			}
			wroteNothing(t, f)
		})
	}
}

func TestInitShortWizardRefusesTypedAheadAnswers(t *testing.T) {
	onTerminal(t, true)
	threadLookup(t, "claude-code", nil)
	for name, input := range map[string]string{
		"old bb script with a takeover yes": lines("example-loop", "PROJECT", "", "Fictional task, done when checked.", "yes", "bb", "thr_example01", "claude-code", "", "", "", "yes", "", "", "", "", "", "", "", "", "", ""),
		"old headless script":               lines("first-loop", "PROJECT", "", "Fictional task, done when checked.", "", "claude", "", "", "", "", "", "", "", "", "", "", ""),
		"old script with a yes":             lines("first-loop", "PROJECT", "", "Fictional task.", "yes", "codex", "", "", "", "", "", "", "", "", "", "", "yes"),
		"every answer valid, then the name": lines("example-loop", "Fictional task, done when checked.", "2", "example-loop"),
	} {
		t.Run(name, func(t *testing.T) {
			f := newSetupFixture(t)
			code, out, errOut := f.run(t, f.shortArgs(), strings.ReplaceAll(input, "PROJECT", f.project))
			if code == 0 {
				t.Fatalf("typed-ahead answers created a setup:\n%s", out)
			}
			wroteNothing(t, f)
			if strings.Contains(out+errOut, "Created private setup") {
				t.Fatalf("claimed a setup:\n%s", out)
			}
		})
	}
}

func TestInitShortWizardStopsWhenARefusedAnswerHasMoreInputBehindIt(t *testing.T) {
	onTerminal(t, true)
	f := newSetupFixture(t)
	code, out, errOut := f.run(t, f.shortArgs(), lines("Example Loop", "Fictional task.", "2", "project"))
	if code == 0 || !strings.Contains(errOut, "more input was already waiting") || strings.Contains(out, "  ! name") {
		t.Fatalf("%d %s %s", code, out, errOut)
	}
	wroteNothing(t, f)
}

func TestInitShortWizardReadsTheThreadProviderFromBB(t *testing.T) {
	onTerminal(t, true)
	asked := threadLookup(t, "codex", nil)
	f := newSetupFixture(t)
	code, out, errOut := f.typed(t, f.shortArgs(), "example-thread-loop", "Fictional task, done when checked.", "bb", "", "thr_example01", "example-thread-loop")
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, errOut)
	}
	cfg, err := config.Load(filepath.Join(f.destination, config.FileName))
	if err != nil || cfg.Loop.BB.Thread != "thr_example01" || cfg.Loop.Provider != "codex" {
		t.Fatalf("thread: %v %+v", err, cfg.Loop)
	}
	if strings.Join(*asked, ",") != "thr_example01" || !strings.Contains(out, "BB found thread thr_example01 on codex") || strings.Contains(out, "provider label") {
		t.Fatalf("lookup %v:\n%s", *asked, out)
	}
	if !strings.Contains(out, "no other routes and no takeover by a new conversation") || strings.Contains(out, "the model its CLI") {
		t.Fatalf("bb defaults:\n%s", out)
	}
}

func TestInitShortWizardAsksAgainWhenBBCannotConfirmTheThread(t *testing.T) {
	onTerminal(t, true)
	asked := threadLookup(t, "", errors.New("fictional: unknown thread"))
	f := newSetupFixture(t)
	code, out, errOut := f.typed(t, f.shortArgs(), "example-thread-loop", "Fictional task.", "bb", "thr_typo", "", "thr_example02", "claude-code", "example-thread-loop")
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, errOut)
	}
	cfg, err := config.Load(filepath.Join(f.destination, config.FileName))
	if err != nil || cfg.Loop.BB.Thread != "thr_example02" || cfg.Loop.Provider != "claude-code" {
		t.Fatalf("thread: %v %+v", err, cfg.Loop)
	}
	if strings.Join(*asked, ",") != "thr_typo,thr_example02" || strings.Count(out, "BB could not confirm thread") != 2 {
		t.Fatalf("lookup %v:\n%s", *asked, out)
	}
}

func TestInitShortWizardAsksForAProjectOnlyWhenTheDirectoryIsNotOne(t *testing.T) {
	onTerminal(t, true)
	f := newSetupFixture(t)
	args := []string{"--project", f.root, "--directory", f.destination}
	code, out, errOut := f.typed(t, args, filepath.Join(f.root, "missing"), f.project, "", "Fictional task.", "2", "", "project")
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, errOut)
	}
	if strings.Count(out, "Project directory") != 2 || !strings.Contains(out, "git init, then git commit --allow-empty") {
		t.Fatalf("project question:\n%s", out)
	}
}

func TestInitShortWizardRefusesANameAlreadySetUp(t *testing.T) {
	onTerminal(t, true)
	f := newSetupFixture(t)
	home := filepath.Join(f.root, "home")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("AppData", filepath.Join(home, "AppData"))
	first := []string{"--project", f.project}
	if code, out, errOut := f.typed(t, first, "", "Fictional task.", "2", "", "project"); code != 0 {
		t.Fatalf("first: %d %s %s", code, out, errOut)
	}
	code, out, errOut := f.typed(t, first, "", "project-two", "Fictional task.", "2", "", "project-two")
	if code != 0 || !strings.Contains(out, "! a loop named project is already set up") {
		t.Fatalf("second: %d %s %s", code, out, errOut)
	}
	if strings.Index(out, "already set up") > strings.Index(out, "Defaults used") {
		t.Fatalf("clash found after the plan:\n%s", out)
	}
}

func TestInitShortWizardDefaultsLineFollowsTheFlags(t *testing.T) {
	onTerminal(t, true)
	f := newSetupFixture(t)
	args := append(f.shortArgs(), "--model", "example-model", "--fallback", "codex", "--interval", "10m", "--with-goal=false")
	code, out, errOut := f.typed(t, args, "", "Fictional task.", "claude", "", "project")
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, errOut)
	}
	line := out[strings.Index(out, "Defaults used:"):]
	line = line[:strings.Index(line, "\n")]
	if line != "Defaults used: the agent's current login. Change any of them with looptender init --advanced, or with the flags in looptender init -h." {
		t.Fatalf("defaults line: %q", line)
	}
}

func TestInitAdvancedOnATerminalAsksEveryQuestionAndTheAgent(t *testing.T) {
	onTerminal(t, true)
	f := newSetupFixture(t)
	code, out, errOut := f.typed(t, append(f.shortArgs(), "--advanced"), "example-loop", "", "", "Fictional task.", "", "", "codex", "", "", "", "", "", "", "", "", "", "", "", "")
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, errOut)
	}
	if !strings.Contains(out, "Primary quota pool label") || !strings.Contains(out, "! choose a number from 1 to") || strings.Contains(out, "To create this setup") {
		t.Fatalf("advanced:\n%s", out)
	}
	cfg, err := config.Load(filepath.Join(f.destination, config.FileName))
	if err != nil || cfg.Loop.Adapter != "codex" {
		t.Fatalf("agent: %v %+v", err, cfg.Loop)
	}
	if code, _, _ := f.run(t, append(f.args(), "--advanced"), ""); code != exitUsage {
		t.Fatal("--advanced accepted with --non-interactive")
	}
}

func TestInitPipedAnswersKeepTheFullQuestionList(t *testing.T) {
	onTerminal(t, false)
	f := newSetupFixture(t)
	input := lines("example-loop", f.project, "", "Fictional task.", "", "claude", "", "", "", "", "", "", "", "", "", "", "")
	code, out, errOut := f.run(t, []string{"--directory", f.destination}, input)
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, errOut)
	}
	if strings.Contains(out, "Four questions") || strings.Contains(out, "To create this setup") || !strings.Contains(out, "Agent [codex]") {
		t.Fatalf("piped answers left the full list:\n%s", out)
	}
	cfg, err := config.Load(filepath.Join(f.destination, config.FileName))
	if err != nil || cfg.Loop.Name != "example-loop" || cfg.Loop.Adapter != "claude" {
		t.Fatalf("piped: %v %+v", err, cfg.Loop)
	}
}

func TestInitPipedAnswersStopAtTheFirstBadOne(t *testing.T) {
	onTerminal(t, false)
	for name, c := range map[string]struct {
		input, want string
		asked       int
	}{
		"blank task":  {lines("example-loop", "PROJECT", "", "", "", "claude"), "task must not be empty", 4},
		"bad name":    {lines("Example Loop", "PROJECT", "", "Fictional task."), "name must be 1-64", 1},
		"unknown CLI": {lines("example-loop", "PROJECT", "", "Fictional task.", "", "nope"), "agent must be one of", 6},
		"no thread":   {lines("example-loop", "PROJECT", "", "Fictional task.", "", "bb", "", "claude-code"), "enter the thread ID", 7},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSetupFixture(t)
			code, out, errOut := f.run(t, []string{"--directory", f.destination}, strings.Replace(c.input, "PROJECT", f.project, 1))
			if code == 0 || !strings.Contains(errOut, c.want) || !strings.Contains(errOut, "no setup written") {
				t.Fatalf("%d %s", code, errOut)
			}
			if got := strings.Count(out, "]: "); got != c.asked {
				t.Fatalf("asked %d questions, want %d:\n%s", got, c.asked, out)
			}
			wroteNothing(t, f)
		})
	}
}

func TestInitShortWizardRefusesATaskInTwoLines(t *testing.T) {
	onTerminal(t, true)
	f := newSetupFixture(t)
	code, out, errOut := f.run(t, f.shortArgs(), lines("example-loop", "Add a fictional README.", "Done when it is committed."))
	if code == 0 || !strings.Contains(errOut, "more input arrived with the task") || !strings.Contains(errOut, "--task-file") {
		t.Fatalf("%d %s %s", code, out, errOut)
	}
	wroteNothing(t, f)
}

func TestInitShortWizardAsksAboutContextImportForABBThread(t *testing.T) {
	onTerminal(t, true)
	threadLookup(t, "codex", nil)
	importAsPerson(t, true)
	f := newSetupFixture(t)
	code, out, errOut := f.typed(t, f.shortArgs(), "example-thread-loop", "Fictional task, done when checked.", "bb", "", "thr_example01", "2", "example-thread-loop")
	if code != 0 || !strings.Contains(out, "Bring this conversation's context into project memory?") {
		t.Fatalf("%d %s %s", code, out, errOut)
	}
	importAsPerson(t, false)
	g := newSetupFixture(t)
	code, out, errOut = g.typed(t, g.shortArgs(), "example-thread-loop", "Fictional task, done when checked.", "bb", "", "thr_example01", "example-thread-loop")
	if code != 0 || strings.Contains(out, "Bring this conversation's context") {
		t.Fatalf("control: an agent session was asked: %d %s %s", code, out, errOut)
	}
}
