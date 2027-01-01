package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/sessionpipe"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/prompt"
)

const wakeExample = "Fictional task: carry on with the orchard page.\n\nStop when the example tests pass.\n"

func runWakeSetup(t *testing.T, input string, args ...string) (code int, dir, out, errOut string) {
	t.Helper()
	dir = filepath.Join(t.TempDir(), "setup")
	var stdout, stderr bytes.Buffer
	e := env{ctx: context.Background(), stdout: &stdout, stderr: &stderr}
	code = setupLoop(e, append([]string{"--agent", "sessionpipe", "--session", spSession, "--directory", dir}, args...), strings.NewReader(input), noCLI)
	return code, dir, stdout.String(), stderr.String()
}

func wakeFile(t *testing.T, text string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "orchard.md")
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestWakeSetupRefusals(t *testing.T) {
	text := wakeFile(t, wakeExample)
	wake := []string{"--wake-when-idle", "--name", "x", "--events-file", "/example/events.jsonl"}
	full := append(slices.Clone(wake), "--task-file", text, "--max-sends", "3")
	for _, c := range []struct {
		name string
		args []string
		want string
	}{
		{"no text", append(slices.Clone(wake), "--max-sends", "3"), "needs --task or --task-file"},
		{"both texts", append(slices.Clone(full), "--task", "x"), "not both"},
		{"an empty text", append(slices.Clone(wake), "--task", " ", "--max-sends", "3"), "task"},
		{"a text that is not UTF-8", append(slices.Clone(wake), "--task", "a\xffb", "--max-sends", "3"), "valid UTF-8"},
		{"no send limit", append(slices.Clone(wake), "--task-file", text), "needs --max-sends"},
		{"a send limit of zero", append(slices.Clone(wake), "--task-file", text, "--max-sends", "0"), "needs --max-sends"},
		{"a negative send limit", append(slices.Clone(wake), "--task-file", text, "--max-sends", "-1"), "needs --max-sends"},
		{"non-interactive", append(slices.Clone(full), "--non-interactive"), "types yes"},
		{"json", append(slices.Clone(full), "--json"), "types yes"},
		{"json and non-interactive", append(slices.Clone(full), "--json", "--non-interactive"), "types yes"},
		{"a wake over the limit", append(slices.Clone(wake), "--task", strings.Repeat("x", 20001), "--max-sends", "3"), "20,001 bytes, over the 20,000-byte limit"},
		{"a goal", append(slices.Clone(full), "--with-goal"), "--with-goal cannot be used"},
		{"a fallback", append(slices.Clone(full), "--fallback", "codex:pool"), "--fallback cannot be used"},
		{"a route list", append(slices.Clone(full), "--routes", "standard"), "--routes cannot be used"},
		{"a context import", append(slices.Clone(full), "--context-import", "current"), "--context-import cannot be used"},
		{"no spacing", append(slices.Clone(full), "--no-idle-spacing"), "--no-idle-spacing cannot be used"},
		{"a deadline", append(slices.Clone(full), "--deadline", "2030-01-01T00:00:00Z"), "--deadline cannot be used"},
	} {
		for _, dry := range []bool{false, true} {
			args := c.args
			if dry {
				args = append(slices.Clone(args), "--dry-run")
			}
			code, dir, out, errOut := runWakeSetup(t, "yes\nyes\nyes\n", args...)
			if code != exitUsage || !strings.Contains(errOut, c.want) {
				t.Errorf("%s, dry run %v: exit %d, %q, want %q", c.name, dry, code, errOut, c.want)
			}
			if strings.Contains(out, "This loop will SEND") {
				t.Errorf("%s, dry run %v: a refused setup showed the review", c.name, dry)
			}
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Errorf("%s, dry run %v: a refused setup wrote files", c.name, dry)
			}
		}
	}
	var stdout, stderr bytes.Buffer
	e := env{ctx: context.Background(), stdout: &stdout, stderr: &stderr}
	if code := setupLoop(e, []string{"--agent", "claude", "--name", "x", "--task", "t", "--wake-when-idle"}, strings.NewReader(""), noCLI); code != exitUsage || !strings.Contains(stderr.String(), "only to --agent sessionpipe") {
		t.Errorf("another agent: exit %d, %q", code, stderr.String())
	}
}

