package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
)

const (
	pickerWords  = "FICTIONAL-PRIVATE-WORDS"
	pickerFirst  = "claude-code:0aaaaaaa-1111-4222-8333-444444444444"
	pickerSecond = "codex:fictional-example"
)

func pickerLine(harness, id string, tier, seq int, typ string, at time.Time, data string) string {
	if data == "" {
		data = "{}"
	}
	return fmt.Sprintf(`{"protocol":1,"id":"01JD0000000000000000000000","type":%q,"time":%q,"tier":%d,"harness":{"name":%q},"session":{"id":%q,"seq":%d,"machine":"example-machine","cwd":"~/%s","title":%q},"data":%s}`+"\n",
		typ, at.UTC().Format(time.RFC3339), tier, harness, id, seq, pickerWords, pickerWords, data)
}

func pickerFile(t *testing.T, extra ...string) string {
	t.Helper()
	now := time.Now()
	harness, id, _ := strings.Cut(pickerFirst, ":")
	lines := []string{
		pickerLine(harness, id, 0, 0, "session.started", now.Add(-2*time.Minute), ""),
		pickerLine(harness, id, 0, 1, "turn.started", now.Add(-time.Minute), ""),
		pickerLine("codex", "fictional-example", 0, 0, "session.started", now.Add(-5*time.Minute), ""),
		pickerLine("codex", "fictional-example", 0, 1, "turn.started", now.Add(-4*time.Minute), ""),
		pickerLine("codex", "fictional-example", 0, 2, "turn.ended", now.Add(-3*time.Minute), `{"reason":"stop"}`),
	}
	path := filepath.Join(t.TempDir(), "events.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(append(lines, extra...), "")), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func runPicker(t *testing.T, events, input string) (code int, dir, out string) {
	t.Helper()
	dir = filepath.Join(t.TempDir(), "setup")
	var stdout, stderr bytes.Buffer
	e := env{ctx: context.Background(), stdout: &stdout, stderr: &stderr}
	args := []string{"--agent", "sessionpipe", "--directory", dir}
	if events != "" {
		args = append(args, "--events-file", events)
	}
	code = setupLoop(e, args, strings.NewReader(input), noCLI)
	return code, dir, stdout.String() + stderr.String()
}

func TestInitSessionpipePickerListsAndTakesANumber(t *testing.T) {
	events := pickerFile(t)
	code, dir, out := runPicker(t, events, "2\n\n")
	if code != exitOK {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	for _, want := range []string{"   1. " + pickerFirst + "  working  last seen ", "   2. " + pickerSecond + "  idle  last seen ", "Session, a number above or <harness>:<id>"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	for _, text := range []string{pickerWords, "example-machine"} {
		if strings.Contains(out, text) {
			t.Errorf("output holds %q:\n%s", text, out)
		}
	}
	cfg, err := config.Load(filepath.Join(dir, config.FileName))
	if err != nil || cfg.Loop.Agent.Sessionpipe.Session != pickerSecond || cfg.Loop.Agent.Sessionpipe.EventsFile != events {
		t.Fatalf("%v %+v", err, cfg)
	}
	saved, err := os.ReadFile(filepath.Join(dir, config.FileName))
	if err != nil || strings.Contains(string(saved), pickerWords) {
		t.Fatalf("the saved configuration: %v\n%s", err, saved)
	}
}

func TestInitSessionpipePickerStillTakesATypedSession(t *testing.T) {
	code, dir, out := runPicker(t, pickerFile(t), spSession+"\n\n")
	if code != exitOK {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	if cfg, err := config.Load(filepath.Join(dir, config.FileName)); err != nil || cfg.Loop.Agent.Sessionpipe.Session != spSession {
		t.Fatalf("%v %+v", err, cfg)
	}
}

func TestInitSessionpipePickerListsNothingAboveTierZero(t *testing.T) {
	events := pickerFile(t, pickerLine("codex", "fictional-example", 1, 3, "session.heartbeat", time.Now(), ""))
	code, dir, out := runPicker(t, events, "1\n\n")
	if code == exitOK {
		t.Fatalf("a number was taken with no list:\n%s", out)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Error("a setup was written")
	}
	if !strings.Contains(out, "No sessions are listed: ") || !strings.Contains(out, "above tier 0") {
		t.Errorf("output does not say why nothing is listed:\n%s", out)
	}
	for _, text := range []string{pickerFirst, pickerSecond, "fictional-example", "working", "last seen", "a number above", pickerWords} {
		if strings.Contains(out, text) {
			t.Errorf("output holds %q from a file with a line above tier 0:\n%s", text, out)
		}
	}
	code, dir, out = runPicker(t, events, spSession+"\n\n")
	if code != exitOK {
		t.Fatalf("a typed session was refused: exit %d\n%s", code, out)
	}
	if cfg, err := config.Load(filepath.Join(dir, config.FileName)); err != nil || cfg.Loop.Agent.Sessionpipe.Session != spSession {
		t.Fatalf("%v %+v", err, cfg)
	}
}

func TestInitSessionpipePickerRefusesANumberNotInTheList(t *testing.T) {
	for _, input := range []string{"3\n\n", "0\n\n", "-1\n\n"} {
		code, dir, out := runPicker(t, pickerFile(t), input)
		if code == exitOK {
			t.Errorf("%q: accepted:\n%s", input, out)
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("%q: a setup was written", input)
		}
	}
}

func TestInitSessionpipePickerNeedsAnEventsFile(t *testing.T) {
	code, _, out := runPicker(t, "", spSession+"\n\n\n")
	if code != exitOK {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	if !strings.Contains(out, "To pick the session from a list, run this again with --events-file") || strings.Contains(out, "a number above") {
		t.Errorf("output:\n%s", out)
	}
	missing := filepath.Join(t.TempDir(), "missing.jsonl")
	code, _, out = runPicker(t, missing, spSession+"\n\n")
	if code != exitOK || !strings.Contains(out, "No sessions are listed: the sessionpipe events file cannot be read") || strings.Contains(out, missing+":") {
		t.Fatalf("a file that is not there yet: exit %d\n%s", code, out)
	}
}

func TestInitSessionpipeNonInteractiveListsNothing(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "setup")
	var out, errOut bytes.Buffer
	e := env{ctx: context.Background(), stdout: &out, stderr: &errOut}
	code := setupLoop(e, []string{"--non-interactive", "--agent", "sessionpipe", "--session", spSession, "--events-file", pickerFile(t), "--directory", dir}, strings.NewReader(""), noCLI)
	if code != exitOK || strings.Contains(out.String(), "Sessions in the events file") || strings.Contains(out.String(), pickerSecond) {
		t.Fatalf("exit %d:\n%s%s", code, out.String(), errOut.String())
	}
}
