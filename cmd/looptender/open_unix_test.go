//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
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
	for _, name := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME", "GROK_HOME"} {
		t.Setenv(name, "/accounts/example-person-shell")
	}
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
	if err := writeOpenMarker(f.state); err != nil {
		t.Fatal(err)
	}
}

func (f *openFixture) command(t *testing.T, args ...string) {
	t.Helper()
	var out, errOut bytes.Buffer
	if code := run(context.Background(), append([]string{args[0], "-c", f.config}, args[1:]...), &out, &errOut); code != 0 {
		t.Fatalf("%v: %d %s %s", args, code, out.String(), errOut.String())
	}
}

func controlWithout(t *testing.T, b []byte, lift bool) control.File {
	t.Helper()
	var c control.File
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	c.UpdatedAt = time.Time{}
	if lift {
		c.Paused = false
	}
	return c
}

func (f *openFixture) recordHome(t *testing.T, name, value string) {
	t.Helper()
	file, body := "session-home.json", ""
	if settings, _ := f.loop["cursor"].(map[string]any); name == "GROK_HOME" && settings["transport"] == "acp" {
		file, body = "acp-grok-home", value+"\n"
	} else {
		b, _ := json.Marshal(map[string]any{"version": 1, "name": name, "value": value})
		body = string(b)
	}
	if err := os.WriteFile(filepath.Join(f.target(), file), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (f *openFixture) control(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(f.state, control.FileName))
	if err != nil {
		t.Fatal(err)
	}
	return b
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
		home     string
		way      string
		args     string
		env      string
	}{
		{"claude", nil, "CLAUDE_CONFIG_DIR", "claude-code-terminal", "--resume " + openExampleSession, "claude:\n"},
		{"codex", nil, "CODEX_HOME", "codex-terminal", "resume " + openExampleSession, "codex:\n"},
		{"codex", nil, "CODEX_HOME", "codex-app", "codex://threads/" + openExampleSession, ""},
		{"antigravity", nil, "", "antigravity-terminal", "--conversation " + openExampleSession, ""},
		{"cursor", map[string]any{"transport": "acp"}, "GROK_HOME", "grok-build-terminal", "--resume " + openExampleSession, "grok:/accounts/example-grok\n"},
		{"cursor", nil, "GROK_HOME", "grok-build-terminal", "--resume " + openExampleSession, "grok:/accounts/example-grok\n"},
	} {
		t.Run(tc.way, func(t *testing.T) {
			old := openGOOS
			openGOOS = "darwin"
			t.Cleanup(func() { openGOOS = old })
			f := newOpenFixture(t, tc.adapter, tc.settings)
			switch tc.home {
			case "GROK_HOME":
				f.recordHome(t, tc.home, "/accounts/example-grok")
			case "":
			default:
				f.recordHome(t, tc.home, "")
			}
			r := f.report(t)
			if r.Session != openExampleSession || r.SessionState != "saved" || r.Turn != string(sessionopen.TurnNeverRun) || r.Unsupported != "" {
				t.Fatalf("report %+v", r)
			}
			f.pause(t)
			if code, out, errOut := f.open(t, "--launch", tc.way); code != 0 {
				t.Fatalf("launch: %d %s %s", code, out, errOut)
			}
			got := f.recorded(t)
			if !strings.Contains(got, "args:"+tc.args+"\n") || !strings.Contains(got, tc.env) {
				t.Fatalf("stand-in got %q, want args %q and %q", got, tc.args, tc.env)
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

func TestOpenUnverifiedWaysSaySo(t *testing.T) {
	f := newOpenFixture(t, "antigravity", nil)
	code, out, _ := f.open(t)
	if code != 0 || !strings.Contains(out, "antigravity-terminal: Antigravity CLI (terminal; unverified)") || !strings.Contains(out, "has not been tried") {
		t.Fatalf("%d %s", code, out)
	}
	f.pause(t)
	if code, _, errOut := f.open(t, "--launch", "antigravity-terminal"); code != 0 || !strings.Contains(errOut, "Unverified:") {
		t.Fatalf("%d %s", code, errOut)
	}
}

func TestOpenClaudeDesktopOnTheDefaultFolderOnly(t *testing.T) {
	f := newOpenFixture(t, "claude", nil)
	f.recordHome(t, "CLAUDE_CONFIG_DIR", "")
	for _, w := range f.report(t).Ways {
		if w.ID == "claude-desktop" && (w.Allowed || w.Unavailable != "" || !w.DefaultLoginOnly) {
			t.Fatalf("desktop on the default folder: %+v", w)
		}
	}
	if code, _, errOut := f.open(t, "--launch", "claude-desktop"); code == 0 || !strings.Contains(errOut, "Pause it first") {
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

func TestOpenAppNeedsTheRecordedFolder(t *testing.T) {
	old := openGOOS
	openGOOS = "darwin"
	t.Cleanup(func() { openGOOS = old })
	for _, tc := range []struct {
		adapter, env, app string
	}{
		{"claude", "CLAUDE_CONFIG_DIR", "claude-desktop"},
		{"codex", "CODEX_HOME", "codex-app"},
	} {
		t.Run(tc.app, func(t *testing.T) {
			f := newOpenFixture(t, tc.adapter, nil)
			f.pause(t)
			for _, step := range []struct {
				record bool
				value  string
				want   string
			}{
				{false, "", sessionopen.FolderNotOnRecord},
				{true, "/accounts/example-daemon", "Withheld: this session was saved under its own"},
			} {
				if step.record {
					f.recordHome(t, tc.env, step.value)
				}
				for _, w := range f.report(t).Ways {
					if w.ID == tc.app && (w.Allowed || !strings.HasPrefix(w.Note, step.want)) {
						t.Fatalf("record=%v %q: %+v", step.record, step.value, w)
					}
				}
				if code, _, _ := f.open(t, "--launch", tc.app); code == 0 {
					t.Fatalf("record=%v %q: the app was launched", step.record, step.value)
				}
				if _, err := os.Stat(f.record); !os.IsNotExist(err) {
					t.Fatal("the app was started")
				}
			}
		})
	}
}

func TestOpenUnsupportedProviderSaysSo(t *testing.T) {
	f := newOpenFixture(t, "claude", nil)
	delete(f.loop, "claude")
	f.loop["adapter"] = "process"
	f.loop["process"] = map[string]any{"status_command": []string{f.cli}, "resume_command": []string{f.cli}}
	f.save(t)
	r := f.report(t)
	if r.Unsupported == "" || len(r.Ways) != 0 {
		t.Fatalf("%+v", r)
	}
	if code, _, errOut := f.open(t, "--launch", "grok-build-terminal"); code == 0 || !strings.Contains(errOut, "not a way") {
		t.Fatalf("unsupported launch: %d %s", code, errOut)
	}
}

func TestOpenWhileATurnRunsOffersNothingToTypeInto(t *testing.T) {
	old := openGOOS
	openGOOS = "darwin"
	t.Cleanup(func() { openGOOS = old })
	f := newOpenFixture(t, "codex", nil)
	f.recordHome(t, "CODEX_HOME", "")
	f.pause(t)
	release := f.holdTurn(t)
	defer release()
	r := f.report(t)
	if r.Turn != string(sessionopen.TurnRunning) || len(r.Ways) != 2 {
		t.Fatalf("report %+v", r)
	}
	for _, w := range r.Ways {
		if w.Allowed || w.Note != sessionopen.ReasonRunning {
			t.Errorf("offered while a turn runs: %+v", w)
		}
	}
	for _, way := range []string{"codex-terminal", "codex-app"} {
		if code, _, errOut := f.open(t, "--launch", way); code == 0 || !strings.Contains(errOut, "A turn is running") {
			t.Fatalf("%s while running: %d %s", way, code, errOut)
		}
	}
	if _, err := os.Stat(f.record); !os.IsNotExist(err) {
		t.Fatal("the stand-in ran while a turn was running")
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

func TestOpenPauseThenContinueAndHandBack(t *testing.T) {
	f := newOpenFixture(t, "claude", nil)
	if code, _, errOut := f.open(t, "--launch", "claude-code-terminal"); code == 0 || !strings.Contains(errOut, "Pause it first") {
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
	if !r.Held || !r.PersonOpen || r.Turn != string(sessionopen.TurnNotRunning) || r.Outcome != "paused" || !strings.Contains(r.HandBack, "open --hand-back") {
		t.Fatalf("after pause %+v", r)
	}
	ctl, err := control.Load(f.state)
	if err != nil || !ctl.Paused || ctl.Note != openPersonNote || ctl.Stop || ctl.AwaitingUser {
		t.Fatalf("pause was not an ordinary pause: %+v", ctl)
	}
	if code, _, errOut := f.open(t, "--launch", "claude-code-terminal"); code != 0 || !strings.Contains(errOut, "open --hand-back") {
		t.Fatalf("continue after pause: %d %s", code, errOut)
	}
	if !strings.Contains(f.recorded(t), "args:--resume "+openExampleSession) {
		t.Fatal(f.recorded(t))
	}
	if _, err := control.Update(f.state, func(c *control.File) { c.AwaitingUser = true }); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = f.open(t, "--hand-back")
	if code != 0 || !strings.Contains(out, "still awaiting user") {
		t.Fatalf("hand back: %d %s %s", code, out, errOut)
	}
	ctl, _ = control.Load(f.state)
	if ctl.Paused || ctl.Note != "" || !ctl.AwaitingUser {
		t.Fatalf("hand back cleared more than its own pause: %+v", ctl)
	}
	if code, _, errOut := f.open(t, "--hand-back"); code == 0 || !strings.Contains(errOut, "nothing to hand back") {
		t.Fatalf("second hand back: %d %s", code, errOut)
	}
}

func TestOpenPauseNeverChangesAnExistingHoldOrNote(t *testing.T) {
	for _, tc := range []struct {
		name string
		ctl  control.File
		held bool
	}{
		{"await-user", control.File{Enabled: true, AwaitingUser: true, Note: "fictional question for the person"}, true},
		{"stop", control.File{Enabled: true, Stop: true, Note: "fictional stop reason"}, true},
		{"person's own pause", control.File{Enabled: true, Paused: true, Note: "fictional own pause"}, true},
		{"note only", control.File{Enabled: true, Note: "fictional note"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newOpenFixture(t, "claude", nil)
			if err := control.Save(f.state, tc.ctl); err != nil {
				t.Fatal(err)
			}
			before := f.control(t)
			code, out, errOut := f.open(t, "--pause", "--wait", "1s", "--json")
			if after := f.control(t); !bytes.Equal(before, after) {
				t.Fatalf("control changed:\n%s\n%s", before, after)
			}
			if !tc.held {
				if code == 0 || !strings.Contains(errOut, "nothing was changed") {
					t.Fatalf("pause over a note: %d %s", code, errOut)
				}
				return
			}
			var r openReport
			if code != 0 || json.Unmarshal([]byte(out), &r) != nil || r.Outcome != "already_held" || r.PersonOpen || r.HandBack != "" || !strings.Contains(errOut, "already") {
				t.Fatalf("pause on a hold: %d %s %s", code, out, errOut)
			}
			if code, _, errOut := f.open(t, "--hand-back"); code == 0 || !strings.Contains(errOut, "nothing to hand back") {
				t.Fatalf("hand back of someone else's hold: %d %s", code, errOut)
			}
			if code, _, errOut := f.open(t, "--launch", "claude-code-terminal"); code != 0 || !strings.Contains(errOut, "changed nothing") {
				t.Fatalf("open on the existing hold: %d %s", code, errOut)
			}
			if after := f.control(t); !bytes.Equal(before, after) {
				t.Fatalf("control changed after opening:\n%s\n%s", before, after)
			}
		})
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
	if ctl, _ := control.Load(f.state); !ctl.Paused || ctl.Note != openPersonNote {
		t.Fatal("the pause was not kept")
	}
}

func TestOpenRefusesAnAgentSession(t *testing.T) {
	f := newOpenFixture(t, "claude", nil)
	openByPerson = reviewLevelByPerson
	t.Setenv("BB_THREAD_ID", "thr_example")
	before := f.control(t)
	for _, args := range [][]string{{"--pause"}, {"--launch", "claude-code-terminal"}, {"--hand-back"}} {
		if code, _, errOut := f.open(t, args...); code == 0 || !strings.Contains(errOut, "only a person") {
			t.Fatalf("%v: %d %s", args, code, errOut)
		}
	}
	if !bytes.Equal(before, f.control(t)) {
		t.Fatal("a refused request changed the loop")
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
	f.recordHome(t, "CLAUDE_CONFIG_DIR", account)
	r := f.report(t)
	for _, w := range r.Ways {
		switch w.ID {
		case "claude-code-terminal":
			if w.Setup != sessionopen.ClaudeSetupNote {
				t.Errorf("no first-run setup note: %+v", w)
			}
		case "claude-desktop":
			if w.Allowed || w.Note != sessionopen.DesktopOtherFolder {
				t.Errorf("desktop offered on another folder: %+v", w)
			}
		}
	}
	if _, out, _ := f.open(t); strings.Contains(out, "--desktop") {
		t.Fatalf("a withheld command is printed: %s", out)
	}
	f.pause(t)
	if code, _, errOut := f.open(t, "--launch", "claude-desktop"); code == 0 || !strings.Contains(errOut, "different conversation") {
		t.Fatalf("desktop on another folder: %d %s", code, errOut)
	}
	if _, err := os.Stat(f.record); !os.IsNotExist(err) {
		t.Fatal("Claude desktop was launched for an account folder")
	}
	if code, _, errOut := f.open(t, "--launch", "claude-code-terminal"); code != 0 || !strings.Contains(errOut, "first-run setup") {
		t.Fatalf("terminal: %d %s", code, errOut)
	}
	if got := f.recorded(t); !strings.Contains(got, "claude:"+account+"\n") {
		t.Fatalf("the session's config directory was not passed: %q", got)
	}
}

func TestOpenHandBackLiftsOnlyItsPauseAfterANewerNote(t *testing.T) {
	for _, tc := range []struct {
		name   string
		args   []string
		lifted bool
		says   string
	}{
		{"await-user with a question", []string{"await-user", "--note", "fictional question for the person"}, true, "still awaiting user"},
		{"stop with a note", []string{"stop", "--note", "fictional stop reason"}, true, "still stop requested"},
		{"pause with a person's note", []string{"pause", "--note", "fictional newer pause"}, false, "paused again"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newOpenFixture(t, "claude", nil)
			if code, out, errOut := f.open(t, "--pause", "--wait", "1s"); code != 0 {
				t.Fatalf("pause: %d %s %s", code, out, errOut)
			}
			f.command(t, tc.args...)
			if r := f.report(t); !r.PersonOpen || r.HandBack == "" {
				t.Fatalf("a newer note hid the person's pause: %+v", r)
			}
			before := f.control(t)
			code, out, errOut := f.open(t, "--hand-back")
			if code != 0 || !strings.Contains(out, tc.says) {
				t.Fatalf("hand back: %d %s %s", code, out, errOut)
			}
			after := f.control(t)
			if want, got := controlWithout(t, before, tc.lifted), controlWithout(t, after, false); !reflect.DeepEqual(want, got) {
				t.Fatalf("hand back changed more than its own pause:\n%s\n%s", before, after)
			}
			if r := f.report(t); r.PersonOpen {
				t.Fatalf("still open by a person after hand back: %+v", r)
			}
			if _, err := os.Stat(openMarkerPath(f.state)); !os.IsNotExist(err) {
				t.Fatalf("marker left: %v", err)
			}
		})
	}
}

func TestOpenAnOrdinaryResumeEndsThePersonsHold(t *testing.T) {
	f := newOpenFixture(t, "claude", nil)
	if code, out, errOut := f.open(t, "--pause", "--wait", "1s"); code != 0 {
		t.Fatalf("pause: %d %s %s", code, out, errOut)
	}
	f.command(t, "resume")
	if _, err := os.Stat(openMarkerPath(f.state)); !os.IsNotExist(err) {
		t.Fatalf("marker left after resume: %v", err)
	}
	f.command(t, "pause", "--note", "fictional later pause")
	if r := f.report(t); r.PersonOpen {
		t.Fatalf("a later pause reads as a person's: %+v", r)
	}
}