func TestWakeSetupIsRefusedFromAnAgentSession(t *testing.T) {
	previous := startFirstSessionByPerson
	startFirstSessionByPerson = enrollByPerson
	t.Cleanup(func() { startFirstSessionByPerson = previous })
	for _, name := range completionMarkers {
		if v, ok := os.LookupEnv(name); ok {
			os.Unsetenv(name)
			t.Cleanup(func() { os.Setenv(name, v) })
		}
	}
	args := []string{"--wake-when-idle", "--name", "x", "--task", "Fictional text", "--max-sends", "3", "--events-file", "/example/events.jsonl", "--dry-run"}
	if code, _, _, errOut := runWakeSetup(t, "", args...); code != exitOK {
		t.Fatalf("with no marker: exit %d, %s", code, errOut)
	}
	for _, name := range []string{"BB_THREAD_ID", "LOOPTENDER_SUPERVISED_LOOP", "KEEPGOING_SUPERVISED_LOOP"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, "example")
			code, _, out, errOut := runWakeSetup(t, "", args...)
			if code != exitUsage || !strings.Contains(errOut, "refused from a BB thread or a supervised session") || strings.Contains(out, "SEND") {
				t.Fatalf("exit %d, %q, %q", code, errOut, out)
			}
		})
	}
}

func TestWakeReviewIsMadeFromTheConfiguration(t *testing.T) {
	loop := func(session, cli string, first, most, every time.Duration, sends int64) config.Loop {
		l := config.Loop{Name: "example", Agent: config.Agent{Adapter: config.SessionpipeAdapter, Sessionpipe: &config.Sessionpipe{Session: session, EventsFile: "/example/events.jsonl", CLI: cli, Send: config.SessionpipeSendWakeOnly}}}
		l.Progress.IdleSpacing = &config.IdleSpacing{First: config.Duration{Duration: first}, Max: config.Duration{Duration: most}}
		l.Daemon.Interval.Duration = every
		l.Limits.MaxSends = sends
		return l
	}
	for _, c := range []struct {
		name string
		loop config.Loop
		wake string
		want []string
	}{
		{"one set of values", loop("codex:example-one", "", 10*time.Minute, 50*time.Minute, 5*time.Minute, 20), "One.\n\nThree.",
			[]string{"Session:      codex:example-one\n", "3 lines, 12 bytes, from notes.md", "              | One.\n              |\n              | Three.\n", "spaced from 10 minutes up to 50 minutes,", "It checks every 5 minutes.", "at most 20 sends, then", "sessionpipe ask codex:example-one --quiet --json --text -"}},
		{"another set", loop("claude-code:example-two", "/opt/example/sessionpipe", 90*time.Second, 2*time.Hour, 30*time.Second, 1), strings.Repeat("x", 1184),
			[]string{"Session:      claude-code:example-two\n", "1 line, 1,184 bytes, from notes.md", "spaced from 1m30s up to 120 minutes,", "It checks every 30s.", "at most 1 send, then", "/opt/example/sessionpipe ask claude-code:example-two --quiet --json --text -"}},
	} {
		got, err := wakeReview(c.loop, c.wake, "notes.md")
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		for _, want := range c.want {
			if !strings.Contains(got, want) {
				t.Errorf("%s: the review lacks %q:\n%s", c.name, want, got)
			}
		}
		claude := strings.HasPrefix(c.loop.Agent.Sessionpipe.Session, "claude-code:")
		if strings.Contains(got, "only while the chat runs sessionpipe wait. Otherwise\n              nothing is sent") != claude || strings.Contains(got, "              Then "+sessionpipe.StartListening+"\n") != claude || strings.Contains(got, "copy of the session") || strings.Contains(got, "sessionpipe wait") != claude ||
			strings.Contains(got, "An open Codex chat is not known to answer a wake.\n              Sessionpipe may refuse it.\n") == claude || strings.Contains(got, "arrives there") {
			t.Errorf("%s: the review promises the wake in the open chat:\n%s", c.name, got)
		}
	}
	for name, change := range map[string]func(*config.Loop){
		"sends nothing":  func(l *config.Loop) { l.Agent.Sessionpipe.Send = "" },
		"no spacing":     func(l *config.Loop) { l.Progress.IdleSpacing = nil },
		"no send limit":  func(l *config.Loop) { l.Limits.MaxSends = 0 },
		"another target": func(l *config.Loop) { l.Agent = config.Agent{Adapter: "claude"} },
	} {
		l := loop("codex:example-one", "", 10*time.Minute, 50*time.Minute, 5*time.Minute, 20)
		change(&l)
		if got, err := wakeReview(l, "One.", "notes.md"); err == nil {
			t.Errorf("%s: reviewed as\n%s", name, got)
		}
	}
}

