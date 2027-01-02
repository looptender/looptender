package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

var menuUserHomeOfTheSystem = menuUserHome

func init() {
	menuUserHome = func() string { return "" }
}

func menuOwnFolderWorld(t *testing.T, person bool) (*menuOpenFake, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the menu's folder follows the user database on macOS and Linux")
	}
	f := newMenuOpenFake(t, "darwin", person, true)
	home, elsewhere := t.TempDir(), t.TempDir()
	oldHome := menuUserHome
	menuUserHome = func() string { return home }
	t.Cleanup(func() { menuUserHome = oldHome })
	menuOpenDir = menuOwnDir
	for _, name := range []string{"HOME", "XDG_STATE_HOME", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_RUNTIME_DIR", "CFFIXED_USER_HOME"} {
		t.Setenv(name, filepath.Join(elsewhere, strings.ToLower(name)))
	}
	dir := menuOwnDir()
	if rel, err := filepath.Rel(home, dir); err != nil || strings.HasPrefix(rel, "..") || strings.Contains(dir, elsewhere) {
		t.Fatalf("the menu's folder %q is not under the user database's home %q", dir, home)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	f.dir = dir
	return f, elsewhere
}

func TestMenuFolderIgnoresTheCallersEnvironment(t *testing.T) {
	open := func(t *testing.T) (int, string) {
		t.Helper()
		var out bytes.Buffer
		code := menuCommand(env{context.Background(), &out, &out}, []string{"open"})
		return code, out.String()
	}
	untouched := func(t *testing.T, elsewhere string) {
		t.Helper()
		_ = filepath.WalkDir(elsewhere, func(path string, d os.DirEntry, err error) error {
			if err == nil && path != elsewhere {
				t.Errorf("something was written where the environment pointed: %s", path)
			}
			return nil
		})
	}
	for _, tc := range []struct {
		name    string
		arrange func(t *testing.T, f *menuOpenFake)
		line    string
	}{
		{"the off", func(t *testing.T, f *menuOpenFake) {
			var out bytes.Buffer
			if code := menuCommand(env{context.Background(), &out, &out}, []string{"agents", "off"}); code != exitOK {
				t.Fatalf("%d %q", code, out.String())
			}
		}, "turned off for agents"},
		{"the quit", func(t *testing.T, f *menuOpenFake) {
			var out bytes.Buffer
			if code := menuCommand(env{context.Background(), &out, &out}, []string{"quit-recorded", "--pid", "100"}); code != exitOK {
				t.Fatalf("%d %q", code, out.String())
			}
		}, "agents do not reopen it"},
		{"the unconfirmed start", func(t *testing.T, f *menuOpenFake) {
			f.beatPID = 0
			if code, out := open(t); code != exitFailed || !strings.Contains(out, "could not be confirmed") {
				t.Fatalf("%d %q", code, out)
			}
			f.beatPID = 4242
			f.now = f.now.Add(time.Hour)
		}, "agents do not try again"},
		{"the spacing", func(t *testing.T, f *menuOpenFake) {
			if code, out := open(t); code != exitOK {
				t.Fatalf("%d %q", code, out)
			}
			delete(f.alive, f.beatPID)
			f.now = f.now.Add(time.Minute)
		}, "at most once in 10 minutes and 6 times a day"},
		{"the daily cap", func(t *testing.T, f *menuOpenFake) {
			for i := 0; i < menuAgentsDaily; i++ {
				if code, out := open(t); code != exitOK {
					t.Fatalf("start %d: %d %q", i+1, code, out)
				}
				delete(f.alive, f.beatPID)
				f.beatPID++
				f.now = f.now.Add(menuAgentsGap)
			}
		}, "at most once in 10 minutes and 6 times a day"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, elsewhere := menuOwnFolderWorld(t, false)
			tc.arrange(t, f)
			launched := len(f.launched)
			if code, out := open(t); code != exitFailed || !strings.Contains(out, tc.line) || len(f.launched) != launched {
				t.Fatalf("%d %q, launched %d more", code, out, len(f.launched)-launched)
			}
			if _, err := os.Lstat(filepath.Join(f.dir, menuAgentsFile)); err != nil {
				t.Fatalf("the record is not in the user's own folder: %v", err)
			}
			untouched(t, elsewhere)
		})
	}
	t.Run("a person's open", func(t *testing.T) {
		f, elsewhere := menuOwnFolderWorld(t, true)
		f.beat(100, f.now)
		if code, out := open(t); code != exitOK || out != "Menu: already running.\n" || len(f.launched) != 0 {
			t.Fatalf("the heartbeat in the user's own folder was not read: %d %q", code, out)
		}
		untouched(t, elsewhere)
	})
	t.Run("no home in the user database", func(t *testing.T) {
		f, _ := menuOwnFolderWorld(t, false)
		menuUserHome = func() string { return "" }
		if code, out := open(t); code != exitFailed || len(f.launched) != 0 {
			t.Fatalf("%d %q", code, out)
		}
	})
}

