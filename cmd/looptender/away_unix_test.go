//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/away"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/cortexjournal"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
)

type awayFixture struct {
	*fixture
	stateDir string
	repo     string
	awayDir  string
	sent     *[]string
}

func newAwayFixture(t *testing.T, at time.Time) *awayFixture {
	t.Helper()
	f := newFixture(t)
	repo := filepath.Join(f.dir, "example-app")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	write(t, f.cfg, string(body)+"  progress: {repositories: ["+repo+"]}\n  limits: {max_sends: 40}\n", 0o600)
	cfg, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Add(filepath.Join(f.dir, "registry"), cfg.Loop.Name, f.cfg, cfg.Loop.StateDir); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cfg.Loop.StateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(f.dir, "away")
	sent := []string{}
	oldNow, oldPerson, oldDevice, oldDir, oldWD, oldTG, oldPresence := awayNow, awayByPerson, awayDevice, awayDir, awayWorkDir, awayTelegramChannel, awayPresence
	awayNow = func() time.Time { return at }
	awayByPerson = func() bool { return true }
	awayDevice = func() string { return "example-device" }
	awayDir = func() (string, error) { return dir, nil }
	awayWorkDir = func() (string, error) { return filepath.Join(repo, "docs"), nil }
	awayTelegramChannel = func() *awayChannel { return nil }
	t.Cleanup(func() {
		awayNow, awayByPerson, awayDevice, awayDir, awayWorkDir, awayTelegramChannel, awayPresence = oldNow, oldPerson, oldDevice, oldDir, oldWD, oldTG, oldPresence
	})
	return &awayFixture{fixture: f, stateDir: cfg.Loop.StateDir, repo: repo, awayDir: dir, sent: &sent}
}

func (f *awayFixture) cmd(args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := run(context.Background(), args, &out, &errb)
	return code, out.String(), errb.String()
}

func (f *awayFixture) hookEvents(kind string) []map[string]any {
	f.hooks.mu.Lock()
	defer f.hooks.mu.Unlock()
	var out []map[string]any
	for _, e := range f.hooks.events {
		if e["type"] == "keepgoing."+kind {
			out = append(out, e)
		}
	}
	return out
}

var awayT0 = time.Date(2030, 3, 4, 9, 0, 0, 0, time.UTC)

func TestAfkStartsQuietForTheCurrentProjectAndTellsEveryChannel(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	code, out, errs := f.cmd("afk", "--for", "2h")
	if code != exitOK {
		t.Fatalf("afk = %d %s %s", code, out, errs)
	}
	if !strings.HasPrefix(out, "away: aw-") || !strings.Contains(out, "quiet") || !strings.Contains(out, "project:example-app") || !strings.Contains(out, "Nothing an agent may do has changed") {
		t.Fatalf("output = %s", out)
	}
	r, err := away.Load(f.awayDir)
	if err != nil || r == nil || r.Level != away.Quiet || !r.Until.Equal(awayT0.Add(2*time.Hour)) || r.By.Kind != away.ByPerson || r.By.Check != away.CheckSession || r.By.Device != "example-device" {
		t.Fatalf("record = %+v %v", r, err)
	}
	events := f.hookEvents("away")
	text := ""
	if len(events) == 1 {
		text, _ = events[0]["data"].(map[string]any)["text"].(string)
	}
	if !strings.Contains(text, "Away mode on · quiet") || !strings.Contains(text, r.ID) {
		t.Fatalf("notices = %+v", events)
	}
	if !strings.Contains(out, "accepted by the channel; receipt unverified") {
		t.Fatalf("notice outcome missing: %s", out)
	}
}

func TestAfkRefusedFromAnAgentSession(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	awayByPerson = func() bool { return false }
	code, out, errs := f.cmd("afk")
	if code != exitFailed || out != "" || !strings.Contains(errs, "going away is a person's step") {
		t.Fatalf("afk = %d %q %q", code, out, errs)
	}
	if r, _ := away.Load(f.awayDir); r != nil {
		t.Fatalf("an agent started away mode: %+v", r)
	}
	if n := len(f.hookEvents("away")); n != 0 {
		t.Fatalf("notices sent: %d", n)
	}
}

