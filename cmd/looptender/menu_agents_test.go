package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
)

func TestMenuOpenForAnAgentStartsALimitedMenuAndCountsIt(t *testing.T) {
	f := newMenuOpenFake(t, "darwin", false, true)
	t.Setenv("BB_THREAD_ID", "thr_example0001")
	rec := openMenu(context.Background(), f.dir)
	if rec.Outcome != menuOpenStarted || rec.AskedBy != menuOpenByAgent || !rec.Limited || rec.Caller == "" || strings.Contains(rec.Caller, "thr_example0001") {
		t.Fatalf("%+v", rec)
	}
	if len(f.launched) != 1 || !f.forAgent[0] || f.verified != 1 || f.desktops != 1 {
		t.Fatalf("launched %v for agent %v, verified %d, desktop %d", f.launched, f.forAgent, f.verified, f.desktops)
	}
	if saved := f.saved(); saved == nil || *saved != rec {
		t.Fatalf("saved %+v, returned %+v", saved, rec)
	}
	agents, problem := readMenuAgents(f.dir)
	if problem != "" || len(agents.Starts) != 1 || !agents.Starts[0].Equal(f.now) || agents.UnknownAt != nil || agents.Off || agents.QuitFromMenuAt != nil {
		t.Fatalf("%+v %q", agents, problem)
	}
	raw, err := os.ReadFile(filepath.Join(f.dir, menuAgentsFile))
	if err != nil || strings.Contains(string(raw), "thr_example0001") {
		t.Fatalf("%s %v", raw, err)
	}
}

func TestMenuOpenLaunchArgumentsAreFixed(t *testing.T) {
	app := "/example/builds/b1/LooptenderMenu.app"
	if got := menuOpenLaunchArguments(app, false); !slices.Equal(got, []string{"-g", app}) {
		t.Fatalf("for a person: %v", got)
	}
	if got := menuOpenLaunchArguments(app, true); !slices.Equal(got, []string{"-g", app, "--args", "--opened-for-agent"}) {
		t.Fatalf("for an agent: %v", got)
	}
	if menuOpenAgentWord != "--opened-for-agent" {
		t.Fatal("the fixed word changed; the menu app reads the same word")
	}
}

func TestMenuOpenForAnAgentIsSpacedAndCapped(t *testing.T) {
	f := newMenuOpenFake(t, "darwin", false, true)
	open := func() menuOpenRecord {
		t.Helper()
		rec := openMenu(context.Background(), f.dir)
		delete(f.alive, f.beatPID)
		f.beatPID++
		return rec
	}
	if rec := open(); rec.Outcome != menuOpenStarted {
		t.Fatalf("first: %+v", rec)
	}
	f.now = f.now.Add(9*time.Minute + 59*time.Second)
	if rec := open(); rec.Outcome != menuOpenRefused || rec.Reason != menuOpenTooSoon {
		t.Fatalf("inside ten minutes: %+v", rec)
	}
	f.now = f.now.Add(time.Second)
	for i := 2; i <= menuAgentsDaily; i++ {
		if rec := open(); rec.Outcome != menuOpenStarted {
			t.Fatalf("start %d: %+v", i, rec)
		}
		f.now = f.now.Add(menuAgentsGap)
	}
	if rec := open(); rec.Outcome != menuOpenRefused || rec.Reason != menuOpenDayCap {
		t.Fatalf("after the day's cap: %+v", rec)
	}
	if len(f.launched) != menuAgentsDaily {
		t.Fatalf("launched %d times", len(f.launched))
	}
	f.now = f.now.Add(menuAgentsDay)
	if rec := open(); rec.Outcome != menuOpenStarted {
		t.Fatalf("a day later: %+v", rec)
	}
	if agents, _ := readMenuAgents(f.dir); len(agents.Starts) != 1 {
		t.Fatalf("old starts were kept: %+v", agents)
	}
	if menuAgentsGap != 10*time.Minute || menuAgentsDaily != 6 || menuAgentsDay != 24*time.Hour {
		t.Fatal("the limits changed; the rule and the documents name these numbers")
	}
}

