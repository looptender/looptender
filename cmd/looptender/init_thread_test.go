package main

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

const privateBBText = "fictional private text"

func lookupAnswers(t *testing.T, answers map[string]error) *[]string {
	t.Helper()
	asked := threadLookup(t, "", nil)
	initThreadProvider = func(_ context.Context, _ func(string) (string, error), thread string) (string, error) {
		*asked = append(*asked, thread)
		return "codex", answers[thread]
	}
	return asked
}

func savedThread(t *testing.T, f setupFixture) (string, string) {
	t.Helper()
	cfg, err := config.Load(filepath.Join(f.destination, config.FileName))
	if err != nil {
		t.Fatal(err)
	}
	return cfg.Loop.BB.Thread, cfg.Loop.Provider
}

func TestInitThreadFailureKinds(t *testing.T) {
	for name, c := range map[string]struct {
		out  string
		err  error
		want initThreadFailure
	}{
		"no such thread":         {`{"ok":false,"error":{"code":"thread_not_found","message":"` + privateBBText + `"}}`, errors.New("exit 1"), initThreadFailure{outcome: initThreadUnknown}},
		"another error code":     {`{"ok":false,"error":{"code":"error","message":"` + privateBBText + `"}}`, nil, initThreadFailure{exited: true}},
		"not found only in text": {`thread_not_found`, nil, initThreadFailure{exited: true}},
		"program missing":        {"", &exec.Error{Name: "bb", Err: exec.ErrNotFound}, initThreadFailure{outcome: initThreadCannotRun}},
		"timed out":              {"", context.DeadlineExceeded, initThreadFailure{outcome: initThreadNoAnswer}},
		"other failure":          {"", errors.New(privateBBText), initThreadFailure{}},
	} {
		t.Run(name, func(t *testing.T) {
			got := classifyInitThreadFailure([]byte(c.out), c.err)
			if got != c.want {
				t.Fatalf("got %+v, want %+v", got, c.want)
			}
			if strings.Contains(got.describe("thr_example01"), privateBBText) {
				t.Fatalf("printed bb's own text: %s", got.describe("thr_example01"))
			}
		})
	}
	for code, want := range map[int]initThreadOutcome{1: initThreadUnclear, 2: initThreadUnclear, 126: initThreadCannotRun, 127: initThreadCannotRun, 9009: initThreadCannotRun} {
		if got := initExitFailure(code); got.outcome != want || got.exit != code || !got.exited {
			t.Fatalf("exit %d: %+v", code, got)
		}
	}
}

func TestInitShortWizardTakesAThreadIDAtTheProviderQuestionAsTheThread(t *testing.T) {
	onTerminal(t, true)
	asked := lookupAnswers(t, map[string]error{"thr_example01": initExitFailure(127)})
	f := newSetupFixture(t)
	code, out, errOut := f.typed(t, f.shortArgs(), "example-thread-loop", "Fictional task.", "bb", "thr_example01", "thr_example02", "example-thread-loop")
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, errOut)
	}
	if thread, provider := savedThread(t, f); thread != "thr_example02" || provider != "codex" {
		t.Fatalf("saved %s on %s", thread, provider)
	}
	if strings.Join(*asked, ",") != "thr_example01,thr_example02" || !strings.Contains(out, "thr_example02 is a BB thread ID, not a provider label") {
		t.Fatalf("lookup %v:\n%s", *asked, out)
	}
}

func TestInitShortWizardNeverSavesAThreadIDAsTheProvider(t *testing.T) {
	onTerminal(t, true)
	f := newSetupFixture(t)
	failed := initExitFailure(127)
	lookupAnswers(t, map[string]error{"thr_example01": failed})
	code, out, errOut := f.typed(t, append(f.shortArgs(), "--thread", "thr_example01"), "example-thread-loop", "Fictional task.", "bb", "thr_example01", "")
	if code == 0 || strings.Count(out, "could not run (bb exit code 127)") != 2 || !strings.Contains(errOut, "no provider label was given; no setup written") {
		t.Fatalf("%d %s %s", code, out, errOut)
	}
	wroteNothing(t, f)
}

