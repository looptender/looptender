//go:build unix

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/away"
)

func (f *awayFixture) line(t *testing.T, cfg string, args ...string) string {
	t.Helper()
	code, out, errs := f.cmd(append([]string{"away", "line", "-c", cfg}, args...)...)
	if code != exitOK || errs != "" {
		t.Fatalf("away line %v = %d %s %s", args, code, out, errs)
	}
	return out
}

func TestAwayLineSaysTheStateAtThatMoment(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	state := filepath.Join(f.awayDir, away.StateName)
	unknown := away.TurnUnknown + away.TurnUnknownMeans + "\n"
	if got := f.line(t, f.cfg, "--from", "person"); got != away.TurnNone {
		t.Fatalf("nobody away = %q", got)
	}
	f.afk(t, "--for", "2h")
	wake := awayWakeLine(f.loadConfig(t, f.cfg).Loop)
	if wake == "" {
		t.Fatal("the fixture's loop is not covered")
	}
	raw, err := os.ReadFile(state)
	if err != nil {
		t.Fatal(err)
	}
	for from, want := range map[string]string{"person": wake + away.TurnPersonWrote + "\n", "agent": wake, "looptender": wake} {
		if got := f.line(t, f.cfg, "--from", from); got != want {
			t.Fatalf("away on, from %s = %q, want %q", from, got, want)
		}
	}
	if got := f.line(t, f.cfg); got != wake {
		t.Fatalf("away on, starter not given = %q", got)
	}
	write(t, state, "{", 0o600)
	if got := f.line(t, f.cfg, "--from", "person"); got != unknown {
		t.Fatalf("unreadable = %q", got)
	}
	if _, out, _ := f.cmd("away", "status"); strings.Contains(out, "not away") || !strings.Contains(out, "away state unknown") {
		t.Fatalf("status of an unreadable record = %s", out)
	}
	write(t, state, string(raw), 0o600)
	awayNow = func() time.Time { return awayT0.Add(2 * time.Hour) }
	if got := f.line(t, f.cfg, "--from", "person"); got != away.TurnNone {
		t.Fatalf("past its end = %q", got)
	}
	if after, _ := os.ReadFile(state); string(after) != string(raw) {
		t.Fatal("reading the line wrote the away record")
	}
	awayNow = func() time.Time { return awayT0 }
	if code, _, errs := f.cmd("back"); code != exitOK {
		t.Fatal(errs)
	}
	if got := f.line(t, f.cfg, "--from", "person"); got != away.TurnNone {
		t.Fatalf("ended while the conversation ran = %q", got)
	}
}

func TestAwayLineForAnotherLoopsAbsence(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	other, _ := f.addLoop(t, "example-other")
	f.afk(t, "--scope", "loop:example-other")
	if got := f.line(t, f.cfg, "--from", "person"); got != away.TurnNone {
		t.Fatalf("a loop out of scope = %q", got)
	}
	if got := f.line(t, other, "--from", "person"); !strings.HasPrefix(got, "[looptender:away id="+f.record(t).ID+" ") || !strings.HasSuffix(got, away.TurnPersonWrote+"\n") {
		t.Fatalf("the loop in scope = %q", got)
	}
}

func TestAwayLineIsUnknownWhenTheLoopCannotBeMatched(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	f.afk(t)
	if err := os.Rename(f.repo, f.repo+"-moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(f.repo, f.repo); err != nil {
		t.Fatal(err)
	}
	if got := f.line(t, f.cfg, "--from", "person"); !strings.HasPrefix(got, away.TurnUnknown) {
		t.Fatalf("a repository that does not resolve = %q", got)
	}
	code, out, _ := f.cmd("away", "line", "-c", filepath.Join(f.dir, "missing.yaml"))
	if code != exitFailed || !strings.HasPrefix(out, away.TurnUnknown) {
		t.Fatalf("no configuration = %d %q", code, out)
	}
	if code, _, _ := f.cmd("away", "line", "-c", f.cfg, "--from", "somebody"); code != exitUsage {
		t.Fatalf("an unknown starter = %d", code)
	}
}

func TestDecisionWithoutAnAwayIDNamesTheAbsenceThatIsOn(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	mem, err := filepath.EvalSymlinks(f.cortexMemory(t, "example-app", f.repo))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("BB_THREAD_ID", "thr_example")
	state := filepath.Join(f.awayDir, away.StateName)
	decide := func(at time.Duration, text, loop string, extra ...string) string {
		t.Helper()
		code, out, errs := f.decideOut(t, at, append([]string{"--memory", mem, "--loop", loop, "--text", text}, extra...)...)
		if code != exitOK {
			t.Fatalf("%s = %d %s", text, code, errs)
		}
		return out
	}
	quiet := func(name, out string) {
		t.Helper()
		if strings.Contains(out, "away") || strings.Contains(out, "aw-") {
			t.Errorf("%s: a notice in %s", name, out)
		}
	}
	quiet("nobody away", decide(0, "Fictional choice one.", "example-loop"))
	f.afk(t, "--for", "3h")
	id := f.record(t).ID
	if out := decide(time.Hour, "Fictional choice two.", "example-loop"); !strings.Contains(out, id+" is on for this loop") || !strings.Contains(out, "--away "+id) {
		t.Errorf("away on: %s", out)
	}
	var doc struct {
		On      string `json:"awayOn"`
		Unknown bool   `json:"awayUnknown"`
	}
	if out := decide(time.Hour, "Fictional choice three.", "example-loop", "--json"); json.Unmarshal([]byte(out), &doc) != nil || doc.On != id || doc.Unknown {
		t.Errorf("away on, JSON: %s", out)
	}
	if out := decide(time.Hour, "Fictional choice four.", "example-loop", "--away", id); strings.Contains(out, "without its id") {
		t.Errorf("with the id: %s", out)
	}
	quiet("another loop", decide(time.Hour, "Fictional choice five.", "example-stranger"))
	quiet("past its end", decide(4*time.Hour, "Fictional choice six.", "example-loop"))
	raw, _ := os.ReadFile(state)
	write(t, state, "{", 0o600)
	if out := decide(time.Hour, "Fictional choice seven.", "example-loop"); !strings.Contains(out, "is unknown") {
		t.Errorf("unreadable: %s", out)
	}
	write(t, state, string(raw), 0o600)
	for _, name := range []string{"BB_THREAD_ID", "CLAUDECODE"} {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
	if !cortexAgentSession() {
		quiet("a person's own record", decide(time.Hour, "Fictional choice eight.", "example-loop"))
	}
}