func TestAfkPersonGuardHonoursEveryMarker(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	awayByPerson = replyByPerson
	for _, marker := range completionMarkers {
		asPerson(t)
		withReplyChain(t, false)
		t.Setenv(marker, "")
		if code, _, errs := f.cmd("afk"); code != exitFailed || !strings.Contains(errs, "a person's step") {
			t.Fatalf("%s: afk = %d %s", marker, code, errs)
		}
	}
	asPerson(t)
	withReplyChain(t, true)
	if code, _, errs := f.cmd("afk"); code != exitFailed || !strings.Contains(errs, "a person's step") {
		t.Fatalf("agent parent: afk = %d %s", code, errs)
	}
}

func TestAfkRefusesLevelsNotYetBuilt(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	for _, level := range []string{"routine", "extended", "unleashed", "full"} {
		code, _, errs := f.cmd("afk", "--level", level)
		if code != exitUsage || !strings.Contains(errs, "not available") {
			t.Fatalf("%s: afk = %d %s", level, code, errs)
		}
	}
	if r, _ := away.Load(f.awayDir); r != nil {
		t.Fatalf("record written: %+v", r)
	}
}

func TestAfkScopeChecks(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--scope", "project:example-other"}, "no registered loop matches"},
		{[]string{"--scope", "device:all"}, "project:<name> or loop:<name>"},
		{[]string{"--for", "73h"}, "ceiling"},
		{[]string{"--for", "1h", "--until", "18:00"}, "usage"},
		{[]string{"--until", "soon"}, "--until takes"},
	} {
		code, _, errs := f.cmd(append([]string{"afk"}, c.args...)...)
		if code == exitOK || !strings.Contains(errs, c.want) {
			t.Fatalf("%v: %d %s", c.args, code, errs)
		}
	}
	awayWorkDir = func() (string, error) { return f.dir, nil }
	if code, _, errs := f.cmd("afk"); code != exitUsage || !strings.Contains(errs, "not in a repository") || !strings.Contains(errs, "example-app") {
		t.Fatalf("outside a repository: %d %s", code, errs)
	}
	if code, out, errs := f.cmd("afk", "--scope", "loop:example-loop"); code != exitOK || !strings.Contains(out, "loop:example-loop") {
		t.Fatalf("loop scope: %d %s %s", code, out, errs)
	}
}

func TestAfkWithNoChannelNeedsPresence(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	body, _ := os.ReadFile(f.cfg)
	write(t, f.cfg, strings.Replace(string(body), "  report: {events: [handoff, degraded, recovered, stop, await_user]}\n", "", 1), 0o600)
	asked := 0
	awayPresence = func() presenceChecker { return fakePresence{available: false, asked: &asked} }
	if code, _, errs := f.cmd("afk"); code != exitFailed || !strings.Contains(errs, "no notification channel") {
		t.Fatalf("no helper: %d %s", code, errs)
	}
	if r, _ := away.Load(f.awayDir); r != nil {
		t.Fatalf("record written without presence: %+v", r)
	}
	awayPresence = func() presenceChecker { return fakePresence{available: true, ok: false, asked: &asked} }
	if code, _, _ := f.cmd("afk"); code != exitFailed {
		t.Fatal("declined presence started away mode")
	}
	awayPresence = func() presenceChecker { return fakePresence{available: true, ok: true, asked: &asked} }
	if code, out, errs := f.cmd("afk"); code != exitOK {
		t.Fatalf("confirmed presence: %d %s %s", code, out, errs)
	}
	r, _ := away.Load(f.awayDir)
	if r == nil || r.By.Check != away.CheckPresence {
		t.Fatalf("record = %+v", r)
	}
}