func TestInitShortWizardStopsAtAThreadIDTypedAheadAsTheProvider(t *testing.T) {
	onTerminal(t, true)
	asked := lookupAnswers(t, map[string]error{"thr_example01": initExitFailure(1)})
	f := newSetupFixture(t)
	code, out, errOut := f.typed(t, f.shortArgs(), "example-thread-loop", "Fictional task.", "bb", "thr_example01", "thr_example02\nexample-thread-loop")
	if code == 0 || !strings.Contains(errOut, "more input was already waiting") || len(*asked) != 1 {
		t.Fatalf("%d %v %s %s", code, *asked, out, errOut)
	}
	wroteNothing(t, f)
}

func TestInitConfirmsAnUnknownProviderLabelOnATerminal(t *testing.T) {
	onTerminal(t, true)
	for name, c := range map[string]struct {
		labels []string
		want   string
		warned int
	}{
		"known":           {[]string{"claude-code"}, "claude-code", 0},
		"bb acp provider": {[]string{"acp-example"}, "acp-example", 0},
		"repeated":        {[]string{"example-provider", "example-provider"}, "example-provider", 1},
		"corrected":       {[]string{"cluade-code", "claude-code"}, "claude-code", 1},
	} {
		t.Run(name, func(t *testing.T) {
			lookupAnswers(t, map[string]error{"thr_example01": initExitFailure(1)})
			f := newSetupFixture(t)
			answers := append([]string{"example-thread-loop", "Fictional task.", "bb", "thr_example01"}, c.labels...)
			code, out, errOut := f.typed(t, f.shortArgs(), append(answers, "example-thread-loop")...)
			if code != 0 {
				t.Fatalf("%d %s %s", code, out, errOut)
			}
			if _, provider := savedThread(t, f); provider != c.want || strings.Count(out, "does not know the provider label") != c.warned {
				t.Fatalf("provider %s:\n%s", provider, out)
			}
		})
	}
}

func TestInitAdvancedLooksUpAThreadIDGivenAsTheProvider(t *testing.T) {
	onTerminal(t, true)
	asked := lookupAnswers(t, nil)
	detectNewThreadOffer = func(context.Context, string, func(string) (string, error)) *newThreadOffer { return nil }
	f := newSetupFixture(t)
	answers := append([]string{"example-loop", "", "", "Fictional task.", "", "bb", "thr_example01", "thr_example02"}, make([]string, 20)...)
	code, out, errOut := f.typed(t, append(f.shortArgs(), "--advanced"), answers...)
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, errOut)
	}
	if thread, provider := savedThread(t, f); thread != "thr_example02" || provider != "codex" || len(*asked) != 1 {
		t.Fatalf("saved %s on %s after %v", thread, provider, *asked)
	}
}

func TestInitScriptedThreadIDAsTheProviderIsRefused(t *testing.T) {
	onTerminal(t, false)
	asked := lookupAnswers(t, nil)
	f := newSetupFixture(t)
	piped := lines("example-loop", f.project, "", "Fictional task.", "", "bb", "thr_example01", "thr_example01")
	code, out, errOut := f.run(t, []string{"--directory", f.destination}, piped)
	if code == 0 || !strings.Contains(errOut, "thr_example01 is a BB thread ID, not a provider label") || !strings.Contains(errOut, "no setup written") {
		t.Fatalf("piped: %d %s %s", code, out, errOut)
	}
	wroteNothing(t, f)
	flags := []string{"--non-interactive", "--name", "example-loop", "--agent", "bb", "--project", f.project, "--directory", f.destination, "--task", "Fictional task.", "--thread", "thr_example01", "--provider"}
	code, out, errOut = f.run(t, append(flags, "thr_example01"), "")
	if code != exitUsage || !strings.Contains(errOut, "--provider: thr_example01 is a BB thread ID") {
		t.Fatalf("flag: %d %s %s", code, out, errOut)
	}
	wroteNothing(t, f)
	if len(*asked) != 0 {
		t.Fatalf("scripted input asked BB: %v", *asked)
	}
	if code, out, errOut = f.run(t, append(flags, "example-provider"), ""); code != 0 {
		t.Fatalf("control: a script's own label: %d %s %s", code, out, errOut)
	}
}