func TestMenuOpenForAnAgentNeverFollowsAStartItCouldNotConfirm(t *testing.T) {
	for name, arrange := range map[string]func(*menuOpenFake){
		"no heartbeat":       func(f *menuOpenFake) { f.beatPID = 0 },
		"the launcher fails": func(f *menuOpenFake) { f.launchOK = false },
	} {
		t.Run(name, func(t *testing.T) {
			f := newMenuOpenFake(t, "darwin", false, true)
			arrange(f)
			if rec := openMenu(context.Background(), f.dir); rec.Outcome != menuOpenUnknown || menuOpenExit(rec) != exitFailed {
				t.Fatalf("%+v", rec)
			}
			agents, _ := readMenuAgents(f.dir)
			if agents.UnknownAt == nil || len(agents.Starts) != 1 {
				t.Fatalf("an unknown start was not kept and counted: %+v", agents)
			}
			f.launchOK, f.beatPID = true, 4242
			f.now = f.now.Add(2 * time.Hour)
			rec := openMenu(context.Background(), f.dir)
			if rec.Outcome != menuOpenRefused || rec.Reason != menuOpenEarlier || len(f.launched) != 1 {
				t.Fatalf("a second start followed an unknown one: %+v, launched %d", rec, len(f.launched))
			}
			if line := menuOpenLine(rec, f.dir); !strings.Contains(line, "agents do not try again") {
				t.Fatalf("%q", line)
			}

			menuLoginByPerson = func() bool { return true }
			if rec := openMenu(context.Background(), f.dir); rec.Outcome != menuOpenStarted || rec.Limited || f.forAgent[len(f.forAgent)-1] {
				t.Fatalf("a person's own request: %+v", rec)
			}
			if agents, _ := readMenuAgents(f.dir); agents.UnknownAt != nil {
				t.Fatalf("a person's menu did not clear the unknown start: %+v", agents)
			}
		})
	}
}

func TestMenuQuitFromItsOwnMenuHoldsAgentsUntilAPersonOpensIt(t *testing.T) {
	f := newMenuOpenFake(t, "darwin", false, true)
	run := func(args ...string) (int, string) {
		var out bytes.Buffer
		code := run(context.Background(), args, &out, &out)
		return code, out.String()
	}
	if code, out := run("menu", "quit-recorded", "--pid", "100"); code != exitOK || out != "" {
		t.Fatalf("%d %q", code, out)
	}
	for _, args := range [][]string{{"menu", "quit-recorded"}, {"menu", "quit-recorded", "--pid", "0"}, {"menu", "quit-recorded", "--pid", "100", "extra"}, {"menu", "quit-recorded", "--pid", "100", "--panel-directory", f.dir}} {
		if code, _ := run(args...); code != exitUsage {
			t.Errorf("%v: %d", args, code)
		}
	}
	f.now = f.now.Add(48 * time.Hour)
	if rec := openMenu(context.Background(), f.dir); rec.Outcome != menuOpenRefused || rec.Reason != menuOpenQuit || len(f.launched) != 0 {
		t.Fatalf("an agent reopened a menu that was quit: %+v", rec)
	}

	beat := func(pid string, marked, person bool) {
		t.Helper()
		menuLoginByPerson = func() bool { return person }
		if marked {
			t.Setenv(menuOriginVar, menuOriginAgent)
		} else {
			os.Unsetenv(menuOriginVar)
		}
		if code, out := run("panel", "notify", "heartbeat", "--pid", pid, "--panel-directory", f.dir); code != exitOK {
			t.Fatalf("heartbeat: %d %q", code, out)
		}
	}
	held := func() bool {
		agents, problem := readMenuAgents(f.dir)
		if problem != "" {
			t.Fatal(problem)
		}
		return agents.QuitFromMenuAt != nil
	}
	t.Setenv(menuOriginVar, "")
	beat("100", false, true)
	if !held() {
		t.Fatal("the last heartbeat of the menu that was quit cleared its own quit")
	}
	beat("200", true, false)
	if !held() {
		t.Fatal("a limited menu's heartbeat cleared the quit")
	}
	var last notifyMenuBeat
	if !notifyRead(f.dir, notifyMenuFile, &last) || !last.Limited {
		t.Fatalf("a limited menu's heartbeat does not say so: %+v", last)
	}
	beat("200", false, false)
	if !held() {
		t.Fatal("a heartbeat sent from an agent's session cleared the quit")
	}
	beat("300", false, true)
	if held() {
		t.Fatal("a menu a person opened did not clear the quit")
	}
	var fresh notifyMenuBeat
	if !notifyRead(f.dir, notifyMenuFile, &fresh) || fresh.Limited || fresh.PID != 300 {
		t.Fatalf("a person's menu is marked limited: %+v", fresh)
	}
	menuLoginByPerson = func() bool { return false }
	delete(f.alive, 300)
	f.alive[f.beatPID] = false
	f.now = f.now.Add(time.Hour)
	if rec := openMenu(context.Background(), f.dir); rec.Outcome != menuOpenStarted {
		t.Fatalf("after a person opened the menu once: %+v", rec)
	}
}

