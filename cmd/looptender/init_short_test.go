package main

import (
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
	var asked []string
	old, oldOffer := initThreadProvider, detectNewThreadOffer
	initThreadProvider = func(_ context.Context, _ func(string) (string, error), thread string) (string, error) {
		asked = append(asked, thread)
		return provider, err
	}
	detectNewThreadOffer = func(context.Context, string, func(string) (string, error)) *newThreadOffer { return nil }
	t.Cleanup(func() { initThreadProvider, detectNewThreadOffer = old, oldOffer })
	return &asked
}

func (f setupFixture) shortArgs() []string {
	return []string{"--project", f.project, "--directory", f.destination}
}

func lines(s ...string) string { return strings.Join(s, "\n") + "\n" }

func TestInitShortWizardAsksFourThingsAndConfirms(t *testing.T) {
	onTerminal(t, true)
	f := newSetupFixture(t)
	code, out, errOut := f.run(t, f.shortArgs(), lines("", "", "Add a fictional README. Done when it is committed.", "", "7", "claude", "maybe", "yes"))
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
	for _, want := range []string{"Four questions at most", ") Claude Code, a new headless session", "Agent (number or name) []", "! task must not be empty", "! choose a number from 1 to", "Defaults used:", "looptender init --advanced", "! Answer yes or no."} {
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

func TestInitShortWizardWritesNothingUnlessConfirmed(t *testing.T) {
	onTerminal(t, true)
	for name, input := range map[string]string{
		"no":                        lines("", "Fictional task, done when checked.", "2", "no"),
		"end of input":              lines("", "Fictional task, done when checked.", "2"),
		"seventeen legacy answers":  lines("first-loop", "", "", "Fictional task, done when checked.", "", "claude", "", "", "", "", "", "", "", "", "", "", ""),
		"legacy answers with a yes": lines("first-loop", "", "", "Fictional task.", "yes", "codex", "", "", "", "", "", "", "", "", "", "", ""),
	} {
		t.Run(name, func(t *testing.T) {
			f := newSetupFixture(t)
			code, out, _ := f.run(t, f.shortArgs(), input)
			if code == 0 {
				t.Fatalf("created without a yes:\n%s", out)
			}
			if _, err := os.Stat(f.destination); !os.IsNotExist(err) {
				t.Fatalf("wrote %s", f.destination)
			}
		})
	}
}

func TestInitShortWizardReadsTheThreadProviderFromBB(t *testing.T) {
	onTerminal(t, true)
	asked := threadLookup(t, "codex", nil)
	f := newSetupFixture(t)
	code, out, errOut := f.run(t, f.shortArgs(), lines("example-thread-loop", "Fictional task, done when checked.", "bb", "", "thr_example01", "yes"))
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
}

func TestInitShortWizardAsksAgainWhenBBCannotConfirmTheThread(t *testing.T) {
	onTerminal(t, true)
	asked := threadLookup(t, "", errors.New("fictional: unknown thread"))
	f := newSetupFixture(t)
	code, out, errOut := f.run(t, f.shortArgs(), lines("example-thread-loop", "Fictional task.", "bb", "thr_typo", "", "thr_example02", "claude-code", "yes"))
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
	code, out, errOut := f.run(t, args, lines(filepath.Join(f.root, "missing"), f.project, "", "Fictional task.", "2", "yes"))
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, errOut)
	}
	if strings.Count(out, "Project directory") != 2 || !strings.Contains(out, "git init, then git commit --allow-empty") {
		t.Fatalf("project question:\n%s", out)
	}
}

func TestInitAdvancedOnATerminalAsksEveryQuestionAndTheAgent(t *testing.T) {
	onTerminal(t, true)
	f := newSetupFixture(t)
	input := lines("example-loop", "", "", "Fictional task.", "", "", "codex", "", "", "", "", "", "", "", "", "", "", "", "")
	code, out, errOut := f.run(t, append(f.shortArgs(), "--advanced"), input)
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, errOut)
	}
	if !strings.Contains(out, "Primary quota pool label") || !strings.Contains(out, "! choose a number from 1 to") || strings.Contains(out, "Create this setup?") {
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
	if strings.Contains(out, "Four questions") || strings.Contains(out, "Create this setup?") || !strings.Contains(out, "Agent [codex]") {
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
			if _, err := os.Stat(f.destination); !os.IsNotExist(err) {
				t.Fatal("wrote setup")
			}
		})
	}
}
