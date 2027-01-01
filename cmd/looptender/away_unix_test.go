//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/away"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/cortexjournal"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/testexec"
)

type awayFixture struct {
	*fixture
	stateDir string
	repo     string
	awayDir  string
	pushLog  string
}

func newAwayFixture(t *testing.T, at time.Time) *awayFixture {
	t.Helper()
	f := newFixture(t)
	repo := filepath.Join(f.dir, "example-app")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(f.dir, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	cli := filepath.Join(f.dir, "push-fixture")
	pushLog := filepath.Join(f.dir, "push-sends")
	t.Setenv("EXAMPLE_PUSH_LOG", pushLog)
	t.Setenv("BB_CLI", cli)
	testexec.Script(t, cli, `#!/bin/sh
case "$1 $2" in
 'thread show') printf '%s\n' '{"thread":{"id":"thr_primary","projectId":"proj_example","environmentId":"env_example","archivedAt":null,"deletedAt":null},"environment":{"id":"env_example","projectId":"proj_example","hostId":"host_example"}}';;
 'push-notifications thread') printf '%s\n' '{"threadId":"thr_primary","own":"inherit","effective":"all","source":"global"}';;
 'push-notifications send')
  if [ -f "$EXAMPLE_PUSH_LOG.fail" ]; then exit 1; fi
  printf '%s|%s\n' "$4" "$6" >> "$EXAMPLE_PUSH_LOG"
  printf '%s\n' '{"ok":true,"channels":["desktop"]}';;
 *) exit 90;;
esac
`)
	body, err := os.ReadFile(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	push := fmt.Sprintf("  report:\n    format: bb-push\n    bb_push: {cli: %q, thread: thr_primary, project: proj_example, environment: env_example, host: host_example}\n", cli)
	text := strings.Replace(string(body), "  report: {events: [handoff, degraded, recovered, stop, await_user]}\n", push, 1)
	write(t, f.cfg, text+"  progress: {repositories: ["+repo+"]}\n  limits: {max_sends: 40}\n", 0o600)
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
	oldNow, oldPerson, oldDevice, oldDir, oldWD, oldPresence, oldLimit := awayNow, awayByPerson, awayDevice, awayDir, awayWorkDir, awayPresence, awaySummaryLimit
	awayNow = func() time.Time { return at }
	awayByPerson = func() bool { return true }
	awayDevice = func() string { return "example-device" }
	awayDir = func() (string, error) { return dir, nil }
	awayWorkDir = func() (string, error) { return filepath.Join(repo, "docs"), nil }
	t.Cleanup(func() {
		awayNow, awayByPerson, awayDevice, awayDir, awayWorkDir, awayPresence, awaySummaryLimit = oldNow, oldPerson, oldDevice, oldDir, oldWD, oldPresence, oldLimit
	})
	return &awayFixture{fixture: f, stateDir: cfg.Loop.StateDir, repo: repo, awayDir: dir, pushLog: pushLog}
}

func (f *awayFixture) pushes() []string {
	b, _ := os.ReadFile(f.pushLog)
	var out []string
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

func (f *awayFixture) useConfig(t *testing.T, report string) {
	t.Helper()
	body, err := os.ReadFile(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	i := strings.Index(text, "  report:\n    format: bb-push\n")
	j := strings.Index(text, "  progress:")
	if i < 0 || j < i {
		t.Fatalf("fixture config has no BB push report:\n%s", text)
	}
	write(t, f.cfg, text[:i]+report+text[j:], 0o600)
}

func (f *awayFixture) cmd(args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := run(context.Background(), args, &out, &errb)
	return code, out.String(), errb.String()
}

var awayT0 = time.Date(2030, 3, 4, 9, 0, 0, 0, time.UTC)

func TestAfkStartsQuietAndTellsBBPushWithoutNames(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	code, out, errs := f.cmd("afk", "--level", "quiet", "--for", "2h")
	if code != exitOK {
		t.Fatalf("afk = %d %s %s", code, out, errs)
	}
	if !strings.HasPrefix(out, "away: aw-") || !strings.Contains(out, "quiet") || !strings.Contains(out, "project:example-app") || !strings.Contains(out, "No permission, route, control or hold changed") || !strings.Contains(out, "agents in scope are told with their next wake: "+away.Meaning(away.Quiet)) {
		t.Fatalf("output = %s", out)
	}
	r, err := away.Load(f.awayDir)
	if err != nil || r == nil || r.Level != away.Quiet || !r.Until.Equal(awayT0.Add(2*time.Hour)) || r.By.Kind != away.ByPerson || r.By.Check != away.CheckSession || r.By.Device != "example-device" || r.Notice != away.NoticeAccepted || len(r.Projects) != 1 {
		t.Fatalf("record = %+v %v", r, err)
	}
	pushes := f.pushes()
	want := "Looptender: away|Away mode started (Quiet), until " + awayT0.Add(2*time.Hour).Local().Format("15:04") + " · 1 loop · Device: example-device"
	if len(pushes) != 1 || pushes[0] != want {
		t.Fatalf("pushes = %q, want prefix %q", pushes, want)
	}
	for _, name := range []string{"example-app", "example-loop", r.ID} {
		if strings.Contains(pushes[0], name) {
			t.Fatalf("the push carried %q: %s", name, pushes[0])
		}
	}
	if !strings.Contains(out, "notice: BB push accepted by the channel; receipt unverified") {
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
	if n := len(f.pushes()); n != 0 {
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
	for _, level := range []string{"unleashed", "full"} {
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

func TestAfkWithNoBBPushChannelNeedsPresence(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	f.useConfig(t, "  report: {events: [handoff, degraded, recovered, stop, await_user]}\n")
	asked := 0
	awayPresence = func() presenceChecker { return fakePresence{available: false, asked: &asked} }
	if code, _, errs := f.cmd("afk"); code != exitFailed || !strings.Contains(errs, "no channel is set up") {
		t.Fatalf("a webhook counted as a channel: %d %s", code, errs)
	}
	if r, _ := away.Load(f.awayDir); r != nil {
		t.Fatalf("record written without presence: %+v", r)
	}
	f.hooks.mu.Lock()
	for _, e := range f.hooks.events {
		if e["type"] == "keepgoing.away" {
			t.Errorf("the webhook got the away notice: %v", e)
		}
	}
	f.hooks.mu.Unlock()
	awayPresence = func() presenceChecker { return fakePresence{available: true, ok: false, asked: &asked} }
	if code, _, _ := f.cmd("afk"); code != exitFailed {
		t.Fatal("declined presence started away mode")
	}
	awayPresence = func() presenceChecker { return fakePresence{available: true, ok: true, asked: &asked} }
	code, out, errs := f.cmd("afk")
	if code != exitOK || !strings.Contains(out, "no channel is set up") {
		t.Fatalf("confirmed presence: %d %s %s", code, out, errs)
	}
	r, _ := away.Load(f.awayDir)
	if r == nil || r.By.Check != away.CheckPresence || r.Notice != away.NoticeNoChannel {
		t.Fatalf("record = %+v", r)
	}
}

func TestAfkWhenNoChannelAcceptsTheNotice(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	write(t, f.pushLog+".fail", "", 0o600)
	asked := 0
	awayPresence = func() presenceChecker { return fakePresence{available: true, ok: false, asked: &asked} }
	code, out, errs := f.cmd("afk")
	if code != exitFailed || !strings.Contains(out, "nobody was told that away mode started") || !strings.Contains(errs, "ended at once") {
		t.Fatalf("declined: %d %s %s", code, out, errs)
	}
	r, _ := away.Load(f.awayDir)
	if r == nil || r.Active() || r.EndedBy != away.EndUnseen || r.Notice != away.NoticeNone {
		t.Fatalf("record = %+v", r)
	}
	awayPresence = func() presenceChecker { return fakePresence{available: true, ok: true, asked: &asked} }
	code, out, errs = f.cmd("afk")
	if code != exitOK || !strings.Contains(out, "nobody was told") {
		t.Fatalf("confirmed: %d %s %s", code, out, errs)
	}
	r, _ = away.Load(f.awayDir)
	if r == nil || !r.Active() || r.By.Check != away.CheckPresence || r.Notice != away.NoticeNone {
		t.Fatalf("record = %+v", r)
	}
	if asked != 2 {
		t.Fatalf("presence asked %d times", asked)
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
	if p := f.pushes(); len(p) != 2 || !strings.Contains(p[1], "Away mode changed (Routine)") {
		t.Fatalf("an extension must send a notice too: %q", p)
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
		{At: awayT0.Add(150 * time.Minute), Loop: "example-loop", Event: "tick", Action: "nudge", Outcome: "failed", Reason: "fictional free text from /private/reason"},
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
	for _, want := range []string{"back: aw-", "1 need you", "example-loop: waiting for you", "2 failed", "check failed: adapter error (adapter_error)", "3 checks", "1 sent (caps 40)", "Built from records only"} {
		if !strings.Contains(out, want) {
			t.Fatalf("summary lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "/private/path") || strings.Contains(out, "/private/reason") || strings.Contains(out, "free text") {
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
	results, accepted := awayNotify(context.Background(), []awayChannel{{Name: "Example", Send: func(context.Context, awayPush) error { return errors.New("refused at /private/example") }}}, awayNotice{Level: away.Quiet})
	if accepted || len(results) != 1 || results[0].Outcome != "not accepted" {
		t.Fatalf("results = %+v", results)
	}
}

func (f *awayFixture) cortexMemory(t *testing.T, slug, repo string) string {
	t.Helper()
	base, err := cortexProjectsRoot()
	if err != nil {
		t.Fatal(err)
	}
	canon, ok := canonicalizeRepoForCortexMatch(repo)
	if !ok {
		t.Fatalf("repository %s did not resolve", repo)
	}
	reg, err := loadCortexRegistry(base)
	if err != nil {
		t.Fatal(err)
	}
	mem := filepath.Join(base, slug, "memory")
	reg.Projects[canon] = cortexProjectEntry{Slug: slug, RepoPath: canon, MemoryDir: mem, CreatedAt: awayT0, UpdatedAt: awayT0}
	if err := saveCortexRegistry(base, reg); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(mem, cortexjournal.Dir), 0o700); err != nil {
		t.Fatal(err)
	}
	return mem
}

func awayJournal(t *testing.T, mem string, files ...string) {
	t.Helper()
	var add []cortexjournal.Entry
	for i, file := range files {
		add = append(add, cortexjournal.Entry{Op: cortexjournal.OpDecision, File: file, After: fmt.Sprint(i), Time: awayT0.Add(time.Hour), By: cortexjournal.By{Kind: cortexjournal.ByLoop, Loop: "example-loop"}})
	}
	add = append(add,
		cortexjournal.Entry{Op: cortexjournal.OpDecision, File: "decisions/before.md", After: "b", Time: awayT0.Add(-time.Hour), By: cortexjournal.By{Kind: cortexjournal.ByLoop, Loop: "example-loop"}},
		cortexjournal.Entry{Op: cortexjournal.OpAppend, File: "notes.md", After: "c", Time: awayT0.Add(time.Hour), By: cortexjournal.By{Kind: cortexjournal.ByLoop, Loop: "example-loop"}})
	journal, _, err := cortexjournal.Append(nil, add...)
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(mem, cortexjournal.Path), string(journal), 0o600)
}

func (f *awayFixture) summary(t *testing.T) away.Summary {
	t.Helper()
	code, out, errs := f.cmd("away", "summary", "--json")
	var s away.Summary
	if code != exitOK || json.Unmarshal([]byte(out), &s) != nil {
		t.Fatalf("summary = %d %s %s", code, out, errs)
	}
	return s
}

func TestAwaySummaryReadsDecisionsFromTheProjectsOwnCortexMemoryOnly(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	if code, _, errs := f.cmd("afk"); code != exitOK {
		t.Fatal(errs)
	}
	awayNow = func() time.Time { return awayT0.Add(2 * time.Hour) }
	mem := f.cortexMemory(t, "example-app", f.repo)
	awayJournal(t, mem, "decisions/retry-budget.md")
	other := filepath.Join(f.dir, "example-other")
	if err := os.MkdirAll(filepath.Join(other, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	otherMem := f.cortexMemory(t, "example-other", other)
	awayJournal(t, otherMem, "decisions/other-secret.md")
	if err := control.SaveMemoryDir(f.stateDir, control.MemoryDir{Path: otherMem, By: "person", NamedAt: awayT0, Baseline: control.MemoryDirStamp{ModTime: awayT0}}); err != nil {
		t.Fatal(err)
	}
	s := f.summary(t)
	if len(s.Decisions) != 1 || s.Decisions[0].File != "decisions/retry-budget.md" || s.Counts.Decided != 1 || len(s.Unread) != 0 {
		t.Fatalf("decisions = %+v unread = %v", s.Decisions, s.Unread)
	}
}

func TestAwaySummaryRefusesLinksAndSpecialFilesInTheMemoryFolder(t *testing.T) {
	for name, plant := range map[string]func(t *testing.T, mem, otherMem string){
		"journal file is a link": func(t *testing.T, mem, otherMem string) {
			if err := os.Symlink(filepath.Join(otherMem, cortexjournal.Path), filepath.Join(mem, cortexjournal.Path)); err != nil {
				t.Fatal(err)
			}
		},
		"journal folder is a link": func(t *testing.T, mem, otherMem string) {
			if err := os.Remove(filepath.Join(mem, cortexjournal.Dir)); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(otherMem, cortexjournal.Dir), filepath.Join(mem, cortexjournal.Dir)); err != nil {
				t.Fatal(err)
			}
		},
		"memory folder is a link": func(t *testing.T, mem, otherMem string) {
			if err := os.RemoveAll(mem); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(otherMem, mem); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAwayFixture(t, awayT0)
			if code, _, errs := f.cmd("afk"); code != exitOK {
				t.Fatal(errs)
			}
			awayNow = func() time.Time { return awayT0.Add(2 * time.Hour) }
			mem := f.cortexMemory(t, "example-app", f.repo)
			other := filepath.Join(f.dir, "example-other")
			if err := os.MkdirAll(filepath.Join(other, ".git"), 0o700); err != nil {
				t.Fatal(err)
			}
			otherMem := f.cortexMemory(t, "example-other", other)
			awayJournal(t, otherMem, "decisions/other-secret.md")
			plant(t, mem, otherMem)
			s := f.summary(t)
			if len(s.Decisions) != 0 {
				t.Fatalf("followed a link: %+v", s.Decisions)
			}
			if !slices.Contains(s.Unread, "example-loop: decisions journal") {
				t.Fatalf("unread = %v", s.Unread)
			}
		})
	}
}

func TestBackReturnsWhenTheJournalIsAFIFO(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	if code, _, errs := f.cmd("afk"); code != exitOK {
		t.Fatal(errs)
	}
	mem := f.cortexMemory(t, "example-app", f.repo)
	if err := syscall.Mkfifo(filepath.Join(mem, cortexjournal.Path), 0o600); err != nil {
		t.Fatal(err)
	}
	awaySummaryLimit = 10 * time.Second
	started := time.Now()
	code, out, errs := f.cmd("back")
	if code != exitOK || time.Since(started) > 5*time.Second || !strings.Contains(out, "decisions journal") {
		t.Fatalf("back = %d after %s: %s %s", code, time.Since(started), out, errs)
	}
	if r, _ := away.Load(f.awayDir); r == nil || r.Active() {
		t.Fatalf("still away: %+v", r)
	}
}

func TestBackEndsTheStateWhenTheSummaryCannotBeBuilt(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	if code, _, errs := f.cmd("afk"); code != exitOK {
		t.Fatal(errs)
	}
	stopped := make(chan struct{})
	old := awaySummaryBuild
	awaySummaryBuild = func(ctx context.Context, _ away.Record, _ string, _ time.Time) away.Summary {
		<-ctx.Done()
		close(stopped)
		return away.Summary{}
	}
	t.Cleanup(func() { awaySummaryBuild = old })
	awaySummaryLimit = 50 * time.Millisecond
	code, out, errs := f.cmd("back")
	if code != exitOK || !strings.Contains(out, "back: aw-") || !strings.Contains(out, "the summary could not be read") {
		t.Fatalf("back = %d %s %s", code, out, errs)
	}
	select {
	case <-stopped:
	default:
		t.Fatal("back returned with the summary build still running")
	}
	if r, _ := away.Load(f.awayDir); r == nil || r.Active() {
		t.Fatalf("still away: %+v", r)
	}
}

func TestAwayStatusCreatesNothing(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	for _, args := range [][]string{{"away", "status"}, {"away", "history"}, {"away", "summary"}} {
		f.cmd(args...)
	}
	if _, err := os.Lstat(f.awayDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("away folder created: %v", err)
	}
}

func TestAwayScopeIsKeyedOnTheRepositoryNotItsFolderName(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	twinRepo := filepath.Join(f.dir, "elsewhere", "example-app")
	if err := os.MkdirAll(filepath.Join(twinRepo, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	twinText := strings.NewReplacer("name: example-loop", "name: example-twin", "state_dir: state", "state_dir: twin-state", f.repo+"]", twinRepo+"]").Replace(string(body))
	twinCfg := filepath.Join(f.dir, "twin.yaml")
	write(t, twinCfg, twinText, 0o600)
	cfg, err := config.Load(twinCfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Add(filepath.Join(f.dir, "registry"), cfg.Loop.Name, twinCfg, cfg.Loop.StateDir); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := f.cmd("afk", "--scope", "project:example-app"); code != exitUsage || !strings.Contains(errs, "2 different repositories are named example-app") {
		t.Fatalf("ambiguous name = %d %s", code, errs)
	}
	if code, out, errs := f.cmd("afk"); code != exitOK {
		t.Fatalf("from inside the repository = %d %s %s", code, out, errs)
	}
	s := f.summary(t)
	if s.Loops != 1 {
		t.Fatalf("the other repository's loop was counted: %+v", s)
	}
	if p := f.pushes(); len(p) != 1 || !strings.Contains(p[0], "· 1 loop ·") {
		t.Fatalf("pushes = %q", p)
	}
}

func TestAwayTailRefusesAFileSwappedAfterItsCheck(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "writes.jsonl")
	write(t, path, "checked\n", 0o600)
	write(t, filepath.Join(dir, "other"), "swapped in\n", 0o600)
	old := awayTailChecked
	t.Cleanup(func() { awayTailChecked = old })
	awayTailChecked = func(p string) {
		if err := os.Rename(filepath.Join(dir, "other"), p); err != nil {
			t.Error(err)
		}
	}
	if data, err := awayTail(path); err == nil {
		t.Fatalf("read a file swapped in after its check: %q", data)
	}
	awayTailChecked = func(string) {}
	if data, err := awayTail(path); err != nil || string(data) != "swapped in\n" {
		t.Fatalf("plain read = %q %v", data, err)
	}
}

func TestAwayNoticeNamesTheDayWhenTheEndIsNotToday(t *testing.T) {
	now := time.Date(2030, 3, 4, 20, 0, 0, 0, time.Local)
	today := awayNotice{Level: away.Quiet, Until: now.Add(2 * time.Hour).Add(-time.Minute), Loops: 1, Now: now}
	if got := today.Text(); got != "Away mode started (Quiet), until 21:59 · 1 loop" {
		t.Fatalf("today = %q", got)
	}
	tomorrow := awayNotice{Level: away.Quiet, Until: now.Add(24 * time.Hour), Open: true, Loops: 2, Now: now}
	if got := tomorrow.Text(); got != "Away mode started (Quiet), until you're back, at most until Tue 5 Mar 20:00 · 2 loops" {
		t.Fatalf("tomorrow = %q", got)
	}
	if got := tomorrow.Data()["until"]; got != "Tue 5 Mar 20:00" {
		t.Fatalf("push data until = %v", got)
	}
}

func TestAfkTakesALengthAsAShortFlag(t *testing.T) {
	for _, tc := range []struct {
		args []string
		end  time.Duration
	}{
		{[]string{"afk", "--24h"}, 24 * time.Hour},
		{[]string{"afk", "--level", "quiet", "--36h"}, 36 * time.Hour},
		{[]string{"afk", "--1h30m", "--level", "quiet"}, 90 * time.Minute},
		{[]string{"afk"}, away.DefaultCeiling},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			f := newAwayFixture(t, awayT0)
			pairAwayTelegram(t, f)
			if code, out, errs := f.cmd(append(tc.args, "--scope", "loop:example-loop")...); code != exitOK {
				t.Fatalf("%v = %d %s %s", tc.args, code, out, errs)
			}
			if r := f.record(t); !r.End().Equal(awayT0.Add(tc.end)) {
				t.Fatalf("%v ends %s", tc.args, r.End())
			}
		})
	}
}

func TestAfkShortLengthIsNeverTakenFromAnotherFlagsValue(t *testing.T) {
	for _, args := range [][]string{
		{"afk", "--scope", "--24h"},
		{"afk", "--24h", "--for", "3h", "--scope", "loop:example-loop"},
		{"afk", "--24h", "--until", "18:30", "--scope", "loop:example-loop"},
		{"afk", "--24h", "--3h", "--scope", "loop:example-loop"},
		{"afk", "--24h", "--24h", "--scope", "loop:example-loop"},
		{"afk", "--73h", "--scope", "loop:example-loop"},
		{"afk", "--0h", "--scope", "loop:example-loop"},
		{"afk", "--24", "--scope", "loop:example-loop"},
		{"afk", "--24h=false", "--scope", "loop:example-loop"},
		{"afk", "--24h", "--24h=false", "--scope", "loop:example-loop"},
		{"afk", "--scope", "loop:example-loop", "--", "--24h"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			f := newAwayFixture(t, awayT0)
			pairAwayTelegram(t, f)
			if code, out, errs := f.cmd(args...); code != exitUsage {
				t.Fatalf("%v = %d %s %s", args, code, out, errs)
			}
			if r, err := away.Load(f.awayDir); err != nil || r != nil {
				t.Fatalf("%v wrote %+v %v", args, r, err)
			}
		})
	}
}