func TestMenuAgentsSettingOnlyAPersonTurnsOn(t *testing.T) {
	f := newMenuOpenFake(t, "darwin", false, true)
	run := func(person bool, args ...string) (int, string) {
		menuLoginByPerson = func() bool { return person }
		var out bytes.Buffer
		code := menuCommand(env{context.Background(), &out, &out}, args)
		return code, out.String()
	}
	if code, out := run(false, "agents", "status"); code != exitOK || out != menuAgentsOnLine+"\n" {
		t.Fatalf("default: %d %q", code, out)
	}
	if _, err := os.Lstat(filepath.Join(f.dir, menuAgentsFile)); err == nil {
		t.Fatal("status wrote the setting")
	}
	if code, out := run(false, "agents", "off"); code != exitOK || out != menuAgentsOffLine+"\n" {
		t.Fatalf("off from an agent's session: %d %q", code, out)
	}
	if code, out := run(false, "agents", "on"); code != exitFailed || !strings.Contains(out, "refused, nothing changed") || !strings.Contains(out, "a person's step") {
		t.Fatalf("on from an agent's session: %d %q", code, out)
	}
	if rec := openMenu(context.Background(), f.dir); rec.Reason != menuOpenAgentsOff {
		t.Fatalf("%+v", rec)
	}
	var st menuAgentsStatus
	if code, out := run(false, "agents", "status", "--json"); code != exitOK || json.Unmarshal([]byte(out), &st) != nil || !st.Off || st.MayOpen {
		t.Fatalf("status --json: %d %q", code, out)
	}
	if code, out := run(true, "agents", "on"); code != exitOK || out != menuAgentsOnLine+"\n" {
		t.Fatalf("on by a person: %d %q", code, out)
	}
	for _, args := range [][]string{{"agents"}, {"agents", "maybe"}, {"agents", "on", "--json"}, {"agents", "on", "extra"}, {"agents", "off", "--panel-directory", f.dir}, {"agents", "status", "--panel-directory", f.dir}} {
		if code, _ := run(true, args...); code != exitUsage {
			t.Errorf("%v: %d", args, code)
		}
	}

	path := filepath.Join(f.dir, menuAgentsFile)
	for content, problem := range map[string]string{"{": menuLoginProblemUnreadable, `{"version":2}`: menuLoginProblemNewer} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if code, out := run(true, "agents", "on"); code != exitFailed {
			t.Fatalf("on over a record read as %s: %d %q", problem, code, out)
		}
		if got, _ := os.ReadFile(path); string(got) != content {
			t.Fatalf("a record read as %s was rewritten by on: %s", problem, got)
		}
		if st := readMenuAgentsStatus(f.dir, f.now); st.MayOpen || st.Problem != problem {
			t.Fatalf("%+v", st)
		}
		menuLoginByPerson = func() bool { return false }
		if rec := openMenu(context.Background(), f.dir); rec.Reason != menuOpenNoSetting || len(f.launched) != 0 {
			t.Fatalf("%+v", rec)
		}
	}
	if err := os.WriteFile(path, []byte(`{"version":2}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _ := run(false, "agents", "off"); code != exitFailed {
		t.Fatal("off rewrote a record from a newer build")
	}
	if got, _ := os.ReadFile(path); string(got) != `{"version":2}` {
		t.Fatalf("a record from a newer build was rewritten by off: %s", got)
	}
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out := run(false, "agents", "off"); code != exitOK || out != menuAgentsOffLine+"\n" {
		t.Fatalf("off over a damaged record: %d %q", code, out)
	}
}

func TestMenuAgentsRecordFormat(t *testing.T) {
	at := time.Date(2027, 1, 2, 9, 0, 0, 0, time.UTC)
	rec := menuAgentsRecord{Version: 1, Off: true, ChangedAt: &at, Starts: []time.Time{at}, UnknownAt: &at, QuitFromMenuAt: &at, QuitPID: 100}
	want := `{"version":1,"off":true,"changedAt":"2027-01-02T09:00:00Z","starts":["2027-01-02T09:00:00Z"],"unknownAt":"2027-01-02T09:00:00Z","quitFromMenuAt":"2027-01-02T09:00:00Z","quitPid":100}`
	if got, err := json.Marshal(rec); err != nil || string(got) != want {
		t.Fatalf("written as %s (%v)", got, err)
	}
	if got, err := json.Marshal(menuAgentsRecord{Version: 1}); err != nil || string(got) != `{"version":1}` {
		t.Fatalf("an empty record: %s (%v)", got, err)
	}
	if menuAgentsVersion != 1 || menuAgentsFile != "menu-agents.json" {
		t.Fatal("the record's name or version changed; change the saved-state policy with it")
	}
}

func TestMenuOpenReadsTheSessionsLoopControls(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*control.File)
		want   string
	}{
		{"enabled", func(f *control.File) { f.Enabled = true }, ""},
		{"stopped", func(f *control.File) { f.Enabled, f.Stop = true, true }, menuOpenLoopHeld},
		{"paused", func(f *control.File) { f.Enabled, f.Paused = true, true }, menuOpenLoopHeld},
		{"waiting for a person", func(f *control.File) { f.Enabled, f.AwaitingUser = true, true }, menuOpenLoopHeld},
		{"no record", nil, menuOpenLoopHeld},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.change != nil {
				if _, err := control.Update(dir, tc.change); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv(control.SupervisedLoopVar, dir)
			if got := menuOpenLoop(); got != tc.want {
				t.Fatalf("%q, want %q", got, tc.want)
			}
		})
	}
	t.Run("a record that cannot be read", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, control.FileName), []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv(control.SupervisedLoopVar, dir)
		if got := menuOpenLoop(); got != menuOpenLoopHeld {
			t.Fatalf("%q", got)
		}
	})
	t.Run("an empty marker", func(t *testing.T) {
		t.Setenv(control.SupervisedLoopVar, "")
		if got := menuOpenLoop(); got != menuOpenLoopHeld {
			t.Fatalf("%q", got)
		}
	})
	t.Run("the earlier marker name", func(t *testing.T) {
		os.Unsetenv(control.SupervisedLoopVar)
		t.Setenv("KEEPGOING_SUPERVISED_LOOP", t.TempDir())
		if got := menuOpenLoop(); got != menuOpenLoopHeld {
			t.Fatalf("%q", got)
		}
	})
}

func TestMenuOpenForAPersonSaysWhenTheRunningMenuIsLimited(t *testing.T) {
	f := newMenuOpenFake(t, "darwin", true, true)
	f.alive[100] = true
	if err := notifyWrite(f.dir, notifyMenuFile, notifyMenuBeat{Version: 1, At: f.now, Notifying: true, PID: 100, Limited: true}); err != nil {
		t.Fatal(err)
	}
	rec := openMenu(context.Background(), f.dir)
	if rec.Outcome != menuOpenRunning || !rec.Limited || len(f.launched) != 0 || !strings.Contains(menuOpenLine(rec, f.dir), "already running, limited") {
		t.Fatalf("%+v %q", rec, menuOpenLine(rec, f.dir))
	}
	if lines := menuStatusLines(readMenuStatus(f.dir), f.dir); !strings.Contains(lines[0], "running, limited") {
		t.Fatalf("%v", lines)
	}
	menuLoginByPerson = func() bool { return false }
	agent := openMenu(context.Background(), f.dir)
	if agent.Outcome != menuOpenRunning || menuOpenLine(agent, f.dir) != "Menu: already running." {
		t.Fatalf("%+v", agent)
	}
	if saved := f.saved(); saved == nil || saved.AskedBy != menuOpenByPerson {
		t.Fatalf("an agent's request that started nothing replaced the record: %+v", saved)
	}
}