func TestAfkAgainExtendsTheSameAbsence(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	if code, _, errs := f.cmd("afk", "--for", "1h"); code != exitOK {
		t.Fatal(errs)
	}
	first, _ := away.Load(f.awayDir)
	awayNow = func() time.Time { return awayT0.Add(30 * time.Minute) }
	code, out, errs := f.cmd("afk", "--for", "3h")
	if code != exitOK || !strings.HasPrefix(out, "still away:") {
		t.Fatalf("again = %d %s %s", code, out, errs)
	}
	r, _ := away.Load(f.awayDir)
	if r.ID != first.ID || !r.Since.Equal(awayT0) || !r.Until.Equal(awayT0.Add(210*time.Minute)) || r.Generation != 2 {
		t.Fatalf("record = %+v", r)
	}
	if n := len(f.hookEvents("away")); n != 2 {
		t.Fatalf("an extension must send a notice too: %d", n)
	}
}

func TestBackEndsItFromAnywhereAndPrintsTheSummary(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	if code, _, errs := f.cmd("afk"); code != exitOK {
		t.Fatal(errs)
	}
	for _, ev := range []state.Event{
		{At: awayT0.Add(time.Hour), Loop: "example-loop", Event: "tick", Action: "wake", Outcome: "succeeded"},
		{At: awayT0.Add(2 * time.Hour), Loop: "example-loop", Event: "tick", Action: "nudge", Outcome: "failed", Reason: "adapter_error", Error: "fictional failure at /private/path"},
	} {
		if err := state.Append(f.stateDir, ev); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := control.Update(f.stateDir, func(c *control.File) { c.AwaitingUser = true }); err != nil {
		t.Fatal(err)
	}
	awayByPerson = func() bool { return false }
	awayNow = func() time.Time { return awayT0.Add(3 * time.Hour) }
	code, out, errs := f.cmd("back")
	if code != exitOK {
		t.Fatalf("back = %d %s %s", code, out, errs)
	}
	for _, want := range []string{"back: aw-", "1 need you", "example-loop: waiting for you", "1 failed", "check failed: adapter error (adapter_error)", "2 checks", "1 sent (caps 40)", "Built from records only"} {
		if !strings.Contains(out, want) {
			t.Fatalf("summary lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "/private/path") {
		t.Fatalf("summary carried error text:\n%s", out)
	}
	r, _ := away.Load(f.awayDir)
	if r.Active() || r.EndedBy != away.EndAgent {
		t.Fatalf("record = %+v", r)
	}
	if code, out, _ := f.cmd("back"); code != exitOK || !strings.Contains(out, "had already ended") {
		t.Fatalf("second back = %d %s", code, out)
	}
}

func TestBackWithNothingToEnd(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	if code, out, _ := f.cmd("back"); code != exitOK || !strings.Contains(out, "not away") {
		t.Fatalf("back = %d %s", code, out)
	}
}

func TestAwayStatusEndsALapsedStateAndJSON(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	if code, _, errs := f.cmd("afk", "--for", "1h"); code != exitOK {
		t.Fatal(errs)
	}
	code, out, _ := f.cmd("away", "status", "--json")
	var doc struct {
		Active bool         `json:"active"`
		Away   *away.Record `json:"away"`
	}
	if code != exitOK || json.Unmarshal([]byte(out), &doc) != nil || !doc.Active {
		t.Fatalf("status = %d %s", code, out)
	}
	awayNow = func() time.Time { return awayT0.Add(2 * time.Hour) }
	code, out, _ = f.cmd("away", "status")
	if code != exitOK || !strings.Contains(out, "its end time passed") {
		t.Fatalf("lapsed status = %d %s", code, out)
	}
	r, _ := away.Load(f.awayDir)
	if r.Active() || r.EndedBy != away.EndTime || !r.EndedAt.Equal(awayT0.Add(time.Hour)) {
		t.Fatalf("record = %+v", r)
	}
	code, out, _ = f.cmd("away", "history")
	if code != exitOK || !strings.Contains(out, r.ID) {
		t.Fatalf("history = %d %s", code, out)
	}
	code, out, _ = f.cmd("away", "summary", "--id", r.ID, "--json")
	var s away.Summary
	if code != exitOK || json.Unmarshal([]byte(out), &s) != nil || s.ID != r.ID || s.Ongoing {
		t.Fatalf("summary = %d %s", code, out)
	}
}

func TestAwayStatusTreatsATamperedRecordAsEnded(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	if err := os.MkdirAll(f.awayDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.awayDir, away.StateName), []byte(`{"version":1,"id":"aw-0bad","level":"unleashed","scope":["project:example-app"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, _ := f.cmd("away", "status")
	if code != exitOK || !strings.Contains(out, "could not be read") {
		t.Fatalf("status = %d %s", code, out)
	}
	if code, _, errs := f.cmd("afk"); code != exitOK {
		t.Fatalf("a person could not start over an unreadable record: %s", errs)
	}
}

func TestAwayNotifyReportsARefusedChannel(t *testing.T) {
	results := awayNotify(env{ctx: context.Background()}, []awayChannel{{Name: "Example", Send: func(context.Context, string) error { return errors.New("refused") }}}, "Away mode on")
	if len(results) != 1 || !strings.HasPrefix(results[0].Outcome, "not accepted") {
		t.Fatalf("results = %+v", results)
	}
}

func TestBackListsDecisionsFromTheNamedMemoryFolderOnly(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	if code, _, errs := f.cmd("afk"); code != exitOK {
		t.Fatal(errs)
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mem := filepath.Join(root, "example-memory")
	if err := os.MkdirAll(filepath.Join(mem, cortexjournal.Dir), 0o700); err != nil {
		t.Fatal(err)
	}
	journal, _, err := cortexjournal.Append(nil,
		cortexjournal.Entry{Op: cortexjournal.OpDecision, File: "decisions/before.md", After: "a", Time: awayT0.Add(-time.Hour), By: cortexjournal.By{Kind: cortexjournal.ByLoop, Loop: "example-loop"}},
		cortexjournal.Entry{Op: cortexjournal.OpDecision, File: "decisions/retry-budget.md", After: "b", Time: awayT0.Add(time.Hour), By: cortexjournal.By{Kind: cortexjournal.ByLoop, Loop: "example-loop"}},
		cortexjournal.Entry{Op: cortexjournal.OpAppend, File: "notes.md", After: "c", Time: awayT0.Add(time.Hour), By: cortexjournal.By{Kind: cortexjournal.ByLoop, Loop: "example-loop"}})
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(mem, cortexjournal.Path), string(journal), 0o600)
	if err := control.SaveMemoryDir(f.stateDir, control.MemoryDir{Path: mem, By: "person", NamedAt: awayT0, Baseline: control.MemoryDirStamp{ModTime: awayT0}}); err != nil {
		t.Fatal(err)
	}
	awayNow = func() time.Time { return awayT0.Add(2 * time.Hour) }
	code, out, errs := f.cmd("away", "summary", "--json")
	var s away.Summary
	if code != exitOK || json.Unmarshal([]byte(out), &s) != nil {
		t.Fatalf("summary = %d %s %s", code, out, errs)
	}
	if len(s.Decisions) != 1 || s.Decisions[0].File != "decisions/retry-budget.md" || s.Counts.Decided != 1 {
		t.Fatalf("decisions = %+v", s.Decisions)
	}
	inState := filepath.Join(f.stateDir, "example-memory")
	if err := os.MkdirAll(filepath.Join(inState, cortexjournal.Dir), 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(inState, cortexjournal.Path), string(journal), 0o600)
	resolved, _ := filepath.EvalSymlinks(inState)
	if err := control.SaveMemoryDir(f.stateDir, control.MemoryDir{Path: resolved, By: "person", NamedAt: awayT0, Baseline: control.MemoryDirStamp{ModTime: awayT0}}); err != nil {
		t.Fatal(err)
	}
	code, out, _ = f.cmd("away", "summary", "--json")
	s = away.Summary{}
	if code != exitOK || json.Unmarshal([]byte(out), &s) != nil || len(s.Decisions) != 0 {
		t.Fatalf("a memory folder inside the state folder was read: %s", out)
	}
}