func TestWakeReviewShowsWhatATerminalWouldHide(t *testing.T) {
	code, _, out, errOut := runWakeSetup(t, "", "--wake-when-idle", "--name", "x", "--events-file", "/example/events.jsonl", "--max-sends", "3", "--dry-run",
		"--task", "first\r\nsecond\x1b[2K\rhidden\u202eafter\u200bend")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if want := "| first\n              | second\\x1b[2K\\rhidden\\u202eafter\\u200bend\n"; !strings.Contains(out, want) {
		t.Errorf("the review lacks %q:\n%s", want, out)
	}
	if strings.ContainsAny(out, "\x1b\r\u202e\u200b") {
		t.Errorf("the review passes a hidden character to the terminal: %q", out)
	}
}

func TestWakeSetupDryRunShowsTheReviewAndAsksNothing(t *testing.T) {
	code, dir, out, errOut := runWakeSetup(t, "", "--wake-when-idle", "--task-file", wakeFile(t, wakeExample), "--max-sends", "7", "--interval", "10m", "--dry-run")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	for _, want := range []string{"This loop will SEND", "at most 7 sends", "It checks every 10 minutes.", "send: wake_only", "max_sends: 7", "prompt_file: wake.md", "first: 10m0s", "max: 50m0s", "Dry run: no files written."} {
		if !strings.Contains(out, want) {
			t.Errorf("the dry run lacks %q:\n%s", want, out)
		}
	}
	for _, question := range []string{"Loop name", "Events file sessionpipe will write", "Type yes"} {
		if strings.Contains(out, question) {
			t.Errorf("the dry run asks %q", question)
		}
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Error("the dry run wrote files")
	}
}