func TestMenuUserHomeComesFromTheUserDatabase(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("there is no menu app on Windows")
	}
	elsewhere := t.TempDir()
	t.Setenv("HOME", elsewhere)
	home := menuUserHomeOfTheSystem()
	if !filepath.IsAbs(home) || home == elsewhere {
		t.Fatalf("the home folder %q follows the environment or is not absolute", home)
	}
	for _, tc := range []struct {
		line       string
		home, many int
		want       string
	}{
		{"example:********:501:20::0:0:Example Person:/Users/example:/bin/zsh", 8, 10, "/Users/example"},
		{"example:********:502:20::0:0:Example Person:/Users/example:/bin/zsh", 8, 10, ""},
		{"example:x:501:501:Example Person:/home/example:/bin/sh", 5, 7, "/home/example"},
		{"example:x:501:501:Example Person:relative/example:/bin/sh", 5, 7, ""},
		{"example:x:501", 5, 7, ""},
		{"", 5, 7, ""},
	} {
		if got := menuPasswdHome(tc.line, "501", tc.home, tc.many); got != tc.want {
			t.Errorf("%q: %q, want %q", tc.line, got, tc.want)
		}
	}
	if state, config := menuOwnBases("/Users/example", "darwin"); state != "/Users/example/Library/Application Support" || config != state {
		t.Fatalf("%q %q", state, config)
	}
	if state, config := menuOwnBases("/home/example", "linux"); state != "/home/example/.local/state" || config != "/home/example/.config" {
		t.Fatalf("%q %q", state, config)
	}
}

func TestMenuAgentsOnRunsTheRealPersonCheck(t *testing.T) {
	world := func(t *testing.T, menuEnv []string) func(verb string) (int, string) {
		t.Helper()
		menuLoginRealCheck(t, menuEnv)
		t.Setenv(menuOriginVar, "")
		if err := os.Unsetenv(menuOriginVar); err != nil {
			t.Fatal(err)
		}
		dir, old := t.TempDir(), menuOpenDir
		menuOpenDir = func() string { return dir }
		t.Cleanup(func() { menuOpenDir = old })
		if err := setMenuAgents(dir, false, false, time.Date(2027, 1, 2, 9, 0, 0, 0, time.UTC)); err != nil {
			t.Fatal(err)
		}
		return func(verb string) (int, string) {
			var out bytes.Buffer
			code := menuCommand(env{context.Background(), &out, &out}, []string{"agents", verb})
			return code, out.String()
		}
	}
	refused := func(t *testing.T, run func(string) (int, string)) {
		t.Helper()
		if code, out := run("on"); code != exitFailed || !strings.Contains(out, "a person's step") {
			t.Errorf("on: %d %q", code, out)
		}
		if code, out := run("status"); code != exitOK || out != menuAgentsOffLine+"\n" {
			t.Errorf("a refused on changed the setting: %d %q", code, out)
		}
		if code, out := run("off"); code != exitOK || out != menuAgentsOffLine+"\n" {
			t.Errorf("off must stay open to anyone: %d %q", code, out)
		}
	}
	t.Run("no marker anywhere is a person", func(t *testing.T) {
		run := world(t, []string{"HOME=/Users/example"})
		if code, out := run("on"); code != exitOK || out != menuAgentsOnLine+"\n" {
			t.Fatalf("%d %q", code, out)
		}
	})
	t.Run("a parent whose environment cannot be read", func(t *testing.T) {
		run := world(t, nil)
		menuLoginChain = menuLoginProcs{
			os.Getpid(): {parent: 700, uid: os.Getuid(), env: []string{"HOME=/Users/example"}},
			700:         {parent: 1, uid: os.Getuid(), hidden: true},
		}
		refused(t, run)
	})
	for _, marker := range personMarkers {
		t.Run(marker+" in the environment", func(t *testing.T) {
			run := world(t, []string{"HOME=/Users/example"})
			t.Setenv(marker, "example")
			refused(t, run)
		})
		t.Run(marker+" present and empty in the environment", func(t *testing.T) {
			run := world(t, []string{"HOME=/Users/example"})
			t.Setenv(marker, "")
			refused(t, run)
		})
		t.Run(marker+" on a parent", func(t *testing.T) {
			refused(t, world(t, []string{"HOME=/Users/example", marker + "=example"}))
		})
		t.Run(marker+" present and empty on a parent", func(t *testing.T) {
			refused(t, world(t, []string{"HOME=/Users/example", marker + "="}))
		})
	}
}

