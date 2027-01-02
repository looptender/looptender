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

func menuLoginWorld(t *testing.T, goos string, person bool) string {
	t.Helper()
	oldOS, oldPerson := menuLoginOS, menuLoginByPerson
	menuLoginOS, menuLoginByPerson = goos, func() bool { return person }
	t.Cleanup(func() { menuLoginOS, menuLoginByPerson = oldOS, oldPerson })
	return t.TempDir()
}

func menuLoginInstall(t *testing.T, withApp bool) {
	t.Helper()
	build := filepath.Join(t.TempDir(), "builds", "example-build")
	if err := os.MkdirAll(build, 0o700); err != nil {
		t.Fatal(err)
	}
	if withApp {
		if err := os.MkdirAll(filepath.Join(build, "LooptenderMenu.app"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	exe := filepath.Join(build, "looptender")
	if err := os.WriteFile(exe, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	old := menuLoginExecutable
	menuLoginExecutable = func() (string, error) { return exe, nil }
	t.Cleanup(func() { menuLoginExecutable = old })
}

func TestMenuLoginRecordIsOffUntilAPersonSaysYes(t *testing.T) {
	dir := menuLoginWorld(t, "darwin", true)
	menuLoginInstall(t, true)
	now := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	on, off := true, false

	if st := readMenuLoginState(dir); !st.Offered || st.StartAtLogin || st.Asked || st.Problem != "" {
		t.Fatalf("a missing record must read as offered, off and not asked: %+v", st)
	}
	if _, err := setMenuLogin(dir, menuLoginChange{on: &on, from: menuLoginFromTerminal}, false, now); !errors.Is(err, errMenuLoginNotPerson) {
		t.Fatalf("turning on from an agent's session must be refused: %v", err)
	}
	if _, err := setMenuLogin(dir, menuLoginChange{answer: true, from: menuLoginFromMenu}, false, now); !errors.Is(err, errMenuLoginNotPerson) {
		t.Fatalf("answering not-now from an agent's session must be refused: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, menuLoginFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a refused change must write nothing: %v", err)
	}
	st, err := setMenuLogin(dir, menuLoginChange{on: &off, from: menuLoginFromTerminal}, false, now)
	if err != nil || st.StartAtLogin || st.Asked {
		t.Fatalf("anyone may turn it off, and that must not count as the person's answer: %+v %v", st, err)
	}
	st, err = setMenuLogin(dir, menuLoginChange{on: &on, from: menuLoginFromMenu}, true, now)
	if err != nil || !st.StartAtLogin || !st.Asked {
		t.Fatalf("a person's yes must turn it on and count as asked: %+v %v", st, err)
	}
	rec, problem := readMenuLoginRecord(dir)
	if problem != "" || rec.Version != 1 || rec.AnsweredFrom != menuLoginFromMenu || rec.ChangedFrom != menuLoginFromMenu || rec.AskedAt == nil || !rec.AskedAt.Equal(now) {
		t.Fatalf("unexpected record: %+v %q", rec, problem)
	}
	st, err = setMenuLogin(dir, menuLoginChange{on: &off, from: menuLoginFromSystem}, false, now.Add(time.Hour))
	if err != nil || st.StartAtLogin || !st.Asked {
		t.Fatalf("the system's list turning it off must keep the answer: %+v %v", st, err)
	}
	rec, _ = readMenuLoginRecord(dir)
	if rec.AnsweredFrom != menuLoginFromMenu || rec.ChangedFrom != menuLoginFromSystem {
		t.Fatalf("unexpected record after the system turned it off: %+v", rec)
	}
	info, err := os.Stat(filepath.Join(dir, menuLoginFile))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the record must be private: %v %v", info, err)
	}
}

func TestMenuLoginNotNowIsAskedOnceAndStaysOff(t *testing.T) {
	dir := menuLoginWorld(t, "darwin", true)
	st, err := setMenuLogin(dir, menuLoginChange{answer: true, from: menuLoginFromStudio}, true, time.Now())
	if err != nil || st.StartAtLogin || !st.Asked {
		t.Fatalf("not-now must leave it off and count as asked: %+v %v", st, err)
	}
}

func TestMenuLoginFromIsAClosedList(t *testing.T) {
	dir := menuLoginWorld(t, "darwin", true)
	menuLoginInstall(t, true)
	on, off := true, false
	for _, c := range []menuLoginChange{
		{on: &on, from: menuLoginFromSystem},
		{answer: true, from: menuLoginFromSystem},
		{on: &off, from: "example"},
		{on: &on, from: ""},
	} {
		if _, err := setMenuLogin(dir, c, true, time.Now()); !errors.Is(err, errMenuLoginFrom) {
			t.Errorf("from %q must be refused: %v", c.from, err)
		}
	}
}

func TestMenuLoginUnreadableRecordIsNeverOverwritten(t *testing.T) {
	on := true
	for name, tc := range map[string]struct{ body, problem string }{
		"not json":      {"{", menuLoginProblemUnreadable},
		"no version":    {`{"startAtLogin":true}`, menuLoginProblemUnreadable},
		"newer version": {`{"version":2,"startAtLogin":true}`, menuLoginProblemNewer},
	} {
		t.Run(name, func(t *testing.T) {
			dir := menuLoginWorld(t, "darwin", true)
			menuLoginInstall(t, true)
			path := filepath.Join(dir, menuLoginFile)
			if err := os.WriteFile(path, []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			st := readMenuLoginState(dir)
			if st.StartAtLogin || st.Asked || st.Problem != tc.problem {
				t.Fatalf("must read as off with problem %q: %+v", tc.problem, st)
			}
			if _, err := setMenuLogin(dir, menuLoginChange{on: &on, from: menuLoginFromTerminal}, true, time.Now()); !errors.Is(err, errMenuLoginUnusable) {
				t.Fatalf("a change must be refused: %v", err)
			}
			if got, _ := os.ReadFile(path); string(got) != tc.body {
				t.Fatalf("the file was changed: %q", got)
			}
		})
	}
}

func TestMenuLoginIsNotOfferedOffMacOS(t *testing.T) {
	for _, goos := range []string{"linux", "windows"} {
		dir := menuLoginWorld(t, goos, true)
		on := true
		if st := readMenuLoginState(dir); st.Offered {
			t.Errorf("%s: must not be offered", goos)
		}
		if _, err := setMenuLogin(dir, menuLoginChange{on: &on, from: menuLoginFromTerminal}, true, time.Now()); err == nil || err.Error() != menuLoginNotOffered {
			t.Errorf("%s: turning on must say it is not offered: %v", goos, err)
		}
		var out, errOut bytes.Buffer
		if code := menuCommand(env{context.Background(), &out, &errOut}, []string{"login", "status", "--panel-directory", dir}); code != exitOK || strings.TrimSpace(out.String()) != menuLoginNotOffered {
			t.Errorf("%s: status said %q %q (%d)", goos, out.String(), errOut.String(), code)
		}
	}
}

func TestMenuLoginCommand(t *testing.T) {
	run := func(person bool, dir string, args ...string) (int, string, string) {
		menuLoginByPerson = func() bool { return person }
		var out, errOut bytes.Buffer
		code := menuCommand(env{context.Background(), &out, &errOut}, append(args, "--panel-directory", dir))
		return code, out.String(), errOut.String()
	}
	dir := menuLoginWorld(t, "darwin", true)
	menuLoginInstall(t, true)

	if code, out, _ := run(false, dir, "login", "status"); code != exitOK || !strings.Contains(out, "has not been answered yet") {
		t.Fatalf("status before any answer: %d %q", code, out)
	}
	if code, _, errOut := run(false, dir, "login", "on"); code != exitFailed || !strings.Contains(errOut, "refused, nothing changed") || !strings.Contains(errOut, "a person's step") {
		t.Fatalf("on from an agent's session: %d %q", code, errOut)
	}
	if code, _, errOut := run(false, dir, "login", "not-now"); code != exitFailed || !strings.Contains(errOut, "a person's step") {
		t.Fatalf("not-now from an agent's session: %d %q", code, errOut)
	}
	if code, out, _ := run(true, dir, "login", "on", "--from", "menu"); code != exitOK || !strings.HasPrefix(out, "Start at login: on.") {
		t.Fatalf("on from a person: %d %q", code, out)
	}
	var st menuLoginState
	code, out, _ := run(false, dir, "login", "status", "--json")
	if code != exitOK || json.Unmarshal([]byte(out), &st) != nil || !st.Offered || !st.StartAtLogin || !st.Asked {
		t.Fatalf("status --json: %d %q", code, out)
	}
	if code, out, _ := run(false, dir, "login", "off"); code != exitOK || strings.TrimSpace(out) != "Start at login: off." {
		t.Fatalf("off from an agent's session: %d %q", code, out)
	}
	for _, args := range [][]string{{"login"}, {"bogus"}, {"login", "maybe"}, {"login", "on", "extra"}, {"login", "on", "--json"}, {"login", "on", "--from", "system"}} {
		if code, _, _ := run(true, dir, args...); code != exitUsage {
			t.Errorf("%v: exit %d, want usage", args, code)
		}
	}
}

func TestInitAsksAboutStartAtLoginOnlyAPersonAtATerminal(t *testing.T) {
	ask := func(t *testing.T, person, terminal bool, answer string) (string, *menuLoginState) {
		t.Helper()
		dir := filepath.Join(t.TempDir(), "state")
		old := panelStateBase
		panelStateBase = func() (string, error) { return dir, nil }
		t.Cleanup(func() { panelStateBase = old })
		menuLoginByPerson = func() bool { return person }
		var out bytes.Buffer
		e := env{context.Background(), &out, &out}
		o := initOptions{terminal: terminal, prompter: initPrompter{e: e, r: bufio.NewReader(strings.NewReader(answer))}}
		initMenuLogin(e, o)
		return out.String(), readMenuLoginState(panelClientsDir(""))
	}

	t.Run("an agent is told and nothing is recorded", func(t *testing.T) {
		menuLoginWorld(t, "darwin", false)
		menuLoginInstall(t, true)
		out, st := ask(t, false, true, "yes\n")
		if out != menuLoginNotAsked+"\n" || st.Asked || st.StartAtLogin {
			t.Fatalf("%q %+v", out, st)
		}
	})
	t.Run("a person who presses return gets no", func(t *testing.T) {
		menuLoginWorld(t, "darwin", true)
		menuLoginInstall(t, true)
		out, st := ask(t, true, true, "\n")
		if !strings.Contains(out, menuLoginQuestion+" [no]: ") || !strings.Contains(out, menuLoginQuestionMore) || !st.Asked || st.StartAtLogin {
			t.Fatalf("%q %+v", out, st)
		}
	})
	t.Run("a person who says yes turns it on", func(t *testing.T) {
		menuLoginWorld(t, "darwin", true)
		menuLoginInstall(t, true)
		out, st := ask(t, true, true, "Yes\n")
		if !strings.Contains(out, "Start at login: on.") || !st.Asked || !st.StartAtLogin {
			t.Fatalf("%q %+v", out, st)
		}
	})
	t.Run("an unclear answer is no", func(t *testing.T) {
		menuLoginWorld(t, "darwin", true)
		menuLoginInstall(t, true)
		_, st := ask(t, true, true, "maybe\n")
		if !st.Asked || st.StartAtLogin {
			t.Fatalf("%+v", st)
		}
	})
	t.Run("not a terminal asks nothing", func(t *testing.T) {
		menuLoginWorld(t, "darwin", true)
		menuLoginInstall(t, true)
		out, st := ask(t, true, false, "yes\n")
		if out != "" || st.Asked {
			t.Fatalf("%q %+v", out, st)
		}
	})
	t.Run("an install without the menu app asks nothing", func(t *testing.T) {
		menuLoginWorld(t, "darwin", true)
		menuLoginInstall(t, false)
		out, st := ask(t, true, true, "yes\n")
		if out != "" || st.Asked {
			t.Fatalf("%q %+v", out, st)
		}
	})
	t.Run("linux asks nothing", func(t *testing.T) {
		menuLoginWorld(t, "linux", false)
		menuLoginInstall(t, true)
		out, st := ask(t, false, true, "yes\n")
		if out != "" || st.Asked {
			t.Fatalf("%q %+v", out, st)
		}
	})
}

func TestPanelListCarriesStartAtLoginOnlyOnMacOS(t *testing.T) {
	for goos, want := range map[string]bool{"darwin": true, "linux": false} {
		t.Run(goos, func(t *testing.T) {
			menuLoginWorld(t, goos, true)
			menuLoginInstall(t, true)
			_, d := newStudioWorld(t, "")
			d.panelDir = t.TempDir()
			on := true
			if want {
				if _, err := setMenuLogin(d.panelDir, menuLoginChange{on: &on, from: menuLoginFromMenu}, true, time.Now()); err != nil {
					t.Fatal(err)
				}
			}
			got := d.read(context.Background(), false).MenuLogin
			if (got != nil) != want || (want && (!got.StartAtLogin || !got.Asked)) {
				t.Fatalf("list carried %+v", got)
			}
		})
	}
}

type menuLoginProc struct {
	parent, uid int
	env         []string
	hidden      bool
}

type menuLoginProcs map[int]menuLoginProc

func (p menuLoginProcs) parent(pid int) (int, int, error) {
	proc, ok := p[pid]
	if !ok {
		return 0, 0, errors.New("no such process")
	}
	return proc.parent, proc.uid, nil
}

func (p menuLoginProcs) environ(pid int) ([]string, error) {
	if p[pid].hidden {
		return nil, errors.New("not readable")
	}
	return p[pid].env, nil
}

func menuLoginRealCheck(t *testing.T, menuEnv []string) string {
	t.Helper()
	for _, name := range completionMarkers {
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
	oldOS, oldChain := menuLoginOS, menuLoginChain
	menuLoginOS = "darwin"
	menuLoginChain = menuLoginProcs{
		os.Getpid(): {parent: 700, uid: os.Getuid(), env: []string{"HOME=/Users/example"}},
		700:         {parent: 1, uid: os.Getuid(), env: menuEnv},
	}
	t.Cleanup(func() { menuLoginOS, menuLoginChain = oldOS, oldChain })
	menuLoginInstall(t, true)
	return t.TempDir()
}

func TestMenuLoginRealPersonCheckReadsTheEnvironmentAndTheParents(t *testing.T) {
	run := func(dir string, args ...string) (int, string) {
		var out bytes.Buffer
		code := menuCommand(env{context.Background(), &out, &out}, append(args, "--panel-directory", dir))
		return code, out.String()
	}
	initAsks := func(t *testing.T) (string, *menuLoginState) {
		t.Helper()
		dir := filepath.Join(t.TempDir(), "state")
		old := panelStateBase
		panelStateBase = func() (string, error) { return dir, nil }
		t.Cleanup(func() { panelStateBase = old })
		var out bytes.Buffer
		e := env{context.Background(), &out, &out}
		initMenuLogin(e, initOptions{terminal: true, prompter: initPrompter{e: e, r: bufio.NewReader(strings.NewReader("yes\n"))}})
		return out.String(), readMenuLoginState(panelClientsDir(""))
	}
	refused := func(t *testing.T, dir string) {
		t.Helper()
		for _, verb := range []string{"on", "not-now"} {
			if code, out := run(dir, "login", verb, "--from", "menu"); code != exitFailed || !strings.Contains(out, "a person's step") {
				t.Errorf("%s: %d %q", verb, code, out)
			}
		}
		if st := readMenuLoginState(dir); st.StartAtLogin || st.Asked {
			t.Errorf("a refused change was saved: %+v", st)
		}
		out, st := initAsks(t)
		if out != menuLoginNotAsked+"\n" || st.Asked || st.StartAtLogin {
			t.Errorf("init: %q %+v", out, st)
		}
		if code, out := run(dir, "login", "off", "--from", "menu"); code != exitOK || strings.TrimSpace(out) != "Start at login: off, and the setup question has not been answered yet." {
			t.Errorf("off must stay open to anyone: %d %q", code, out)
		}
	}

	t.Run("no marker anywhere is a person", func(t *testing.T) {
		dir := menuLoginRealCheck(t, []string{"HOME=/Users/example"})
		if code, out := run(dir, "login", "on", "--from", "menu"); code != exitOK || !strings.HasPrefix(out, "Start at login: on.") {
			t.Fatalf("%d %q", code, out)
		}
		out, st := initAsks(t)
		if !strings.Contains(out, menuLoginQuestion) || !st.Asked || !st.StartAtLogin {
			t.Fatalf("init: %q %+v", out, st)
		}
	})
	t.Run("a parent whose environment cannot be read", func(t *testing.T) {
		dir := menuLoginRealCheck(t, nil)
		menuLoginChain = menuLoginProcs{
			os.Getpid(): {parent: 700, uid: os.Getuid(), env: []string{"HOME=/Users/example"}},
			700:         {parent: 1, uid: os.Getuid(), hidden: true},
		}
		refused(t, dir)
	})
	for _, marker := range completionMarkers {
		t.Run(marker+" in the environment", func(t *testing.T) {
			dir := menuLoginRealCheck(t, []string{"HOME=/Users/example"})
			t.Setenv(marker, "example")
			refused(t, dir)
		})
		t.Run(marker+" present and empty in the environment", func(t *testing.T) {
			dir := menuLoginRealCheck(t, []string{"HOME=/Users/example"})
			t.Setenv(marker, "")
			refused(t, dir)
		})
		t.Run(marker+" on the menu that ran the command", func(t *testing.T) {
			refused(t, menuLoginRealCheck(t, []string{"HOME=/Users/example", marker + "=example"}))
		})
	}
}

func TestMenuLoginOnNeedsAMenuAppInTheInstall(t *testing.T) {
	dir := menuLoginWorld(t, "darwin", true)
	menuLoginInstall(t, false)
	var out, errOut bytes.Buffer
	code := menuCommand(env{context.Background(), &out, &errOut}, []string{"login", "on", "--panel-directory", dir})
	if code != exitFailed || strings.TrimSpace(errOut.String()) != menuLoginNoApp || out.Len() != 0 {
		t.Fatalf("%d %q %q", code, out.String(), errOut.String())
	}
	if st := readMenuLoginState(dir); st.StartAtLogin || st.Asked {
		t.Fatalf("%+v", st)
	}
	out.Reset()
	if code := menuCommand(env{context.Background(), &out, &errOut}, []string{"login", "off", "--panel-directory", dir}); code != exitOK {
		t.Fatalf("off without a menu app: %d", code)
	}
}

func TestMenuLoginRecordsWhatTheMenuReportsAboutRegistering(t *testing.T) {
	run := func(dir string, args ...string) (int, string, menuLoginState) {
		var out bytes.Buffer
		code := menuCommand(env{context.Background(), &out, &out}, append(args, "--panel-directory", dir))
		return code, strings.TrimSpace(out.String()), *readMenuLoginState(dir)
	}
	dir := menuLoginWorld(t, "darwin", false)
	menuLoginInstall(t, true)

	if code, _, st := run(dir, "login", menuLoginReportFailed, "--from", "system", "--error", "service-management:4"); code != exitOK || st.Register != "" || st.StartAtLogin {
		t.Fatalf("a report while off must change nothing: %d %+v", code, st)
	}
	menuLoginByPerson = func() bool { return true }
	if code, out, st := run(dir, "login", "on", "--from", "menu"); code != exitOK || st.Register != menuLoginRegisterPending || !strings.Contains(out, "adds itself to Login Items") {
		t.Fatalf("on: %d %q %+v", code, out, st)
	}
	menuLoginByPerson = func() bool { return false }
	code, out, st := run(dir, "login", menuLoginReportFailed, "--from", "system", "--error", "service-management:4")
	if code != exitOK || st.Register != menuLoginRegisterFailed || st.RegisterErr != "service-management 4" || !st.StartAtLogin {
		t.Fatalf("register-failed: %d %+v", code, st)
	}
	if out != "Start at login: not registered. macOS did not add the menu to Login Items (error service-management 4). Turn it off and on again in the menu to try again." {
		t.Fatalf("%q", out)
	}
	if _, status, _ := run(dir, "login", "status"); status != out || strings.Contains(status, "Start at login: on") {
		t.Fatalf("status after a failed registration: %q", status)
	}
	code, out, st = run(dir, "login", menuLoginReportUnconfirmed, "--from", "system")
	if code != exitOK || st.Register != menuLoginRegisterUnconfirmed || st.RegisterErr != "" || !strings.HasPrefix(out, "Start at login: not confirmed.") || strings.Contains(out, "removed") {
		t.Fatalf("register-unconfirmed: %d %q %+v", code, out, st)
	}
	code, out, st = run(dir, "login", menuLoginReportRegistered, "--from", "system")
	if code != exitOK || st.Register != "" || out != "Start at login: on." || !st.Asked {
		t.Fatalf("registered: %d %q %+v", code, out, st)
	}
	for _, args := range [][]string{
		{"login", menuLoginReportRegistered},
		{"login", menuLoginReportRegistered, "--from", "menu"},
		{"login", menuLoginReportFailed, "--from", "system"},
		{"login", menuLoginReportFailed, "--from", "system", "--error", "example"},
		{"login", menuLoginReportFailed, "--from", "system", "--error", "other:12345678901"},
		{"login", menuLoginReportRegistered, "--from", "system", "--error", "other:1"},
		{"login", "off", "--error", "other:1"},
	} {
		if code, _, after := run(dir, args...); code != exitUsage || after != st {
			t.Errorf("%v: exit %d, state %+v", args, code, after)
		}
	}
	if code, _, st := run(dir, "login", "off"); code != exitOK || st.StartAtLogin || st.Register != "" {
		t.Fatalf("off: %d %+v", code, st)
	}
	raw, err := os.ReadFile(filepath.Join(dir, menuLoginFile))
	if err != nil || strings.Contains(string(raw), "register") {
		t.Fatalf("off must clear what was recorded about registering: %s %v", raw, err)
	}
}

func TestMenuLoginOffWorksWithARecordThisBuildCannotRead(t *testing.T) {
	for name, body := range map[string]string{"not json": "{", "newer version": `{"version":2,"startAtLogin":true}`} {
		t.Run(name, func(t *testing.T) {
			dir := menuLoginWorld(t, "darwin", false)
			menuLoginInstall(t, true)
			path := filepath.Join(dir, menuLoginFile)
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			code := menuCommand(env{context.Background(), &out, &out}, []string{"login", "off", "--from", "menu", "--panel-directory", dir})
			st := readMenuLoginState(dir)
			if code != exitOK || !st.OffRequested || st.Problem == "" || st.StartAtLogin {
				t.Fatalf("%d %q %+v", code, out.String(), st)
			}
			if !strings.Contains(out.String(), "off was asked for") || !strings.Contains(out.String(), "cannot be read by this build") || !strings.Contains(out.String(), "left as it is") {
				t.Fatalf("%q", out.String())
			}
			if got, _ := os.ReadFile(path); string(got) != body {
				t.Fatalf("the record was changed: %q", got)
			}
			menuLoginByPerson = func() bool { return true }
			out.Reset()
			if code := menuCommand(env{context.Background(), &out, &out}, []string{"login", "on", "--panel-directory", dir}); code != exitFailed {
				t.Fatalf("on with an unreadable record: %d %q", code, out.String())
			}
			if got, _ := os.ReadFile(path); string(got) != body {
				t.Fatalf("the record was changed by on: %q", got)
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if st := readMenuLoginState(dir); st.OffRequested || st.Problem != "" {
				t.Fatalf("the request must not outlive the unreadable record: %+v", st)
			}
			off := false
			if _, err := setMenuLogin(dir, menuLoginChange{on: &off, from: menuLoginFromTerminal}, false, time.Now()); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(dir, menuLoginOffFile)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("a saved record must remove the request: %v", err)
			}
		})
	}
}

func TestInitStartAtLoginIgnoresTypedAheadAndReportsInJSON(t *testing.T) {
	menuLoginWorld(t, "darwin", true)
	menuLoginInstall(t, true)
	dir := filepath.Join(t.TempDir(), "state")
	old := panelStateBase
	panelStateBase = func() (string, error) { return dir, nil }
	t.Cleanup(func() { panelStateBase = old })

	if got := initMenuLoginJSON(); got == nil || got.State != "not_asked" || got.StartAtLogin || got.Text != menuLoginNotAsked {
		t.Fatalf("%+v", got)
	}
	raw, err := json.Marshal(initReport{MenuLogin: initMenuLoginJSON()})
	if err != nil || !strings.Contains(string(raw), `"menuLogin":{"state":"not_asked","startAtLogin":false,"text":"Start at login: not asked.`) {
		t.Fatalf("%s %v", raw, err)
	}

	typed := bufio.NewReader(strings.NewReader("yes\n"))
	if _, err := typed.Peek(1); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	e := env{context.Background(), &out, &out}
	initMenuLogin(e, initOptions{terminal: true, prompter: initPrompter{e: e, r: typed}})
	if st := readMenuLoginState(panelClientsDir("")); st.Asked || st.StartAtLogin {
		t.Fatalf("input typed before the question answered it: %+v %q", st, out.String())
	}

	if _, err := setMenuLogin(panelClientsDir(""), menuLoginChange{answer: true, from: menuLoginFromTerminal}, true, time.Now()); err != nil {
		t.Fatal(err)
	}
	if got := initMenuLoginJSON(); got != nil {
		t.Fatalf("an answered question must not be reported as not asked: %+v", got)
	}
	menuLoginOS = "linux"
	if got := initMenuLoginJSON(); got != nil {
		t.Fatalf("linux: %+v", got)
	}
}

func TestSetMenuLoginItselfNeedsAMenuAppToTurnOn(t *testing.T) {
	dir := menuLoginWorld(t, "darwin", true)
	menuLoginInstall(t, false)
	on, off := true, false
	for _, from := range []string{menuLoginFromStudio, menuLoginFromMenu, menuLoginFromInit, menuLoginFromTerminal} {
		if st, err := setMenuLogin(dir, menuLoginChange{on: &on, from: from}, true, time.Now()); !errors.Is(err, errMenuLoginNoApp) || st.StartAtLogin {
			t.Fatalf("on from %s without a menu app: %+v %v", from, st, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, menuLoginFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a refused on wrote a record: %v", err)
	}
	if _, err := setMenuLogin(dir, menuLoginChange{answer: true, from: menuLoginFromStudio}, true, time.Now()); err != nil {
		t.Fatalf("not now needs no menu app: %v", err)
	}
	if _, err := setMenuLogin(dir, menuLoginChange{on: &off, from: menuLoginFromStudio}, false, time.Now()); err != nil {
		t.Fatalf("off needs no menu app: %v", err)
	}
}

func TestMenuLoginOffRequestFileVersions(t *testing.T) {
	off := false
	write := func(t *testing.T, dir, name, body string) {
		t.Helper()
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("a newer version's request is left alone", func(t *testing.T) {
		dir := menuLoginWorld(t, "darwin", false)
		newer := `{"version":2,"at":"2027-01-02T08:00:00Z","from":"menu","later":true}`
		write(t, dir, menuLoginFile, "{")
		write(t, dir, menuLoginOffFile, newer)
		st, err := setMenuLogin(dir, menuLoginChange{on: &off, from: menuLoginFromTerminal}, false, time.Now())
		if err != nil || st.OffRequested {
			t.Fatalf("%+v %v", st, err)
		}
		if got, _ := os.ReadFile(filepath.Join(dir, menuLoginOffFile)); string(got) != newer {
			t.Fatalf("the newer request was changed: %q", got)
		}
		if err := os.Remove(filepath.Join(dir, menuLoginFile)); err != nil {
			t.Fatal(err)
		}
		settleMenuLoginOff(dir, time.Now())
		if _, err := setMenuLogin(dir, menuLoginChange{on: &off, from: menuLoginFromTerminal}, false, time.Now()); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(filepath.Join(dir, menuLoginOffFile)); string(got) != newer {
			t.Fatalf("a readable record removed or changed the newer request: %q", got)
		}
	})
	t.Run("a request left by an older build is honoured once by a build that reads the record", func(t *testing.T) {
		dir := menuLoginWorld(t, "darwin", true)
		menuLoginInstall(t, true)
		on := true
		now := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)
		if _, err := setMenuLogin(dir, menuLoginChange{on: &on, from: menuLoginFromMenu}, true, now); err != nil {
			t.Fatal(err)
		}
		write(t, dir, menuLoginOffFile, `{"version":1,"at":"2027-01-02T10:30:00Z","from":"terminal"}`)
		if st := readMenuLoginState(dir); !st.StartAtLogin || st.OffRequested {
			t.Fatalf("reading alone must change nothing: %+v", st)
		}
		settleMenuLoginOff(dir, now.Add(time.Hour))
		st := readMenuLoginState(dir)
		rec, _ := readMenuLoginRecord(dir)
		if st.StartAtLogin || !st.Asked || st.Register != "" || rec.ChangedFrom != menuLoginFromSystem || !rec.UpdatedAt.Equal(now.Add(time.Hour)) {
			t.Fatalf("%+v %+v", st, rec)
		}
		if _, err := os.Stat(filepath.Join(dir, menuLoginOffFile)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("the request must be removed once honoured: %v", err)
		}
		if _, err := setMenuLogin(dir, menuLoginChange{on: &on, from: menuLoginFromMenu}, true, now.Add(2*time.Hour)); err != nil {
			t.Fatal(err)
		}
		settleMenuLoginOff(dir, now.Add(3*time.Hour))
		if st := readMenuLoginState(dir); !st.StartAtLogin {
			t.Fatalf("an honoured request must not turn a later yes off: %+v", st)
		}
	})
	t.Run("the list read and status honour it", func(t *testing.T) {
		for _, how := range []string{"status", "list"} {
			menuLoginWorld(t, "darwin", true)
			menuLoginInstall(t, true)
			_, d := newStudioWorld(t, "")
			d.panelDir = t.TempDir()
			on := true
			if _, err := setMenuLogin(d.panelDir, menuLoginChange{on: &on, from: menuLoginFromMenu}, true, time.Now()); err != nil {
				t.Fatal(err)
			}
			write(t, d.panelDir, menuLoginOffFile, `{"version":1,"at":"2027-01-02T10:30:00Z","from":"terminal"}`)
			if how == "list" {
				if got := d.read(context.Background(), false).MenuLogin; got == nil || got.StartAtLogin {
					t.Fatalf("list: %+v", got)
				}
				continue
			}
			var out bytes.Buffer
			if code := menuCommand(env{context.Background(), &out, &out}, []string{"login", "status", "--panel-directory", d.panelDir}); code != exitOK || strings.TrimSpace(out.String()) != "Start at login: off." {
				t.Fatalf("status: %d %q", code, out.String())
			}
		}
	})
	t.Run("a person's yes after the request wins", func(t *testing.T) {
		dir := menuLoginWorld(t, "darwin", true)
		menuLoginInstall(t, true)
		on := true
		write(t, dir, menuLoginOffFile, `{"version":1,"at":"2027-01-02T10:30:00Z","from":"terminal"}`)
		st, err := setMenuLogin(dir, menuLoginChange{on: &on, from: menuLoginFromMenu}, true, time.Now())
		if err != nil || !st.StartAtLogin {
			t.Fatalf("%+v %v", st, err)
		}
		if _, err := os.Stat(filepath.Join(dir, menuLoginOffFile)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%v", err)
		}
	})
}
