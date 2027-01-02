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
	for _, args := range [][]string{{"login"}, {"open"}, {"login", "maybe"}, {"login", "on", "extra"}, {"login", "on", "--json"}, {"login", "on", "--from", "system"}} {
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