func TestInitStatesThatAgentsMayOpenTheMenu(t *testing.T) {
	offer := func(f *menuOpenFake) string {
		var out bytes.Buffer
		e := env{context.Background(), &out, &out}
		initMenuOpen(e, initOptions{terminal: true, prompter: initPrompter{e: e, r: bufio.NewReader(strings.NewReader("no\n"))}})
		return out.String()
	}
	f := newMenuOpenFake(t, "darwin", true, true)
	if out := offer(f); !strings.HasPrefix(out, menuAgentsInitLine+"\n") || !strings.Contains(menuAgentsInitLine, "looptender menu agents off") || strings.Count(out, "\n") < 2 {
		t.Fatalf("a person's terminal: %q", out)
	}
	r := initMenuAgentsJSON()
	b, _ := json.Marshal(r)
	if r == nil || string(b) != `{"mayOpen":true,"turnOff":"looptender menu agents off","text":`+string(menuJSONText(t, menuAgentsInitLine))+`}` {
		t.Fatalf("init --json: %s", b)
	}
	if err := setMenuAgents(f.dir, false, true, f.now); err != nil {
		t.Fatal(err)
	}
	if out := offer(f); strings.Contains(out, "Agents:") {
		t.Fatalf("after it was turned off: %q", out)
	}
	if r := initMenuAgentsJSON(); r == nil || r.MayOpen || r.Text != menuAgentsOffLine || r.TurnOff != "looptender menu agents off" {
		t.Fatalf("init --json after off: %+v", r)
	}

	agent := newMenuOpenFake(t, "darwin", false, true)
	if out := offer(agent); !strings.HasSuffix(out, "To stop agents opening it: looptender menu agents off.\n") || strings.Contains(out, menuOpenQuestion) {
		t.Fatalf("an agent's session: %q", out)
	}
	none := newMenuOpenFake(t, "darwin", true, false)
	if out := offer(none); out != "" || initMenuAgentsJSON() != nil {
		t.Fatalf("an install without the app: %q", out)
	}
}

func menuJSONText(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestMenuAgentsPaceCountsStartsDatedInTheFuture(t *testing.T) {
	now := time.Date(2027, 1, 2, 9, 0, 0, 0, time.UTC)
	at := func(d time.Duration) time.Time { return now.Add(d) }
	many := func(d time.Duration) []time.Time {
		var out []time.Time
		for range menuAgentsDaily {
			out = append(out, at(d))
		}
		return out
	}
	for _, tc := range []struct {
		name             string
		starts           []time.Time
		tooSoon, dayFull bool
	}{
		{"none", nil, false, false},
		{"eleven minutes ago", []time.Time{at(-11 * time.Minute)}, false, false},
		{"nine minutes ago", []time.Time{at(-9 * time.Minute)}, true, false},
		{"a day ago", []time.Time{at(-menuAgentsDay)}, false, false},
		{"three hours ahead, after the clock was set back", []time.Time{at(3 * time.Hour)}, true, false},
		{"six, three days ahead", many(72 * time.Hour), true, true},
		{"six, an hour ago", many(-time.Hour), false, true},
	} {
		if tooSoon, dayFull := menuAgentsPace(tc.starts, now); tooSoon != tc.tooSoon || dayFull != tc.dayFull {
			t.Errorf("%s: too soon %v, day full %v", tc.name, tooSoon, dayFull)
		}
	}
	f := newMenuOpenFake(t, "darwin", false, true)
	if rec := openMenu(context.Background(), f.dir); rec.Outcome != menuOpenStarted {
		t.Fatalf("%+v", rec)
	}
	delete(f.alive, f.beatPID)
	f.now = f.now.Add(-48 * time.Hour)
	if rec := openMenu(context.Background(), f.dir); rec.Outcome != menuOpenRefused || rec.Reason != menuOpenTooSoon || len(f.launched) != 1 {
		t.Fatalf("a clock set back cleared the pacing: %+v", rec)
	}
	if agents, _ := readMenuAgents(f.dir); len(agents.Starts) != 1 {
		t.Fatalf("the start dated ahead was dropped: %+v", agents)
	}
}

func TestMenuOpenSaysWhoseMenuCameFirst(t *testing.T) {
	f := newMenuOpenFake(t, "darwin", false, true)
	f.otherFirst = true
	rec := openMenu(context.Background(), f.dir)
	if rec.Outcome != menuOpenRunning || rec.Reason != menuOpenOtherFirst || rec.Limited || rec.AskedBy != menuOpenByAgent {
		t.Fatalf("%+v", rec)
	}
	if line := menuOpenLine(rec, f.dir); line != "Menu: already started by a person. Nothing was opened for your agent, and that menu is not limited." || menuOpenExit(rec) != exitOK {
		t.Fatalf("%q", line)
	}
	if saved := f.saved(); saved == nil || *saved != rec {
		t.Fatalf("saved %+v", saved)
	}
	if agents, _ := readMenuAgents(f.dir); agents.UnknownAt != nil || len(agents.Starts) != 1 {
		t.Fatalf("%+v", agents)
	}

	p := newMenuOpenFake(t, "darwin", true, true)
	p.otherFirst = true
	if err := menuAgentsQuit(p.dir, 100, p.now); err != nil {
		t.Fatal(err)
	}
	rec = openMenu(context.Background(), p.dir)
	if rec.Outcome != menuOpenRunning || !rec.Limited || !strings.Contains(menuOpenLine(rec, p.dir), "already running, limited") {
		t.Fatalf("a person's request that found an agent's menu: %+v", rec)
	}
	if agents, _ := readMenuAgents(p.dir); agents.QuitFromMenuAt == nil {
		t.Fatalf("a limited menu cleared the quit: %+v", agents)
	}
}
