package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type menuOpenFake struct {
	t        *testing.T
	dir      string
	now      time.Time
	alive    map[int]bool
	verify   string
	desktop  string
	launchOK bool
	beatPID  int
	launched []string
	verified int
	desktops int
}

func newMenuOpenFake(t *testing.T, goos string, person, withApp bool) *menuOpenFake {
	t.Helper()
	f := &menuOpenFake{
		t:        t,
		dir:      menuLoginWorld(t, goos, person),
		now:      time.Date(2027, 1, 2, 9, 0, 0, 0, time.UTC),
		alive:    map[int]bool{},
		launchOK: true,
		beatPID:  4242,
	}
	menuLoginInstall(t, withApp)
	old := menuOpenSys
	t.Cleanup(func() { menuOpenSys = old })
	menuOpenSys = menuOpenSystem{
		verifyApp: func(_ context.Context, app, program string) string {
			f.verified++
			if filepath.Base(app) != "LooptenderMenu.app" || program != "LooptenderMenu" {
				t.Errorf("verified %q as %q", app, program)
			}
			return f.verify
		},
		desktop: func(context.Context) string {
			f.desktops++
			return f.desktop
		},
		launch: func(_ context.Context, app string) error {
			f.launched = append(f.launched, app)
			if !f.launchOK {
				return errors.New("the launcher failed")
			}
			if f.beatPID != 0 {
				f.beat(f.beatPID, f.now)
			}
			return nil
		},
		alive: func(pid int) bool { return f.alive[pid] },
		now:   func() time.Time { return f.now },
		sleep: func(d time.Duration) { f.now = f.now.Add(d) },
	}
	return f
}

