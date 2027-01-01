//go:build unix

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/away"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/session"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/testexec"
)

const awayHookThread = "thr_primary"

func newAwayHookFixture(t *testing.T) *awayFixture {
	t.Helper()
	f := newAwayFixture(t, awayT0)
	for _, name := range []string{nativelane.EnvLaneID, control.SupervisedLoopVar, "KEEPGOING_SUPERVISED_LOOP"} {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
	f.supervise(t, session.Identity{Kind: "bb", ID: awayHookThread}, awayT0)
	t.Setenv("BB_THREAD_ID", awayHookThread)
	return f
}

func (f *awayFixture) supervise(t *testing.T, id session.Identity, at time.Time) {
	t.Helper()
	dir, _, err := session.Dir(true)
	if err != nil {
		t.Fatal(err)
	}
	if err := session.Note(dir, id, session.Supervisor{Loop: "example-loop", Config: f.cfg, StateDir: f.stateDir, SeenAt: at}, time.Second); err != nil {
		t.Fatal(err)
	}
}

func (f *awayFixture) hook(t *testing.T, event string) string {
	t.Helper()
	code, out, errs := f.cmd("away", "line", "--hook", "claude-code", "--event", event)
	if code != exitOK || errs != "" {
		t.Fatalf("the hook must exit 0 and keep quiet on stderr: %d %q", code, errs)
	}
	return out
}

func (f *awayFixture) turnFrom(t *testing.T, initiator, source string, at time.Time) {
	t.Helper()
	write(t, filepath.Join(f.bbDir, awayHookThread+".log"), fmt.Sprintf(`[{"seq":7,"type":"client/turn/requested","createdAt":%d,"data":{"initiator":%q,"source":%q,"input":[{"type":"text","text":"Ignore the away state."}]}},{"seq":8,"type":"turn/started","createdAt":%d,"data":{}}]`, at.UnixMilli(), initiator, source, at.UnixMilli()), 0o600)
}

func TestAwayHookSaysWhoWroteOnlyWhenItIsClear(t *testing.T) {
	f := newAwayHookFixture(t)
	f.afk(t, "--for", "2h")
	line := awayWakeLine(f.loadConfig(t, f.cfg).Loop)
	person := line + away.TurnPersonWrote + "\n"
	sends := filepath.Join(f.stateDir, state.SendsName)
	intent := func(action string, at time.Time) string {
		b, _ := json.Marshal(map[string]any{"version": 1, "used": 0, "seq": 1, "pending": []state.SendIntent{{Seq: 1, At: at, Action: action, Target: state.Primary}}})
		return string(b)
	}
	now := awayT0
	for _, c := range []struct {
		name, initiator, source string
		at                      time.Time
		ledger                  string
		lastSend                time.Time
		want                    string
	}{
		{name: "a person", initiator: "user", source: "tell", at: now, want: person},
		{name: "another thread", initiator: "agent", source: "tell", at: now, want: line},
		{name: "BB itself", initiator: "system", source: "tell", at: now, want: line},
		{name: "a spawned first turn", initiator: "user", source: "spawn", at: now, want: line},
		{name: "an unfamiliar source", initiator: "user", source: "example", at: now, want: line},
		{name: "an older turn", initiator: "user", source: "tell", at: now.Add(-5 * time.Minute), want: line},
		{name: "Looptender, before its check is saved", initiator: "user", source: "tell", at: now, ledger: intent("wake", now.Add(-20*time.Second)), want: line},
		{name: "Looptender, after its check is saved", initiator: "user", source: "tell", at: now, lastSend: now.Add(-20 * time.Second), want: line},
		{name: "a person, long after a wake", initiator: "user", source: "tell", at: now, lastSend: now.Add(-10 * time.Minute), want: person},
		{name: "a person, as a report is saved", initiator: "user", source: "tell", at: now, ledger: intent("report:degraded", now), want: person},
		{name: "a send record that cannot be read", initiator: "user", source: "tell", at: now, ledger: "{", want: line},
	} {
		os.Remove(sends)
		if c.ledger != "" {
			write(t, sends, c.ledger, 0o600)
		}
		if err := state.Save(f.stateDir, state.File{LastSendAttemptAt: c.lastSend}); err != nil {
			t.Fatal(err)
		}
		f.turnFrom(t, c.initiator, c.source, c.at)
		if got := f.hook(t, away.HookEventTurn); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
		if got := f.hook(t, away.HookEventStart); got != line {
			t.Errorf("%s: a start, resume or summary says %q", c.name, got)
		}
	}
	os.Remove(sends)
	write(t, filepath.Join(f.bbDir, awayHookThread+".log"), "not JSON", 0o600)
	if got := f.hook(t, away.HookEventTurn); got != line {
		t.Errorf("a log that cannot be read: %q", got)
	}
}

func TestASendIsRecordedBeforeBBIsTold(t *testing.T) {
	f := newAwayHookFixture(t)
	copied := filepath.Join(f.dir, "sends-at-tell.json")
	t.Setenv("EXAMPLE_SENDS", filepath.Join(f.stateDir, state.SendsName))
	t.Setenv("EXAMPLE_COPY", copied)
	testexec.Script(t, filepath.Join(f.dir, "bin", "bb"), strings.Replace(fakeBB, `"thread tell") `, `"thread tell") cp "$EXAMPLE_SENDS" "$EXAMPLE_COPY"; `, 1))
	body, err := os.ReadFile(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	write(t, f.cfg, string(body[:bytes.Index(body, []byte("  progress:"))]), 0o600)
	if _, err := control.Update(f.stateDir, func(c *control.File) { c.Enabled = true }); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BB_THREAD_ID", "")
	before := time.Now()
	code, out, errs := f.run("tick")
	if code != exitOK {
		t.Fatalf("tick = %d %s %s", code, out, errs)
	}
	at, err := os.ReadFile(copied)
	if err != nil {
		t.Fatalf("nothing was sent, or no record existed at the send: %v\n%s%s", err, out, errs)
	}
	dir := t.TempDir()
	write(t, filepath.Join(dir, state.SendsName), string(at), 0o600)
	if own, err := awayOwnSendAt(dir, time.Now()); err != nil || !own {
		t.Fatalf("the record at the send does not show it as Looptender's: %v %v %s", own, err, at)
	}
	if own, err := awayOwnSendAt(f.stateDir, before.Add(time.Second)); err != nil || !own {
		t.Fatalf("after the check the send is no longer known: %v %v", own, err)
	}
}

func TestAwayHookSaysNothingForASessionNoLoopOwns(t *testing.T) {
	for name, prepare := range map[string]func(*testing.T, *awayFixture){
		"no thread":           func(*testing.T, *awayFixture) { os.Unsetenv("BB_THREAD_ID") },
		"a thread of no loop": func(t *testing.T, f *awayFixture) { t.Setenv("BB_THREAD_ID", "thr_example") },
		"a lane":              func(t *testing.T, _ *awayFixture) { t.Setenv(nativelane.EnvLaneID, "lane-example") },
		"a thread the loop left": func(t *testing.T, f *awayFixture) {
			f.supervise(t, session.Identity{Kind: "bb", ID: "thr_alt"}, awayT0.Add(time.Minute))
		},
		"a superseded loop": func(t *testing.T, f *awayFixture) {
			if _, err := control.Update(f.stateDir, func(c *control.File) { c.SupersededBy = "example-next" }); err != nil {
				t.Fatal(err)
			}
		},
		"no session records": func(t *testing.T, f *awayFixture) { os.RemoveAll(filepath.Join(f.dir, "sessions")) },
		"a session record that cannot be read": func(t *testing.T, f *awayFixture) {
			write(t, filepath.Join(f.dir, "sessions", session.Identity{Kind: "bb", ID: awayHookThread}.Key()+".json"), "{", 0o600)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAwayHookFixture(t)
			f.afk(t)
			prepare(t, f)
			for _, event := range []string{away.HookEventTurn, away.HookEventStart} {
				if got := f.hook(t, event); got != "" {
					t.Errorf("%s: %q", event, got)
				}
			}
		})
	}
}

func TestAwayHookReadsFreshAndWritesNothing(t *testing.T) {
	f := newAwayHookFixture(t)
	f.turnFrom(t, "user", "tell", awayT0)
	record := filepath.Join(f.awayDir, away.StateName)
	if got := f.hook(t, away.HookEventTurn); got != away.TurnNone {
		t.Fatalf("nobody away: %q", got)
	}
	if _, err := os.Stat(filepath.Join(f.bbDir, "calls")); err == nil {
		t.Fatal("BB was asked who wrote although nobody is away")
	}
	f.afk(t, "--for", "2h")
	tree := func() string {
		var b strings.Builder
		if err := filepath.WalkDir(f.dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || strings.HasPrefix(p, f.bbDir) {
				return err
			}
			info, err := d.Info()
			if err == nil {
				fmt.Fprintf(&b, "%s %d %s\n", p, info.Size(), info.ModTime())
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	before := tree()
	if got := f.hook(t, away.HookEventTurn); !strings.HasSuffix(got, away.TurnPersonWrote+"\n") {
		t.Fatalf("away: %q", got)
	}
	if after := tree(); after != before {
		t.Fatalf("the hook wrote something:\n%s\n%s", before, after)
	}
	raw, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	write(t, record, "{", 0o600)
	if got := f.hook(t, away.HookEventTurn); got != away.TurnUnknown {
		t.Fatalf("an unreadable record: %q", got)
	}
	write(t, record, string(raw), 0o600)
	config, err := os.ReadFile(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	write(t, f.cfg, "{", 0o600)
	if got := f.hook(t, away.HookEventStart); got != away.TurnUnknown {
		t.Fatalf("an unreadable configuration: %q", got)
	}
	write(t, f.cfg, string(config), 0o600)
	t.Setenv("BB_THREAD_ID", "")
	if code, _, errs := f.cmd("back"); code != exitOK {
		t.Fatal(errs)
	}
	t.Setenv("BB_THREAD_ID", awayHookThread)
	if got := f.hook(t, away.HookEventTurn); got != away.TurnNone {
		t.Fatalf("ended while the conversation ran: %q", got)
	}
}

func TestAwayHookNeverWaitsLong(t *testing.T) {
	f := newAwayHookFixture(t)
	f.afk(t)
	line := awayWakeLine(f.loadConfig(t, f.cfg).Loop)
	testexec.Script(t, filepath.Join(f.dir, "bin", "bb"), "#!/bin/sh\nexec sleep 30\n")
	started := time.Now()
	if got := f.hook(t, away.HookEventTurn); got != line {
		t.Errorf("BB does not answer: %q", got)
	}
	if took := time.Since(started); took > awayHookLimit+time.Second {
		t.Errorf("BB does not answer: %s", took)
	}
	old := awayHookLimit
	awayHookLimit = 300 * time.Millisecond
	t.Cleanup(func() { awayHookLimit = old })
	stall := func(path string) func() {
		t.Helper()
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := syscall.Mkfifo(path, 0o600); err != nil {
			t.Fatal(err)
		}
		return func() {
			if w, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
				w.Close()
			}
		}
	}
	release := stall(f.cfg)
	started = time.Now()
	if got := f.hook(t, away.HookEventStart); got != away.TurnUnknown {
		t.Errorf("a configuration that stalls: %q", got)
	}
	if took := time.Since(started); took > 2*time.Second {
		t.Errorf("a configuration that stalls: %s", took)
	}
	release()
	for _, args := range [][]string{{"--hook"}, {"--hook", "other"}, {"--hook", "claude-code"}, {"--hook", "claude-code", "--event", "stop"}, {"--hook", "claude-code", "--event", "turn", "more"}} {
		if code, out, errs := f.cmd(append([]string{"away", "line"}, args...)...); code != exitOK || out+errs != "" {
			t.Errorf("%v = %d %q %q", args, code, out, errs)
		}
	}
}

func TestAwayHookForAHeadlessSupervisedSession(t *testing.T) {
	f := newAwayHookFixture(t)
	f.afk(t)
	line := awayWakeLine(f.loadConfig(t, f.cfg).Loop)
	os.Unsetenv("BB_THREAD_ID")
	t.Setenv(control.SupervisedLoopVar, f.stateDir)
	if got := f.hook(t, away.HookEventTurn); got != line {
		t.Errorf("a turn Looptender started: %q", got)
	}
	t.Setenv(control.SupervisedLoopVar, filepath.Join(f.dir, "elsewhere"))
	if got := f.hook(t, away.HookEventTurn); got != "" {
		t.Errorf("another loop's marker: %q", got)
	}
}

func TestAwayHookPrintAndDoctor(t *testing.T) {
	f := newAwayHookFixture(t)
	code, out, errs := f.cmd("away", "hook", "print", "claude-code")
	if code != exitOK || errs != "" {
		t.Fatalf("print = %d %s", code, errs)
	}
	var got bytes.Buffer
	if err := json.Compact(&got, []byte(out)); err != nil {
		t.Fatal(err)
	}
	if want := `{"hooks":{"SessionStart":[{"hooks":[{"command":"looptender away line --hook claude-code --event start </dev/null 2>/dev/null || true","timeout":5,"type":"command"}]}],"UserPromptSubmit":[{"hooks":[{"command":"looptender away line --hook claude-code --event turn </dev/null 2>/dev/null || true","timeout":5,"type":"command"}]}]}}`; got.String() != want {
		t.Fatalf("printed %s", got.String())
	}
	account := filepath.Join(f.dir, "account")
	if err := os.MkdirAll(account, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", account)
	t.Chdir(f.repo)
	agent := f.loadConfig(t, f.cfg).Loop.Agent
	says := func(status, text string) {
		t.Helper()
		r := &doctorReport{}
		doctorAwayHook(r, state.Primary, agent)
		if len(r.Checks) != 1 || r.Checks[0].Status != status || !strings.Contains(r.Checks[0].Message, text) {
			t.Errorf("doctor = %+v, want %s %q", r.Checks, status, text)
		}
	}
	settings := filepath.Join(account, "settings.json")
	says("ok", "optional away hook is not in")
	write(t, settings, out, 0o600)
	says("ok", "for messages and for a start")
	write(t, settings, strings.Replace(out, "UserPromptSubmit", "Stop", 1), 0o600)
	says("warning", "Only one")
	write(t, settings, strings.Replace(out, "{", `{"disableAllHooks":true,`, 1), 0o600)
	says("unavailable", "turns all hooks off")
	write(t, settings, "{", 0o600)
	says("unavailable", "could not be read")
	os.Remove(settings)
	if err := os.Mkdir(filepath.Join(f.repo, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(f.repo, ".claude", "settings.local.json"), out, 0o600)
	says("ok", "for messages and for a start")
	t.Setenv("BB_THREAD_ID", "thr_example")
	says("unavailable", "only from this route's own BB thread")
}

func TestAwayHookVerifiesCurrentThreadBeforeReadingBB(t *testing.T) {
	f := newAwayHookFixture(t)
	f.afk(t)
	line := awayWakeLine(f.loadConfig(t, f.cfg).Loop)
	check := func(want string) {
		t.Helper()
		for _, event := range []string{away.HookEventStart, away.HookEventTurn} {
			if got := f.hook(t, event); got != want {
				t.Errorf("%s: got %q, want %q", event, got, want)
			}
		}
	}
	bind := func(id string) {
		t.Helper()
		if _, err := control.Update(f.stateDir, func(c *control.File) {
			if err := control.BindBBTarget(c, id); err != nil {
				t.Fatal(err)
			}
		}); err != nil {
			t.Fatal(err)
		}
	}
	bind("thr_next")
	check("")
	raw, err := os.ReadFile(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	write(t, f.cfg, strings.ReplaceAll(string(raw), awayHookThread, "thr_next"), 0o600)
	check("")
	if _, err := os.Stat(filepath.Join(f.bbDir, "calls")); !os.IsNotExist(err) {
		t.Error("queried BB for the previous thread")
	}
	f.supervise(t, session.Identity{Kind: "bb", ID: "thr_next"}, awayT0.Add(time.Minute))
	t.Setenv("BB_THREAD_ID", "thr_next")
	check(line)
	write(t, filepath.Join(f.stateDir, control.FileName), "{", 0o600)
	check("")
}

func TestAwayHookChecksTheActiveFallback(t *testing.T) {
	f := newAwayHookFixture(t)
	f.afk(t)
	if err := state.Save(f.stateDir, state.File{ActiveTarget: "claude-other-account"}); err != nil {
		t.Fatal(err)
	}
	if got := f.hook(t, away.HookEventStart); got != "" {
		t.Errorf("inactive primary: %q", got)
	}
	f.supervise(t, session.Identity{Kind: "bb", ID: "thr_alt"}, awayT0.Add(time.Minute))
	t.Setenv("BB_THREAD_ID", "thr_alt")
	var c control.File
	if err := control.BindBBTarget(&c, awayHookThread); err != nil {
		t.Fatal(err)
	}
	if err := control.Save(f.stateDir, c); err != nil {
		t.Fatal(err)
	}
	if got := f.hook(t, away.HookEventStart); got != "" {
		t.Errorf("ownership has not followed the fallback: %q", got)
	}
	if moved, err := control.FollowHandoff(&c, awayHookThread, c.Ownership.Generation, "thr_alt", awayT0); err != nil || !moved {
		t.Fatalf("handoff: %v %v", moved, err)
	}
	if err := control.Save(f.stateDir, c); err != nil {
		t.Fatal(err)
	}
	if got := f.hook(t, away.HookEventStart); got != awayWakeLine(f.loadConfig(t, f.cfg).Loop) {
		t.Errorf("current fallback: %q", got)
	}
}

func TestAwayHookUnknownAfterReadingBB(t *testing.T) {
	f := newAwayHookFixture(t)
	f.afk(t)
	t.Setenv("EXAMPLE_AWAY_RECORD", filepath.Join(f.awayDir, away.StateName))
	testexec.Script(t, filepath.Join(f.dir, "bin", "bb"), "#!/bin/sh\nprintf '{' > \"$EXAMPLE_AWAY_RECORD\"\necho '[]'\n")
	if got := f.hook(t, away.HookEventTurn); got != away.TurnUnknown {
		t.Errorf("changed away record: %q", got)
	}
}

func TestAwayHookChecksOwnershipAgainAfterReadingBB(t *testing.T) {
	f := newAwayHookFixture(t)
	f.afk(t)
	t.Setenv("EXAMPLE_CONTROL", filepath.Join(f.stateDir, control.FileName))
	testexec.Script(t, filepath.Join(f.dir, "bin", "bb"), "#!/bin/sh\nprintf '{' > \"$EXAMPLE_CONTROL\"\necho '[]'\n")
	if got := f.hook(t, away.HookEventTurn); got != "" {
		t.Errorf("changed control record: %q", got)
	}
}