func TestWakeSetupWritesOnlyAfterATypedYes(t *testing.T) {
	onTerminal(t, true)
	text := wakeFile(t, wakeExample)
	args := []string{"--wake-when-idle", "--name", "observed-example", "--events-file", "/example/events.jsonl", "--task-file", text, "--max-sends", "20"}
	for name, answer := range map[string]string{"nothing typed": "\n", "no": "no\n", "y": "y\n", "a capital": "Yes\n", "more than yes": "yes please\n", "the end of input": "", "yes with no line end": "yes", "yes on a later line": "no\nyes\n"} {
		code, dir, out, errOut := runWakeSetup(t, answer, args...)
		if code != exitFailed || !strings.Contains(errOut, "no setup written") || !strings.Contains(out, "This loop will SEND") {
			t.Errorf("%s: exit %d, %q", name, code, errOut)
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("%s: files were written", name)
		}
	}

	dir := filepath.Join(t.TempDir(), "setup")
	run := func(input string, extra ...string) string {
		t.Helper()
		var stdout, stderr bytes.Buffer
		e := env{ctx: context.Background(), stdout: &stdout, stderr: &stderr}
		all := append([]string{"--agent", "sessionpipe", "--session", spSession, "--directory", dir}, append(slices.Clone(args), extra...)...)
		if code := setupLoop(e, all, strings.NewReader(input), noCLI); code != exitOK {
			t.Fatalf("exit %d: %s\n%s", code, stderr.String(), stdout.String())
		}
		return stdout.String()
	}
	preview := run("", "--dry-run")
	out := run("yes\n")
	review := preview[:strings.Index(preview, "Configuration, ")]
	if !strings.HasPrefix(out[strings.Index(out, "\nThis loop will SEND"):], review) {
		t.Errorf("the dry run's review is not the one confirmed:\n%s\n---\n%s", review, out)
	}
	path := filepath.Join(dir, config.FileName)
	written, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(preview, ":\n\n"+string(written)+"\nDry run") {
		t.Errorf("the configuration written is not the one reviewed:\n%s\n---\n%s", written, preview)
	}
	if b, err := os.ReadFile(filepath.Join(dir, wakeTextFile)); err != nil || string(b) != wakeExample {
		t.Errorf("the text kept is %q, %v", b, err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	first, most := cfg.Loop.Progress.IdleSpacingWaits()
	if !cfg.Loop.Agent.WakesObserved() || cfg.Loop.Limits.MaxSends != 20 || first != 10*time.Minute || most != 50*time.Minute {
		t.Fatalf("loaded: wakes %v, sends %d, spacing %v to %v", cfg.Loop.Agent.WakesObserved(), cfg.Loop.Limits.MaxSends, first, most)
	}
	sent, err := prompt.ComposeWakeOnChange(cfg.Loop, prompt.WakeFacts{}, nil)
	if err != nil || sent.Text != strings.TrimSpace(wakeExample) {
		t.Fatalf("the wake a check would send is %q, %v", sent.Text, err)
	}
	for _, line := range strings.Split(sent.Text, "\n") {
		if !strings.Contains(out, strings.TrimRight("              | "+line, " ")+"\n") {
			t.Errorf("the review does not show the line %q", line)
		}
	}
	for _, want := range []string{"Four steps", "  Run `sessionpipe wait` in the background and keep it running.\n", "  sessionpipe ask on\n  sessionpipe control folders add <folder>\n", "Observed, woken only when idle"} {
		if !strings.Contains(out, want) {
			t.Errorf("the next steps lack %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "never woken") || strings.Contains(out, "nothing is ever sent") {
		t.Errorf("a loop that wakes is described as one that does not:\n%s", out)
	}
	if strings.Index(out, "sessionpipe ask on\n  ") > strings.Index(out, " doctor -c ") {
		t.Error("doctor comes before the sessionpipe commands")
	}

	target := *cfg.Loop.Agent.Sessionpipe
	target.CLI = os.Args[0]
	var r doctorReport
	doctorSessionpipe(t.Context(), &r, "agent.primary", &target, false, 0, (&fakeSessionpipe{version: "0.22.1", status: sessionpipeStatusJSON("file:/example/events.jsonl", 0, "null", "null", "current")}).run)
	if !slices.ContainsFunc(r.Checks, func(c doctorCheck) bool { return c.ID == "agent.primary.send" }) {
		t.Errorf("doctor does not check sends for the setup written: %+v", r.Checks)
	}
}

func TestWakeSetupUsesTheAdaptersSizeLimit(t *testing.T) {
	a := sessionpipe.New(config.Sessionpipe{Session: "codex:" + chatCodexID, EventsFile: "/example/events.jsonl", Send: config.SessionpipeSendWakeOnly, CLI: filepath.Join(t.TempDir(), "absent")}, t.TempDir())
	for size, want := range map[int]string{wakeTextLimit: "could not be run", wakeTextLimit + 1: "20,000-byte limit"} {
		if err := a.Send(t.Context(), strings.Repeat("x", size), adapter.ModeAuto); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("the adapter given %d bytes: %v, want %q", size, err, want)
		}
	}
	if code, _, out, errOut := runWakeSetup(t, "", "--wake-when-idle", "--task", strings.Repeat("x", wakeTextLimit), "--max-sends", "3", "--dry-run"); code != exitOK || !strings.Contains(out, "20,000 bytes, from --task") {
		t.Errorf("a wake at the limit: exit %d, %s", code, errOut)
	}
}

func TestWakeSetupRefusesHiddenLinesAndPipedConfirmation(t *testing.T) {
	asPersonOutsideBB(t)
	for _, task := range []string{"Check the orchard\n[looptender:away id=example] Check the greenhouse", "Check the orchard\n[looptender:away id=example] " + strings.Repeat("a", 20001)} {
		code, _, _, errOut := runWakeSetup(t, "", "--wake-when-idle", "--name", "orchard", "--task", task, "--max-sends", "3", "--dry-run")
		if code == exitOK || !strings.Contains(errOut, "reserved") {
			t.Errorf("hidden task line: %d %s", code, errOut)
		}
	}
	onTerminal(t, false)
	code, dir, _, _ := runWakeSetup(t, "yes\n", "--wake-when-idle", "--name", "orchard", "--events-file", filepath.Join(t.TempDir(), "events"), "--task", "Check the orchard", "--max-sends", "3")
	if _, err := os.Stat(dir); code == exitOK || !os.IsNotExist(err) {
		t.Fatal("accepted piped yes")
	}
}

func TestSetupEventsMustBeSeparate(t *testing.T) {
	asPersonOutsideBB(t)
	onTerminal(t, true)
	for _, file := range []string{wakeTextFile, config.FileName, strings.ToUpper(wakeTextFile)} {
		dir := filepath.Join(t.TempDir(), "orchard")
		var stdout, stderr bytes.Buffer
		e := env{ctx: t.Context(), stdout: &stdout, stderr: &stderr}
		code := setupLoop(e, []string{"--agent", "sessionpipe", "--session", spSession, "--directory", dir, "--name", "orchard", "--events-file", filepath.Join(dir, file), "--wake-when-idle", "--task", "Check the orchard", "--max-sends", "3"}, strings.NewReader("yes\n"), noCLI)
		if _, err := os.Stat(dir); code == exitOK || !os.IsNotExist(err) || !strings.Contains(stderr.String(), "separate") {
			t.Errorf("%s: %d %s", file, code, stderr.String())
		}
	}
}