func (f *menuOpenFake) beat(pid int, at time.Time) {
	f.t.Helper()
	f.alive[pid] = true
	if err := notifyWrite(f.dir, notifyMenuFile, notifyMenuBeat{Version: 1, At: at, Notifying: true, PID: pid}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *menuOpenFake) saved() *menuOpenRecord {
	f.t.Helper()
	rec, problem := readMenuOpenRecord(f.dir)
	if problem != "" {
		f.t.Fatalf("saved record: %s", problem)
	}
	return rec
}

func TestDecideMenuOpen(t *testing.T) {
	ready := menuOpenFacts{os: "darwin", person: true, app: "/example/builds/b1/LooptenderMenu.app"}
	with := func(change func(*menuOpenFacts)) menuOpenFacts {
		f := ready
		change(&f)
		return f
	}
	for _, tc := range []struct {
		name  string
		facts menuOpenFacts
		want  menuOpenDecision
	}{
		{"a person at the computer", ready, menuOpenDecision{launch: true}},
		{"linux", with(func(f *menuOpenFacts) { f.os = "linux" }), menuOpenDecision{outcome: menuOpenRefused, reason: menuOpenNoSystem}},
		{"windows, even with a menu said to be running", with(func(f *menuOpenFacts) { f.os, f.running = "windows", true }), menuOpenDecision{outcome: menuOpenRefused, reason: menuOpenNoSystem}},
		{"an agent's session", with(func(f *menuOpenFacts) { f.person = false }), menuOpenDecision{outcome: menuOpenRefused, reason: menuOpenAgentAsked}},
		{"an agent's session while a menu runs", with(func(f *menuOpenFacts) { f.person, f.running = false, true }), menuOpenDecision{outcome: menuOpenRefused, reason: menuOpenAgentAsked}},
		{"an install without the app", with(func(f *menuOpenFacts) { f.app = "" }), menuOpenDecision{outcome: menuOpenRefused, reason: menuOpenNoApp}},
		{"a menu already running", with(func(f *menuOpenFacts) { f.running = true }), menuOpenDecision{outcome: menuOpenRunning}},
		{"a menu already running wins over a remote login", with(func(f *menuOpenFacts) { f.running, f.desktop = true, "a remote login" }), menuOpenDecision{outcome: menuOpenRunning}},
		{"an app that fails its checks", with(func(f *menuOpenFacts) { f.appProblem = "the app's signature does not verify" }), menuOpenDecision{outcome: menuOpenRefused, reason: menuOpenAppFailed}},
		{"no desktop session", with(func(f *menuOpenFacts) { f.desktop = "a remote login" }), menuOpenDecision{outcome: menuOpenRefused, reason: menuOpenNoDesktop}},
		{"a record this build cannot use", with(func(f *menuOpenFacts) { f.recordProblem = menuLoginProblemNewer }), menuOpenDecision{outcome: menuOpenRefused, reason: menuOpenNoRecord}},
	} {
		if got := decideMenuOpen(tc.facts); got != tc.want {
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestMenuOpenStartsTheInstalledAppOnceForAPerson(t *testing.T) {
	f := newMenuOpenFake(t, "darwin", true, true)
	rec := openMenu(context.Background(), f.dir)
	if rec.Outcome != menuOpenStarted || rec.AskedBy != menuOpenByPerson || rec.Caller != "" || rec.Build != "example-build" {
		t.Fatalf("%+v", rec)
	}
	if len(f.launched) != 1 || filepath.Base(f.launched[0]) != "LooptenderMenu.app" || filepath.Base(filepath.Dir(f.launched[0])) != "example-build" {
		t.Fatalf("launched %v", f.launched)
	}
	if saved := f.saved(); saved == nil || *saved != rec {
		t.Fatalf("saved %+v, want %+v", saved, rec)
	}
	if line := menuOpenLine(rec); line != "Menu: opened. It is in the menu bar." || menuOpenExit(rec) != exitOK {
		t.Fatalf("%q", line)
	}

	again := openMenu(context.Background(), f.dir)
	if again.Outcome != menuOpenRunning || len(f.launched) != 1 || f.verified != 1 {
		t.Fatalf("second request: %+v, launched %d, verified %d", again, len(f.launched), f.verified)
	}
	if menuOpenLine(again) != "Menu: already running." || menuOpenExit(again) != exitOK {
		t.Fatalf("%q", menuOpenLine(again))
	}
}

func TestMenuOpenTreatsAnOldOrDeadHeartbeatAsNoMenu(t *testing.T) {
	t.Run("a heartbeat older than the fresh window", func(t *testing.T) {
		f := newMenuOpenFake(t, "darwin", true, true)
		f.beat(100, f.now.Add(-notifyMenuFresh))
		if rec := openMenu(context.Background(), f.dir); rec.Outcome != menuOpenStarted || len(f.launched) != 1 {
			t.Fatalf("%+v, launched %d", rec, len(f.launched))
		}
	})
	t.Run("a fresh heartbeat of a process that is gone", func(t *testing.T) {
		f := newMenuOpenFake(t, "darwin", true, true)
		f.beat(100, f.now.Add(-time.Minute))
		f.alive[100] = false
		if rec := openMenu(context.Background(), f.dir); rec.Outcome != menuOpenStarted || len(f.launched) != 1 {
			t.Fatalf("%+v, launched %d", rec, len(f.launched))
		}
	})
}

func TestMenuOpenNeverRetriesAStartItCannotConfirm(t *testing.T) {
	for name, arrange := range map[string]func(*menuOpenFake){
		"no heartbeat from a new menu": func(f *menuOpenFake) { f.beatPID = 0 },
		"the launcher fails":           func(f *menuOpenFake) { f.launchOK = false },
		"only the earlier process beats": func(f *menuOpenFake) {
			f.beat(100, f.now.Add(-notifyMenuFresh))
			f.beatPID = 100
			f.alive[100] = true
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newMenuOpenFake(t, "darwin", true, true)
			arrange(f)
			start := f.now
			rec := openMenu(context.Background(), f.dir)
			if rec.Outcome != menuOpenUnknown || len(f.launched) != 1 {
				t.Fatalf("%+v, launched %d", rec, len(f.launched))
			}
			if f.launchOK && f.now.Sub(start) < menuOpenWait {
				t.Fatalf("waited %v, want %v", f.now.Sub(start), menuOpenWait)
			}
			if saved := f.saved(); saved == nil || saved.Outcome != menuOpenUnknown {
				t.Fatalf("saved %+v", saved)
			}
			if line := menuOpenLine(rec); !strings.Contains(line, "could not be confirmed and was not retried") || menuOpenExit(rec) != exitFailed {
				t.Fatalf("%q", line)
			}
		})
	}
}

func TestMenuOpenRefusesWithoutStartingAnything(t *testing.T) {
	for _, tc := range []struct {
		name            string
		goos            string
		person, withApp bool
		arrange         func(*menuOpenFake)
		reason, line    string
		recorded        bool
	}{
		{"an agent's session", "darwin", false, true, nil, menuOpenAgentAsked, "The person can open it themselves: run looptender menu open in their own terminal", true},
		{"an agent's session while a menu runs", "darwin", false, true, func(f *menuOpenFake) { f.beat(100, f.now) }, menuOpenAgentAsked, "run looptender menu open", true},
		{"linux", "linux", true, true, nil, menuOpenNoSystem, "There is no menu app on this system. Open Studio with `looptender panel`.", false},
		{"windows", "windows", true, false, nil, menuOpenNoSystem, "There is no menu app on this system.", false},
		{"an install without the app", "darwin", true, false, nil, menuOpenNoApp, "this install has no menu app", false},
		{"an app that fails its checks", "darwin", true, true, func(f *menuOpenFake) { f.verify = "the app's signature does not verify" }, menuOpenAppFailed, "did not pass its checks", true},
		{"a remote login", "darwin", true, true, func(f *menuOpenFake) { f.desktop = "a remote login" }, menuOpenNoDesktop, "no desktop session", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newMenuOpenFake(t, tc.goos, tc.person, tc.withApp)
			if tc.arrange != nil {
				tc.arrange(f)
			}
			rec := openMenu(context.Background(), f.dir)
			if rec.Outcome != menuOpenRefused || rec.Reason != tc.reason || len(f.launched) != 0 {
				t.Fatalf("%+v, launched %d", rec, len(f.launched))
			}
			if line := menuOpenLine(rec); !strings.Contains(line, tc.line) || menuOpenExit(rec) != exitFailed {
				t.Fatalf("%q", line)
			}
			if !tc.person && (f.verified != 0 || f.desktops != 0 || rec.AskedBy != menuOpenByAgent) {
				t.Fatalf("an agent's request ran checks or was recorded as a person's: %+v, %d, %d", rec, f.verified, f.desktops)
			}
			if saved := f.saved(); (saved != nil) != tc.recorded {
				t.Fatalf("saved %+v, want recorded %v", saved, tc.recorded)
			}
		})
	}
}

func TestMenuOpenRecordsAnAgentByAHashAndNeverTheThread(t *testing.T) {
	f := newMenuOpenFake(t, "darwin", false, true)
	t.Setenv("BB_THREAD_ID", "thr_example0001")
	rec := openMenu(context.Background(), f.dir)
	raw, err := os.ReadFile(filepath.Join(f.dir, menuOpenFile))
	if err != nil {
		t.Fatal(err)
	}
	if rec.Caller == "" || rec.Caller != panelCallerHash() || strings.Contains(string(raw), "thr_example0001") {
		t.Fatalf("%+v %s", rec, raw)
	}
}

func TestMenuOpenLeavesARecordItCannotReadAlone(t *testing.T) {
	for name, content := range map[string]string{
		"a newer version": `{"version":2,"at":"2027-01-02T08:00:00Z","askedBy":"person","outcome":"started","later":true}`,
		"not a record":    `[`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newMenuOpenFake(t, "darwin", true, true)
			path := filepath.Join(f.dir, menuOpenFile)
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			rec := openMenu(context.Background(), f.dir)
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if rec.Outcome != menuOpenRefused || rec.Reason != menuOpenNoRecord || len(f.launched) != 0 || string(after) != content {
				t.Fatalf("%+v, launched %d, file %q", rec, len(f.launched), after)
			}
			st := readMenuStatus(f.dir)
			if st.Problem == "" || st.Last != nil {
				t.Fatalf("%+v", st)
			}
		})
	}
}

