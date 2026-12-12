//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/sessionopen"
	"github.com/looptender/looptender/internal/testexec"
)

type openFixture struct {
	*doctorFixture
	record string
	cli    string
}

func newOpenFixture(t *testing.T, adapter string, settings map[string]any) *openFixture {
	t.Helper()
	f := &openFixture{doctorFixture: newDoctorFixture(t)}
	f.record = filepath.Join(f.root, "stand-in.out")
	f.cli = filepath.Join(f.root, "stand-in-cli")
	testexec.Script(t, f.cli, "#!/bin/sh\n{ printf 'args:%s\\n' \"$*\"; printf 'pwd:%s\\n' \"$PWD\"; printf 'claude:%s\\n' \"$CLAUDE_CONFIG_DIR\"; printf 'codex:%s\\n' \"$CODEX_HOME\"; printf 'grok:%s\\n' \"$GROK_HOME\"; } > "+f.record+"\n")
	work := filepath.Join(f.root, "work")
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}
	work, _ = filepath.EvalSymlinks(work)
	delete(f.loop, "bb")
	delete(f.loop, "provider")
	s := map[string]any{"cli": f.cli, "workdir": work}
	for k, v := range settings {
		s[k] = v
	}
	f.loop["adapter"] = adapter
	f.loop[adapter] = s
	f.save(t)
	if err := control.Save(f.state, control.File{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	f.saveSession(t, adapter == "antigravity" || settings["transport"] == "acp")
	old, oldURL, oldPoll := openByPerson, openURLCommand, openPoll
	openByPerson, openURLCommand, openPoll = func() bool { return true }, f.cli, 10*time.Millisecond
	t.Cleanup(func() { openByPerson, openURLCommand, openPoll = old, oldURL, oldPoll })
	home := filepath.Join(f.root, "home")
	t.Setenv("HOME", home)
	return f
}

func (f *openFixture) target() string { return filepath.Join(f.state, "targets", "primary") }

func (f *openFixture) saveSession(t *testing.T, acp bool) {
	t.Helper()
	if err := os.MkdirAll(f.target(), 0o700); err != nil {
		t.Fatal(err)
	}
	name, body := "session", openExampleSession+"\n"
	if acp {
		b, _ := json.Marshal(map[string]any{"version": 1, "sessionId": openExampleSession})
		name, body = "acp-session.json", string(b)
	}
	if err := os.WriteFile(filepath.Join(f.target(), name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (f *openFixture) open(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := run(context.Background(), append([]string{"open", "-c", f.config}, args...), &out, &errOut)
	return code, out.String(), errOut.String()
}

func (f *openFixture) report(t *testing.T) openReport {
	t.Helper()
	code, out, errOut := f.open(t, "--json")
	var r openReport
	if code != 0 || json.Unmarshal([]byte(out), &r) != nil {
		t.Fatalf("open --json: %d %s %s", code, out, errOut)
	}
	return r
}

func (f *openFixture) recorded(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(f.record)
	if err != nil {
		t.Fatalf("the stand-in was not run: %v", err)
	}
	return string(b)
}

func (f *openFixture) pause(t *testing.T) {
	t.Helper()
	if err := control.Save(f.state, control.File{Enabled: true, Paused: true, Note: openPersonNote}); err != nil {
		t.Fatal(err)
	}
}

func (f *openFixture) holdTurn(t *testing.T) func() {
	t.Helper()
	rec, _ := json.Marshal(map[string]any{"pid": 0, "startedAt": time.Now().UTC(), "argv0": "stand-in", "liveness": "lock"})
	if err := os.WriteFile(filepath.Join(f.target(), "run.json"), rec, 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := lock.AcquireNamed(f.target(), "turn")
	if err != nil {
		t.Fatal(err)
	}
	return func() { l.Release() }
}

func TestOpenEveryProviderWithAStandIn(t *testing.T) {
	for _, tc := range []struct {
		adapter  string
		settings map[string]any
		way      string
		args     string
	}{
		{"claude", nil, "claude-code-terminal", "--resume " + openExampleSession},
		{"codex", nil, "codex-terminal", "resume " + openExampleSession},
		{"codex", nil, "codex-app", "codex://threads/" + openExampleSession},
		{"antigravity", nil, "antigravity-terminal", "--conversation " + openExampleSession},
		{"cursor", map[string]any{"transport": "acp"}, "grok-build-terminal", "--resume " + openExampleSession},
	} {
		t.Run(tc.way, func(t *testing.T) {
			old := openGOOS
			openGOOS = "darwin"
			t.Cleanup(func() { openGOOS = old })
			f := newOpenFixture(t, tc.adapter, tc.settings)
			r := f.report(t)
			if r.Session != openExampleSession || r.SessionState != "saved" || r.Turn != string(sessionopen.TurnNeverRun) || r.Unsupported != "" {
				t.Fatalf("report %+v", r)
			}
			f.pause(t)
			if code, out, errOut := f.open(t, "--launch", tc.way); code != 0 {
				t.Fatalf("launch: %d %s %s", code, out, errOut)
			}
			got := f.recorded(t)
			if !strings.Contains(got, "args:"+tc.args+"\n") {
				t.Fatalf("stand-in got %q, want args %q", got, tc.args)
			}
			if !strings.HasSuffix(tc.way, "-app") && !strings.Contains(got, "pwd:"+filepath.Join(f.root, "work")+"\n") {
				resolved, _ := filepath.EvalSymlinks(filepath.Join(f.root, "work"))
				if !strings.Contains(got, "pwd:"+resolved+"\n") {
					t.Fatalf("not run in the route's working directory: %q", got)
				}
			}
		})
	}
}

func TestOpenClaudeDesktopOnTheDefaultFolderOnly(t *testing.T) {
	f := newOpenFixture(t, "claude", nil)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(f.root, "example-account"))
	for _, w := range f.report(t).Ways {
		if w.ID == "claude-desktop" && (w.Allowed || w.Unavailable != "" || !w.DefaultLoginOnly) {
			t.Fatalf("desktop on the default folder: %+v", w)
		}
	}
	if code, _, errOut := f.open(t, "--launch", "claude-desktop"); code == 0 || !strings.Contains(errOut, "pause") {
		t.Fatalf("desktop before pause: %d %s", code, errOut)
	}
	f.pause(t)
	if code, out, errOut := f.open(t, "--launch", "claude-desktop"); code != 0 {
		t.Fatalf("desktop: %d %s %s", code, out, errOut)
	}
	got := f.recorded(t)
	if !strings.Contains(got, "args:--desktop --resume "+openExampleSession+"\n") || !strings.Contains(got, "claude:\n") {
		t.Fatalf("desktop launch: %q", got)
	}
}

func TestOpenUnsupportedProviderSaysSo(t *testing.T) {
	f := newOpenFixture(t, "cursor", nil)
	r := f.report(t)
	if r.Unsupported == "" || len(r.Ways) != 0 {
		t.Fatalf("%+v", r)
	}
	if code, _, errOut := f.open(t, "--launch", "grok-build-terminal"); code == 0 || !strings.Contains(errOut, "not a way") {
		t.Fatalf("unsupported launch: %d %s", code, errOut)
	}
}

func TestOpenWhileATurnRunsOffersViewingOnly(t *testing.T) {
	old := openGOOS
	openGOOS = "darwin"
	t.Cleanup(func() { openGOOS = old })
	f := newOpenFixture(t, "codex", nil)
	f.pause(t)
	release := f.holdTurn(t)
	defer release()
	r := f.report(t)
	if r.Turn != string(sessionopen.TurnRunning) {
		t.Fatalf("turn %q", r.Turn)
	}
	for _, w := range r.Ways {
		switch w.Use {
		case sessionopen.View:
			if !w.Allowed || w.Note != sessionopen.NoteViewWhileTurn {
				t.Errorf("view way %+v", w)
			}
		case sessionopen.Continue:
			if w.Allowed || w.Note != sessionopen.ReasonRunning {
				t.Errorf("continue way offered while a turn runs: %+v", w)
			}
		}
	}
	if code, _, errOut := f.open(t, "--launch", "codex-terminal"); code == 0 || !strings.Contains(errOut, "A turn is running") {
		t.Fatalf("continue while running: %d %s", code, errOut)
	}
	if _, err := os.Stat(f.record); !os.IsNotExist(err) {
		t.Fatal("the stand-in ran while a turn was running")
	}
	if code, _, errOut := f.open(t, "--launch", "codex-app"); code != 0 || !strings.Contains(errOut, "View only") {
		t.Fatalf("view while running: %d %s", code, errOut)
	}
	var status bytes.Buffer
	if code := run(context.Background(), []string{"status", "-c", f.config, "--json"}, &status, new(bytes.Buffer)); code != 0 {
		t.Fatal(status.String())
	}
	var st statusOut
	if json.Unmarshal(status.Bytes(), &st) != nil || st.TargetSession == nil || st.TargetSession.Turn != "running" || st.TargetSession.ID != openExampleSession || !st.TargetSession.PersonOpen {
		t.Fatalf("status during a running turn: %+v", st.TargetSession)
	}
}

func TestOpenPauseThenContinue(t *testing.T) {
	f := newOpenFixture(t, "claude", nil)
	if code, _, errOut := f.open(t, "--launch", "claude-code-terminal"); code == 0 || !strings.Contains(errOut, "Pause the loop first") {
		t.Fatalf("continue before pause: %d %s", code, errOut)
	}
	release := f.holdTurn(t)
	go func() {
		time.Sleep(150 * time.Millisecond)
		release()
	}()
	code, out, errOut := f.open(t, "--pause", "--wait", "10s", "--json")
	var r openReport
	if code != 0 || json.Unmarshal([]byte(out), &r) != nil {
		t.Fatalf("pause: %d %s %s", code, out, errOut)
	}
	if !r.Paused || !r.PersonOpen || r.Turn != string(sessionopen.TurnNotRunning) || r.Outcome != "paused" || r.HandBack == "" {
		t.Fatalf("after pause %+v", r)
	}
	ctl, err := control.Load(f.state)
	if err != nil || !ctl.Paused || ctl.Note != openPersonNote || ctl.Stop || ctl.AwaitingUser {
		t.Fatalf("pause was not an ordinary pause: %+v", ctl)
	}
	if code, _, errOut := f.open(t, "--launch", "claude-code-terminal"); code != 0 || !strings.Contains(errOut, "hand the session back") {
		t.Fatalf("continue after pause: %d %s", code, errOut)
	}
	if !strings.Contains(f.recorded(t), "args:--resume "+openExampleSession) {
		t.Fatal(f.recorded(t))
	}
}

func TestOpenPauseWaitsAndReportsATurnThatDoesNotEnd(t *testing.T) {
	f := newOpenFixture(t, "claude", nil)
	release := f.holdTurn(t)
	defer release()
	code, _, errOut := f.open(t, "--pause", "--wait", "50ms")
	if code == 0 || !strings.Contains(errOut, "still running") {
		t.Fatalf("%d %s", code, errOut)
	}
	if ctl, _ := control.Load(f.state); !ctl.Paused {
		t.Fatal("the pause was not kept")
	}
}

func TestOpenRefusesAnAgentSession(t *testing.T) {
	f := newOpenFixture(t, "claude", nil)
	openByPerson = reviewLevelByPerson
	t.Setenv("BB_THREAD_ID", "thr_example")
	before, _ := control.Load(f.state)
	for _, args := range [][]string{{"--pause"}, {"--launch", "claude-code-terminal"}} {
		if code, _, errOut := f.open(t, args...); code == 0 || !strings.Contains(errOut, "only a person") {
			t.Fatalf("%v: %d %s", args, code, errOut)
		}
	}
	if after, _ := control.Load(f.state); after.Paused != before.Paused || after.Note != before.Note {
		t.Fatalf("a refused request changed the loop: %+v", after)
	}
	if _, err := os.Stat(f.record); !os.IsNotExist(err) {
		t.Fatal("the stand-in ran for an agent session")
	}
	if code, out, _ := f.open(t); code != 0 || !strings.Contains(out, openExampleSession) {
		t.Fatalf("reading is open to every caller: %d %s", code, out)
	}
}

func TestOpenRouteOnANonDefaultConfigDirectory(t *testing.T) {
	old := openGOOS
	openGOOS = "darwin"
	t.Cleanup(func() { openGOOS = old })
	account := t.TempDir()
	f := newOpenFixture(t, "claude", map[string]any{"env": map[string]string{"CLAUDE_CONFIG_DIR": account}})
	r := f.report(t)
	for _, w := range r.Ways {
		if w.Setup != openClaudeSetupText {
			t.Errorf("%s: a folder never set up is not flagged: %q", w.ID, w.Setup)
		}
		if w.ID == "claude-desktop" && (w.Allowed || w.Note != sessionopen.DesktopOtherFolder) {
			t.Errorf("desktop offered on another login: %+v", w)
		}
	}
	f.pause(t)
	if code, _, errOut := f.open(t, "--launch", "claude-desktop"); code == 0 || !strings.Contains(errOut, "different conversation") {
		t.Fatalf("desktop on another login: %d %s", code, errOut)
	}
	if _, err := os.Stat(f.record); !os.IsNotExist(err) {
		t.Fatal("Claude desktop was launched for an account folder")
	}
	if code, _, errOut := f.open(t, "--launch", "claude-code-terminal"); code != 0 || !strings.Contains(errOut, "first-run setup") {
		t.Fatalf("terminal: %d %s", code, errOut)
	}
	if got := f.recorded(t); !strings.Contains(got, "claude:"+account+"\n") {
		t.Fatalf("the route's config directory was not passed: %q", got)
	}
	if err := os.WriteFile(filepath.Join(account, ".claude.json"), []byte(`{"hasCompletedOnboarding":true,"oauthAccount":{"emailAddress":"person@example.com"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, _ := f.open(t, "--json")
	if code != 0 || strings.Contains(out, "first-run setup") || strings.Contains(out, "example.com") {
		t.Fatalf("set-up folder: %s", out)
	}
}