type menuOpenProcs map[int]struct {
	parent int
	uid    int
	env    []string
	hidden bool
}

func (p menuOpenProcs) parent(pid int) (int, int, error) {
	proc, ok := p[pid]
	if !ok {
		return 0, 0, errors.New("no such process")
	}
	return proc.parent, proc.uid, nil
}

func (p menuOpenProcs) environ(pid int) ([]string, error) {
	if p[pid].hidden {
		return nil, errors.New("not readable")
	}
	return p[pid].env, nil
}

func TestMenuOpenSeesARemoteLoginAmongTheParents(t *testing.T) {
	if menuOpenSSH([]string{"HOME=/Users/example", "SSH_TTY="}) || !menuOpenSSH([]string{"SSH_CONNECTION=192.0.2.1 50000 192.0.2.2 22"}) || !menuOpenSSH([]string{"SSH_CLIENT=192.0.2.1 50000 22"}) || !menuOpenSSH([]string{"SSH_TTY=/dev/ttys004"}) {
		t.Fatal("the remote login markers were not read as expected")
	}
	for _, tc := range []struct {
		name  string
		procs menuOpenProcs
		want  bool
	}{
		{"a local terminal", menuOpenProcs{30: {parent: 20, uid: 501}, 20: {parent: 1, uid: 501, env: []string{"TERM=xterm"}}}, false},
		{"a shell started over a remote login", menuOpenProcs{30: {parent: 20, uid: 501}, 20: {parent: 10, uid: 501, hidden: true}, 10: {parent: 1, uid: 501, env: []string{"SSH_CONNECTION=192.0.2.1 50000 192.0.2.2 22"}}}, true},
		{"another user's parent is not read", menuOpenProcs{30: {parent: 20, uid: 501}, 20: {parent: 1, uid: 0, env: []string{"SSH_TTY=/dev/ttys004"}}}, false},
	} {
		if got := menuOpenChainSSH(tc.procs, 30, 501); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestMenuOpenAndStatusCommands(t *testing.T) {
	run := func(f *menuOpenFake, args ...string) (int, string) {
		var out bytes.Buffer
		code := menuCommand(env{context.Background(), &out, &out}, append(args, "--panel-directory", f.dir))
		return code, out.String()
	}
	f := newMenuOpenFake(t, "darwin", true, true)
	if code, out := run(f, "status"); code != exitOK || out != "Menu: not running. Open it with looptender menu open.\nLast request: none recorded.\n" {
		t.Fatalf("status before any request: %d %q", code, out)
	}
	if code, out := run(f, "open"); code != exitOK || out != "Menu: opened. It is in the menu bar.\n" {
		t.Fatalf("open: %d %q", code, out)
	}
	if code, out := run(f, "status"); code != exitOK || out != "Menu: running.\nLast request: 2027-01-02T09:00:00Z, by a person: started.\n" {
		t.Fatalf("status after a start: %d %q", code, out)
	}
	var st menuStatus
	code, out := run(f, "status", "--json")
	if code != exitOK || json.Unmarshal([]byte(out), &st) != nil || !st.Offered || !st.Installed || !st.Running || st.Last == nil || st.Last.Outcome != menuOpenStarted {
		t.Fatalf("status --json: %d %q", code, out)
	}
	for _, args := range [][]string{{"open", "--json"}, {"open", "extra"}, {"open", "--app", "/example/Other.app"}, {"status", "extra"}} {
		if code, _ := run(f, args...); code != exitUsage {
			t.Errorf("%v: exit %d, want usage", args, code)
		}
	}
	if len(f.launched) != 1 {
		t.Fatalf("launched %d times", len(f.launched))
	}

	agent := newMenuOpenFake(t, "darwin", false, true)
	if code, out := run(agent, "open"); code != exitFailed || !strings.Contains(out, "The person can open it themselves: run looptender menu open") {
		t.Fatalf("open from an agent's session: %d %q", code, out)
	}
	if code, out := run(agent, "status"); code != exitOK || !strings.Contains(out, "by an agent's session: refused, agent session.") {
		t.Fatalf("status after an agent's request: %d %q", code, out)
	}

	linux := newMenuOpenFake(t, "linux", true, false)
	if code, out := run(linux, "status"); code != exitOK || out != "There is no menu app on this system. Open Studio with `looptender panel`.\n" {
		t.Fatalf("status on linux: %d %q", code, out)
	}
	if code, out := run(linux, "open"); code != exitFailed || out != "There is no menu app on this system. Open Studio with `looptender panel`.\n" {
		t.Fatalf("open on linux: %d %q", code, out)
	}
}

func TestInitOffersTheMenuOnlyToAPersonAtATerminal(t *testing.T) {
	offer := func(f *menuOpenFake, o initOptions, answer string) string {
		t.Helper()
		base := f.dir
		old := panelStateBase
		panelStateBase = func() (string, error) { return base, nil }
		t.Cleanup(func() { panelStateBase = old })
		f.dir = panelClientsDir("")
		var out bytes.Buffer
		e := env{context.Background(), &out, &out}
		o.prompter = initPrompter{e: e, r: bufio.NewReader(strings.NewReader(answer))}
		initMenuOpen(e, o)
		return out.String()
	}
	for _, tc := range []struct {
		name            string
		person, withApp bool
		options         initOptions
		running         bool
		answer          string
		asked           bool
		launches        int
		last            string
	}{
		{"return means yes", true, true, initOptions{terminal: true}, false, "\n", true, 1, "Menu: opened. It is in the menu bar.\n"},
		{"yes", true, true, initOptions{terminal: true}, false, "Yes\n", true, 1, "Menu: opened. It is in the menu bar.\n"},
		{"no", true, true, initOptions{terminal: true}, false, "no\n", true, 0, menuOpenNotAskedLine + "\n"},
		{"an unclear answer opens nothing", true, true, initOptions{terminal: true}, false, "later\n", true, 0, menuOpenNotAskedLine + "\n"},
		{"no answer at all", true, true, initOptions{terminal: true}, false, "", true, 0, ""},
		{"a run that cannot ask", true, true, initOptions{}, false, "yes\n", false, 0, menuOpenNotAskedLine + "\n"},
		{"--no-menu", true, true, initOptions{terminal: true, noMenu: true}, false, "yes\n", false, 0, ""},
		{"an agent's session", false, true, initOptions{terminal: true}, false, "yes\n", false, 0, ""},
		{"a menu already running", true, true, initOptions{terminal: true}, true, "yes\n", false, 0, ""},
		{"an install without the app", true, false, initOptions{terminal: true}, false, "yes\n", false, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newMenuOpenFake(t, "darwin", tc.person, tc.withApp)
			base := f.dir
			if tc.running {
				old := panelStateBase
				panelStateBase = func() (string, error) { return base, nil }
				f.dir = panelClientsDir("")
				panelStateBase = old
				f.beat(100, f.now)
				f.dir = base
			}
			out := offer(f, tc.options, tc.answer)
			if strings.Contains(out, menuOpenQuestion) != tc.asked || len(f.launched) != tc.launches || !strings.HasSuffix(out, tc.last) || (tc.last == "" && !tc.asked && out != "") {
				t.Fatalf("%q, launched %d", out, len(f.launched))
			}
		})
	}
}
