package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/session"
	"github.com/looptender/looptender/internal/userdir"
	"gopkg.in/yaml.v3"
)

type finishRig struct {
	*standInSinks
	path   string
	before string
}

func newFinishRig(t *testing.T, session string) *finishRig {
	t.Helper()
	finishPerson(t)
	s := newStandInSinks(t)
	code, dir, _, errOut := runObservedInit(t, "", noCLI, "--non-interactive", "--session", session, "--name", "observed-example")
	if code != exitOK {
		t.Fatalf("setup: exit %d: %s", code, errOut)
	}
	r := &finishRig{standInSinks: s, path: filepath.Join(dir, config.FileName)}
	r.before = r.config()
	return r
}

func (r *finishRig) config() string {
	r.t.Helper()
	b, err := os.ReadFile(r.path)
	if err != nil {
		r.t.Fatal(err)
	}
	return string(b)
}

func (r *finishRig) load() *config.Config {
	r.t.Helper()
	cfg, err := config.Load(r.path)
	if err != nil {
		r.t.Fatal(err)
	}
	return cfg
}

func (r *finishRig) state() (enabled, lanes bool, f nativelane.File) {
	r.t.Helper()
	dir := r.load().Loop.StateDir
	ctl, err := control.Load(dir)
	if err != nil {
		r.t.Fatal(err)
	}
	f, _, err = nativelane.Load(dir)
	if err != nil {
		r.t.Fatal(err)
	}
	return ctl.Enabled, f.Enabled, f
}

func (r *finishRig) finish(answer string, args ...string) (int, string, string) {
	r.t.Helper()
	var out, errOut bytes.Buffer
	e := env{ctx: context.Background(), stdout: &out, stderr: &errOut}
	none := func(context.Context, string, []string, map[string]string, string) ([]byte, error) {
		return nil, errors.New("not available in this test")
	}
	code := finishCommand(e, append([]string{"-c", r.path}, args...), &typedLines{strings.Split(strings.TrimSuffix(answer, "\n"), "\n")}, r.find, none)
	return code, out.String(), errOut.String()
}

func (r *finishRig) unchanged(what string) {
	r.t.Helper()
	enabled, lanes, _ := r.state()
	_, adds := r.calls()
	_, err := os.Lstat(filepath.Join(filepath.Dir(r.path), wakeTextFile))
	if enabled || lanes || len(adds) > 0 || r.config() != r.before || err == nil {
		r.t.Errorf("%s changed something: on %v, lanes %v, sink %q, wake file %v, configuration changed %v", what, enabled, lanes, adds, err == nil, r.config() != r.before)
	}
}

func finishRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	if err := os.Mkdir(filepath.Join(repo, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	return repo
}

func finishEverything(repo string) []string {
	return []string{"--task", "Fictional task: carry on with the orchard page.", "--max-sends", "3",
		"--max-active", "2", "--max-per-day", "5", "--lane-repo", repo, "--lane-model", "example-model"}
}

func TestFinishAddsTheSinkAndTurnsTheLoopOnAndNothingElse(t *testing.T) {
	r := newFinishRig(t, spSession)
	code, out, errOut := r.finish("yes\n")
	if code != exitOK {
		t.Fatalf("exit %d: %s\n%s", code, errOut, out)
	}
	enabled, lanes, _ := r.state()
	_, adds := r.calls()
	if !enabled || lanes || len(adds) != 1 || r.config() != r.before {
		t.Errorf("on %v, lanes %v, sink %q, configuration changed %v", enabled, lanes, adds, r.config() != r.before)
	}
	review, rest, _ := strings.Cut(out, "Type yes to do it.")
	_, after, _ := strings.Cut(rest, "What is left for you")
	for _, want := range []string{"1. Let sessionpipe", "2. Turn the loop on", sinkHolds, sinkUndo, "still writes to this file", "no other loop uses it", "Keep shared or pre-existing files", sessionpipeSinkLine(r.load().Loop.Agent.Sessionpipe.EventsFile), "Not included: wakes", "Not included: lanes", " disable -c "} {
		if !strings.Contains(review, want) {
			t.Errorf("the review lacks %q:\n%s", want, review)
		}
	}
	if strings.Contains(rest, "sessionpipe sink add ") || !strings.Contains(rest, "next event") || strings.Contains(after, wakeAskOn) || !strings.Contains(after, chatPasteHeading) {
		t.Errorf("what is left is wrong:\n%s", after)
	}
}

func TestFinishDoesEveryPartItListsAfterOneYes(t *testing.T) {
	r := newFinishRig(t, spSession)
	repo := finishRepo(t)
	code, out, errOut := r.finish("yes\n", finishEverything(repo)...)
	if code != exitOK {
		t.Fatalf("exit %d: %s\n%s", code, errOut, out)
	}
	cfg := r.load()
	enabled, lanes, f := r.state()
	_, adds := r.calls()
	if !enabled || !lanes || f.MaxActive != 2 || f.MaxPerDay != 5 || f.Provider() != "claude-code" || len(adds) != 1 {
		t.Errorf("on %v, lanes %v %+v, sink %q", enabled, lanes, f, adds)
	}
	if first, most := cfg.Loop.Progress.IdleSpacingWaits(); !cfg.Loop.Agent.WakesObserved() || cfg.Loop.Limits.MaxSends != 3 || first != setupIdleSpacingFirst || most != setupIdleSpacingMax {
		t.Errorf("wakes: %v, sends %d, spacing %v to %v", cfg.Loop.Agent.WakesObserved(), cfg.Loop.Limits.MaxSends, first, most)
	}
	if b, err := os.ReadFile(cfg.Loop.PromptFile); err != nil || string(b) != "Fictional task: carry on with the orchard page." {
		t.Errorf("wake text %q, %v", b, err)
	}
	if a, ok := cfg.LaneRoute(finishLaneRoute); !ok || a.Claude == nil || a.Claude.Workdir != repo || a.Claude.Model != "example-model" || len(cfg.Loop.Progress.Repositories) != 1 || cfg.Loop.Progress.Repositories[0] != repo {
		t.Errorf("lane route %+v, repositories %q", a, cfg.Loop.Progress.Repositories)
	}
	review, rest, _ := strings.Cut(out, "Type yes to do it.")
	_, after, _ := strings.Cut(rest, "What is left for you")
	for _, want := range []string{"This loop will SEND to a session", "| Fictional task: carry on", "at most 3 sends", "Caps            2 running, 5 a day", "example-model", "stored logins", "earlier pending lane requests", repo} {
		if !strings.Contains(review, want) {
			t.Errorf("the review lacks %q:\n%s", want, review)
		}
	}
	for _, want := range []string{wakeAskOn, wakeAllowFolder, " lanes spawn -c "} {
		if !strings.Contains(after, want) {
			t.Errorf("what is left lacks %q:\n%s", want, after)
		}
	}
	all, _ := r.calls()
	for _, call := range all {
		if !strings.HasPrefix(call, "status ") && !strings.HasPrefix(call, "sink add ") {
			t.Errorf("finish ran sessionpipe %s", call)
		}
	}
}

func TestFinishLeavesOutEachPartByItsNumber(t *testing.T) {
	for name, c := range map[string]struct {
		answer                 string
		sink, wakes, lanes, on bool
	}{
		"the sink":             {"1\nyes\n", false, true, true, true},
		"wakes":                {"2\nyes\n", true, false, true, true},
		"lanes":                {"3\nyes\n", true, true, false, true},
		"turning it on":        {"4\nyes\n", true, true, true, false},
		"wakes, then put back": {"2\n2\nyes\n", true, true, true, true},
		"all but the sink":     {"2\n3\n4\nyes\n", true, false, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			r := newFinishRig(t, spSession)
			code, out, errOut := r.finish(c.answer, finishEverything(finishRepo(t))...)
			if code != exitOK {
				t.Fatalf("exit %d: %s\n%s", code, errOut, out)
			}
			cfg := r.load()
			enabled, lanes, _ := r.state()
			_, adds := r.calls()
			if (len(adds) == 1) != c.sink || cfg.Loop.Agent.WakesObserved() != c.wakes || lanes != c.lanes || (len(cfg.Loop.LaneRoutes) == 1) != c.lanes || enabled != c.on {
				t.Errorf("sink %q, wakes %v, lanes %v with %d routes, on %v", adds, cfg.Loop.Agent.WakesObserved(), lanes, len(cfg.Loop.LaneRoutes), enabled)
			}
		})
	}
}

func TestFinishChangesNothingWithoutATypedYes(t *testing.T) {
	for name, answer := range map[string]string{"no answer": "", "enter": "\n", "y": "y\n", "YES": "YES\n", "no": "no\n", "a part that is not there": "9\nyes\n", "zero": "0\nyes\n", "a number, then no": "1\nno\n", "every part left out": "1\n2\n3\n4\nyes\n"} {
		t.Run(name, func(t *testing.T) {
			r := newFinishRig(t, spSession)
			if code, out, _ := r.finish(answer, finishEverything(finishRepo(t))...); code != exitFailed || !strings.Contains(out, "Nothing was changed.") {
				t.Errorf("exit %d:\n%s", code, out)
			}
			r.unchanged(name)
		})
	}
}

func TestFinishIsRefusedWhereNoPersonAnswers(t *testing.T) {
	for name, c := range map[string]struct {
		vars     map[string]string
		terminal bool
		person   bool
	}{
		"no terminal":          {nil, false, true},
		"an agent above":       {nil, true, false},
		"a BB thread":          {map[string]string{"BB_THREAD_ID": "thr_example"}, true, true},
		"a supervised session": {map[string]string{"LOOPTENDER_SUPERVISED_LOOP": "/example/state"}, true, true},
		"an older marker":      {map[string]string{"KEEPGOING_SUPERVISED_LOOP": "/example/state"}, true, true},
		"a Claude Code chat":   {map[string]string{"CLAUDE_CODE_SESSION_ID": chatID}, true, true},
		"a Codex chat":         {map[string]string{"CODEX_SESSION_ID": chatCodexID}, true, true},
	} {
		t.Run(name, func(t *testing.T) {
			r := newFinishRig(t, spSession)
			onTerminal(t, c.terminal)
			old := startFirstSessionByPerson
			startFirstSessionByPerson = func() bool { return c.person }
			t.Cleanup(func() { startFirstSessionByPerson = old })
			for k, v := range c.vars {
				t.Setenv(k, v)
			}
			code, out, errOut := r.finish("yes\nyes\n", finishEverything(finishRepo(t))...)
			if code != exitFailed || !strings.Contains(errOut, "finish refused, nothing changed") || out != "" {
				t.Errorf("exit %d: %s\n%s", code, errOut, out)
			}
			for k := range c.vars {
				t.Setenv(k, "")
			}
			if all, _ := r.calls(); len(all) > 0 {
				t.Errorf("ran %q", all)
			}
			r.unchanged(name)
		})
	}
}

func TestFinishRefusesWhatItCannotDoBeforeItAsks(t *testing.T) {
	repo := finishRepo(t)
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"wakes with no limit":    {[]string{"--task", "x"}, "--max-sends"},
		"wakes with no text":     {[]string{"--max-sends", "3"}, "--task"},
		"both texts":             {[]string{"--task", "x", "--task-file", "y", "--max-sends", "3"}, "not both"},
		"lanes with no limits":   {[]string{"--lane-repo", repo, "--lane-model", "example-model"}, "--max-active"},
		"lanes with no folder":   {[]string{"--max-active", "1", "--max-per-day", "2", "--lane-model", "example-model"}, "--lane-repo"},
		"lanes with no model":    {[]string{"--max-active", "1", "--max-per-day", "2", "--lane-repo", repo}, "--lane-model"},
		"a folder without Git":   {[]string{"--max-active", "1", "--max-per-day", "2", "--lane-repo", t.TempDir(), "--lane-model", "example-model"}, "Git repository"},
		"a folder not in full":   {[]string{"--max-active", "1", "--max-per-day", "2", "--lane-repo", "example", "--lane-model", "example-model"}, "absolute"},
		"a loop and a word more": {[]string{"more"}, "usage:"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newFinishRig(t, spSession)
			code, out, errOut := r.finish("yes\n", c.args...)
			if code != exitUsage || !strings.Contains(errOut, c.want) || strings.Contains(out, "Type yes") {
				t.Errorf("exit %d, want %q: %s\n%s", code, c.want, errOut, out)
			}
			r.unchanged(name)
		})
	}
}

func TestFinishLeavesAHeldLoopAlone(t *testing.T) {
	for name, hold := range map[string]func(*control.File){
		"stopped":   func(f *control.File) { f.Stop = true },
		"paused":    func(f *control.File) { f.Paused = true },
		"waiting":   func(f *control.File) { f.AwaitingUser = true },
		"completed": func(f *control.File) { f.Completed = true },
	} {
		t.Run(name, func(t *testing.T) {
			r := newFinishRig(t, spSession)
			if _, err := control.Update(r.load().Loop.StateDir, hold); err != nil {
				t.Fatal(err)
			}
			if code, out, errOut := r.finish("yes\n"); code != exitFailed || !strings.Contains(errOut, "finish does not change that") || out != "" {
				t.Errorf("exit %d: %s\n%s", code, errOut, out)
			}
			r.unchanged(name)
		})
	}
}

func TestFinishDoesNotEditALoopThatIsOn(t *testing.T) {
	r := newFinishRig(t, spSession)
	if code, out, errOut := r.finish("yes\n"); code != exitOK {
		t.Fatalf("exit %d: %s\n%s", code, errOut, out)
	}
	if code, _, errOut := r.finish("yes\n", finishEverything(finishRepo(t))...); code != exitFailed || !strings.Contains(errOut, "already on") || r.config() != r.before {
		t.Errorf("exit %d: %s", code, errOut)
	}
	code, out, errOut := r.finish("yes\n")
	if _, adds := r.calls(); code != exitOK || len(adds) != 1 || strings.Contains(out, "Type yes") || !strings.Contains(out, "already writes this events file") {
		t.Errorf("a second run: exit %d, sink %q: %s\n%s", code, adds, errOut, out)
	}
}

func TestFinishStopsWhenTheSinkIsNotConfirmed(t *testing.T) {
	for _, mode := range []string{"refuse", "quiet", "lose-list"} {
		t.Run(mode, func(t *testing.T) {
			r := newFinishRig(t, spSession)
			r.set("mode", mode)
			code, out, errOut := r.finish("yes\n", finishEverything(finishRepo(t))...)
			enabled, lanes, _ := r.state()
			if _, adds := r.calls(); code != exitFailed || len(adds) != 1 || enabled || lanes || r.config() != r.before || !strings.Contains(errOut, "the sink is not confirmed") {
				t.Errorf("exit %d, sink %q, on %v, lanes %v: %s\n%s", code, adds, enabled, lanes, errOut, out)
			}
		})
	}
}

func TestFinishNeverReplacesAnotherSinkOrAWakeText(t *testing.T) {
	r := newFinishRig(t, spSession)
	r.set("sinks", `{"name":"looptender","url":"file:/example/other.jsonl","tier":0}`)
	code, out, errOut := r.finish("yes\n")
	if _, adds := r.calls(); code != exitOK || len(adds) > 0 || strings.Contains(out, "sessionpipe sink add ") || !strings.Contains(out, "1. Turn the loop on") || !strings.Contains(out, "/example/other.jsonl") {
		t.Errorf("exit %d, sink %q: %s\n%s", code, adds, errOut, out)
	}
	r = newFinishRig(t, spSession)
	file := filepath.Join(filepath.Dir(r.path), wakeTextFile)
	if err := os.WriteFile(file, []byte("Mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, errOut = r.finish("yes\n", "--task", "x", "--max-sends", "2")
	if b, _ := os.ReadFile(file); code != exitUsage || string(b) != "Mine" || r.config() != r.before {
		t.Errorf("exit %d, %q: %s", code, b, errOut)
	}
}

func TestFinishDoesNotWriteOverAConfigurationThatChangedMeanwhile(t *testing.T) {
	r := newFinishRig(t, spSession)
	edited := r.before + "# a fictional note\n"
	var out, errOut bytes.Buffer
	e := env{ctx: context.Background(), stdout: &out, stderr: &errOut}
	in := &answerAfter{do: func() {
		if err := os.WriteFile(r.path, []byte(edited), 0o600); err != nil {
			t.Error(err)
		}
	}, text: strings.NewReader("yes\n")}
	code := finishCommand(e, []string{"-c", r.path, "--task", "x", "--max-sends", "2"}, in, noCLI, nil)
	if enabled, _, _ := r.state(); code != exitFailed || enabled || r.config() != edited || !strings.Contains(errOut.String(), "changed while you read the review") {
		t.Errorf("exit %d, on %v: %s\n%s", code, enabled, errOut.String(), out.String())
	}
}

type answerAfter struct {
	do   func()
	text *strings.Reader
}

func (a *answerAfter) Read(p []byte) (int, error) {
	if a.do != nil {
		a.do()
		a.do = nil
	}
	return a.text.Read(p)
}

func TestFinishOffersNoLanesToACodexSession(t *testing.T) {
	r := newFinishRig(t, "codex:"+chatCodexID)
	code, _, errOut := r.finish("yes\n", finishEverything(finishRepo(t))...)
	if code != exitUsage || !strings.Contains(errOut, "need a Claude Code session") {
		t.Errorf("exit %d: %s", code, errOut)
	}
	r.unchanged("lanes for Codex")
	if code, out, errOut := r.finish("yes\n"); code != exitOK || strings.Contains(out, "Not included: lanes") {
		t.Errorf("exit %d: %s\n%s", code, errOut, out)
	}
}

func TestFinishTakesTheLoopsName(t *testing.T) {
	finishPerson(t)
	s := newStandInSinks(t)
	t.Setenv(registryDirEnv, filepath.Join(t.TempDir(), "registry"))
	code, dir, _, errOut := runObservedInit(t, "", noCLI, "--non-interactive", "--session", spSession, "--name", "finish-by-name-example")
	if code != exitOK {
		t.Fatalf("setup: exit %d: %s", code, errOut)
	}
	r := &finishRig{standInSinks: s, path: filepath.Join(dir, config.FileName)}
	r.before = r.config()
	none := func(context.Context, string, []string, map[string]string, string) ([]byte, error) {
		return nil, os.ErrNotExist
	}
	named := func(name string) (int, string) {
		var out, errs bytes.Buffer
		code := finishCommand(env{ctx: context.Background(), stdout: &out, stderr: &errs}, []string{name}, strings.NewReader("yes\n"), r.find, none)
		return code, errs.String()
	}
	if code, _ := named("finish-no-such-example"); code != exitFailed {
		t.Errorf("an unknown name: exit %d", code)
	}
	r.unchanged("an unknown name")
	code, errOut = named("finish-by-name-example")
	if enabled, _, _ := r.state(); code != exitOK || !enabled {
		t.Errorf("exit %d, on %v: %s", code, enabled, errOut)
	}
}

func finishPerson(t *testing.T) {
	old, lanes := startFirstSessionByPerson, lanesEnableByPerson
	startFirstSessionByPerson = func() bool { return true }
	lanesEnableByPerson = func() bool { return true }
	t.Cleanup(func() { startFirstSessionByPerson, lanesEnableByPerson = old, lanes })
}

func (r *finishRig) after(change func(), args ...string) (int, string) {
	var out bytes.Buffer
	e := env{ctx: r.t.Context(), stdout: &out, stderr: &out}
	in := &answerAfter{do: change, text: strings.NewReader("yes\n")}
	code := finishCommand(e, append([]string{"-c", r.path}, args...), in, r.find, nil)
	return code, out.String()
}

func TestFinishRechecksBeforeAddingSink(t *testing.T) {
	for _, name := range []string{"stop", "pause", "waiting", "completed", "superseded", "archive", "unreadable", "supervisor", "conflict", "listing", "privacy", "events replaced", "folder", "other setup"} {
		t.Run(name, func(t *testing.T) {
			r := newFinishRig(t, spSession)
			cfg := r.load()
			dir := cfg.Loop.StateDir
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			code, out := r.after(func() {
				var err error
				switch name {
				case "archive":
					_, _, err = control.ArchiveLoop(dir, "example", time.Now(), nil)
				case "unreadable":
					err = os.WriteFile(filepath.Join(dir, control.FileName), []byte("{"), 0600)
				case "folder":
					if err = os.Rename(dir, dir+".old"); err == nil {
						err = os.Mkdir(dir, 0700)
					}
				case "other setup":
					home, e := userdir.Config()
					if e != nil {
						t.Fatal(e)
					}
					held, e := lock.AcquireNamed(home, "sessionpipe-sink")
					if e != nil {
						t.Fatal(e)
					}
					t.Cleanup(func() { held.Release() })
				case "supervisor":
					var l *lock.Lock
					l, err = lock.AcquireNamed(dir, lock.Daemon)
					if err == nil {
						t.Cleanup(func() { l.Release() })
					}
				case "conflict":
					r.set("sinks", `{"name":"looptender","url":"file:/example/elsewhere","tier":0}`)
				case "listing":
					r.set("no-list", "")
				case "events replaced":
					err = os.WriteFile(cfg.Loop.Agent.Sessionpipe.EventsFile, nil, 0600)
				case "privacy":
					err = os.Chmod(filepath.Dir(cfg.Loop.Agent.Sessionpipe.EventsFile), 0755)
				default:
					_, err = control.Update(dir, func(f *control.File) {
						switch name {
						case "stop":
							f.Stop = true
						case "pause":
							f.Paused = true
						case "waiting":
							f.AwaitingUser = true
						case "completed":
							f.Completed = true
						case "superseded":
							f.SupersededBy = "example"
						}
					})
				}
				if err != nil {
					t.Fatal(err)
				}
			}, finishEverything(finishRepo(t))...)
			_, adds := r.calls()
			if code != exitFailed || len(adds) != 0 || r.config() != r.before || !strings.Contains(out, "finish stopped") {
				t.Fatalf("code %d adds %v: %s", code, adds, out)
			}
		})
	}
}

func TestFinishNeedsLanePermission(t *testing.T) {
	finishPerson(t)
	asPersonOutsideBB(t)
	onTerminal(t, true)
	lanesEnableByPerson = func() bool { return false }
	var out, errs bytes.Buffer
	e := env{ctx: t.Context(), stdout: &out, stderr: &errs}
	find := func(string) (string, error) { t.Fatal("looked up sessionpipe"); return "", os.ErrNotExist }
	args := append([]string{"-c", filepath.Join(t.TempDir(), config.FileName)}, finishEverything(finishRepo(t))...)
	code := finishCommand(e, args, strings.NewReader("yes\n"), find, nil)
	if code != exitFailed || out.Len() != 0 || !strings.Contains(errs.String(), "lanes enable") {
		t.Fatalf("exit %d: %s", code, errs.String())
	}
}

func TestFinishExistingRoutesStayBoundToReview(t *testing.T) {
	for _, name := range []string{"route", "caps", "enabled route", "enabled caps", "unchanged"} {
		t.Run(name, func(t *testing.T) {
			r := newFinishRig(t, spSession)
			cfg := r.load()
			s := finishSetup{cfg: cfg, raw: []byte(r.before), laneRepo: finishRepo(t), laneModel: "example-model"}
			raw, _, err := s.edited(false, true)
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(r.path, raw, 0600); err != nil {
				t.Fatal(err)
			}
			enabled := strings.HasPrefix(name, "enabled")
			if _, err = control.Update(cfg.Loop.StateDir, func(f *control.File) { f.Enabled = enabled }); err != nil {
				t.Fatal(err)
			}
			code, out := r.after(func() {
				if strings.HasSuffix(name, "route") {
					err = os.WriteFile(r.path, bytes.Replace(raw, []byte("example-model"), []byte("other-model"), 1), 0600)
				} else if strings.HasSuffix(name, "caps") {
					err = nativelane.EnableWith(cfg.Loop.StateDir, 7, 12, "codex", nativelane.GitOptions{On: true, Network: true})
				}
				if err != nil {
					t.Fatal(err)
				}
			}, "--max-active", "2", "--max-per-day", "5")
			on, lanes, f := r.state()
			_, adds := r.calls()
			if name == "unchanged" {
				if code != exitOK || !on || !lanes || f.MaxActive != 2 {
					t.Fatalf("exit %d: %s", code, out)
				}
				return
			}
			if code != exitFailed || on != enabled || len(adds) != 0 || lanes != strings.HasSuffix(name, "caps") || lanes && (f.MaxActive != 7 || f.MaxPerDay != 12 || !f.LaneGit || !f.LaneNetwork || f.Provider() != "codex") {
				t.Fatalf("exit %d: %s", code, out)
			}
		})
	}
}

func TestFinishStopsWhenPausedDuringSinkAdd(t *testing.T) {
	for _, name := range []string{"before config", "before enable"} {
		t.Run(name, func(t *testing.T) {
			r := newFinishRig(t, spSession)
			dir := r.load().Loop.StateDir
			if _, err := control.Update(dir, func(f *control.File) { f.Paused = true }); err != nil {
				t.Fatal(err)
			}
			record := filepath.Join(dir, control.FileName)
			if err := os.Rename(record, filepath.Join(r.dir, "paused")); err != nil {
				t.Fatal(err)
			}
			r.set("pause-path", record)
			r.set("mode", "pause")
			var args []string
			if name == "before config" {
				args = finishEverything(finishRepo(t))
			}
			code, out, errOut := r.finish("yes\n", args...)
			ctl, err := control.Load(dir)
			_, adds := r.calls()
			if err != nil || code != exitFailed || !ctl.Paused || ctl.Enabled || len(adds) != 1 || r.config() != r.before || !strings.Contains(out, "Done: sessionpipe lists") || !strings.Contains(errOut, "finish stopped") {
				t.Fatalf("exit %d: %v %s %s", code, err, out, errOut)
			}
		})
	}
}

func TestFinishReportsFilesAfterFailedReload(t *testing.T) {
	r := newFinishRig(t, spSession)
	s := finishSetup{cfg: r.load(), raw: []byte(r.before), wakeText: []byte("Example task"), maxSends: 3, wakes: &finishPart{chosen: true}, reload: func(string) (*config.Config, error) { return nil, errors.New("example failure") }}
	s.folder, _ = os.Stat(s.cfg.Loop.StateDir)
	var out bytes.Buffer
	_, code := s.apply(env{ctx: t.Context(), stdout: &out, stderr: &out}, sinkInPlace)
	wake, err := os.ReadFile(s.wakeFile())
	if code != exitFailed || err != nil || string(wake) != "Example task" || !r.load().Loop.Agent.WakesObserved() || !strings.Contains(out.String(), s.wakeFile()) || !strings.Contains(out.String(), "written but cannot be loaded") || strings.Contains(out.String(), "was not changed") {
		t.Fatalf("%d %v %s", code, err, out.String())
	}
}

func TestFinishReviewsExistingWakesAndSkipsConfiguredCommands(t *testing.T) {
	r := newFinishRig(t, spSession)
	sentinel := filepath.Join(r.dir, "probe")
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(r.before), &doc); err != nil {
		t.Fatal(err)
	}
	if err := finishSet(yamlMapValue(yamlRoot(&doc), "loop"), []string{"touch", sentinel}, "network", "command"); err != nil {
		t.Fatal(err)
	}
	raw, err := yaml.Marshal(&doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r.path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if code, out, errs := r.finish("3\nyes\n", "--task", "Example task", "--max-sends", "3"); code != exitOK {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	code, out, errs := r.finish("yes\n")
	review, _, asked := strings.Cut(out, "Type yes")
	if code != exitOK || !asked {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	for _, want := range []string{"will SEND", spSession, "up to 3 sends", "registers the loop", "Records the observed session"} {
		if !strings.Contains(review, want) {
			t.Fatalf("missing %s in %s", want, review)
		}
	}
	for _, answer := range []string{"", "yes\n"} {
		if answer != "" {
			r.set("sinks", "")
		}
		code, out, errs = r.finish(answer)
		if code != exitOK || strings.Contains(out, "Type yes") != (answer != "") || !strings.Contains(out, "offline") {
			t.Fatalf("%d %s %s", code, out, errs)
		}
		if _, err := os.Stat(sentinel); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("configured network command ran")
		}
	}
}

func TestFinishDropsConfirmationPastedWithAChange(t *testing.T) {
	r := newFinishRig(t, spSession)
	var out bytes.Buffer
	code := finishCommand(env{ctx: t.Context(), stdout: &out, stderr: &out}, []string{"-c", r.path}, strings.NewReader("1\nyes\n"), r.find, nil)
	if code == exitOK {
		t.Fatal("accepted a pasted confirmation")
	}
	r.unchanged("pasted confirmation")
}

func TestFinishRechecksWakeBeforeEnabling(t *testing.T) {
	for _, mode := range []string{"edited", "replaced"} {
		t.Run(mode, func(t *testing.T) {
			r := newFinishRig(t, spSession)
			s := finishSetup{cfg: r.load(), raw: []byte(r.before), wakeText: []byte("Example task"), maxSends: 3, wakes: &finishPart{chosen: true}, on: &finishPart{chosen: true}}
			s.folder, _ = os.Stat(s.cfg.Loop.StateDir)
			want := []byte("Other task")
			s.reload = func(path string) (*config.Config, error) {
				if mode == "replaced" {
					if err := os.Rename(s.wakeFile(), s.wakeFile()+".previous"); err != nil {
						t.Fatal(err)
					}
					want = s.wakeText
				}
				if err := os.WriteFile(s.wakeFile(), want, 0600); err != nil {
					t.Fatal(err)
				}
				return config.Load(path)
			}
			var out bytes.Buffer
			_, code := s.apply(env{ctx: t.Context(), stdout: &out, stderr: &out}, sinkInPlace)
			got, err := os.ReadFile(s.wakeFile())
			enabled, _, _ := r.state()
			if code != exitFailed || enabled || err != nil || !bytes.Equal(got, want) || !strings.Contains(out.String(), "wake file changed") {
				t.Fatalf("exit %d enabled %v file %v output %s", code, enabled, err, out.String())
			}
		})
	}
}

func TestFinishReportsEnabledAfterHistoryFailure(t *testing.T) {
	r := newFinishRig(t, spSession)
	if err := os.MkdirAll(filepath.Join(r.load().Loop.StateDir, "runs.jsonl"), 0700); err != nil {
		t.Fatal(err)
	}
	code, out, errs := r.finish("yes\n", "--task", "Example task", "--max-sends", "2")
	enabled, _, _ := r.state()
	if code != exitFailed || !enabled || !strings.Contains(errs, "enable was saved") || strings.Contains(errs, "not turned on") || !r.load().Loop.Agent.WakesObserved() {
		t.Fatalf("exit %d enabled %v %s %s", code, enabled, errs, out)
	}
}

func TestFinishReportsRegistrationFailures(t *testing.T) {
	for key, want := range map[string]string{session.DirEnv: "recording the observed session failed", registryDirEnv: "registration failed"} {
		t.Run(key, func(t *testing.T) {
			r := newFinishRig(t, spSession)
			s := finishSetup{cfg: r.load(), raw: []byte(r.before), wakeText: []byte("Example task"), maxSends: 3, wakes: &finishPart{chosen: true}, on: &finishPart{chosen: true}}
			s.folder, _ = os.Stat(s.cfg.Loop.StateDir)
			s.reload = func(path string) (*config.Config, error) {
				t.Setenv(key, r.path)
				return config.Load(path)
			}
			var out bytes.Buffer
			_, code := s.apply(env{ctx: t.Context(), stdout: &out, stderr: &out}, sinkInPlace)
			enabled, _, _ := r.state()
			if code != exitFailed || !enabled || !strings.Contains(out.String(), "enable was saved") || !strings.Contains(out.String(), want) {
				t.Fatalf("exit %d enabled %v %s", code, enabled, out.String())
			}
		})
	}
}

func TestFinishOfflineDoctorMatchesWakeReview(t *testing.T) {
	for _, wakes := range []bool{false, true} {
		r := newFinishRig(t, spSession)
		t.Setenv("PATH", r.dir+string(os.PathListSeparator)+os.Getenv("PATH"))
		events := r.load().Loop.Agent.Sessionpipe.EventsFile
		var args []string
		if wakes {
			args = []string{"--task", "Example task", "--max-sends", "2"}
		}
		if code, out, errs := r.finish("yes\n", args...); code != exitOK {
			t.Fatalf("%d %s %s", code, out, errs)
		}
		if err := os.WriteFile(events, nil, 0600); err != nil {
			t.Fatal(err)
		}
		code, out, errs := r.finish("")
		if code != exitOK || strings.Contains(out, "nothing is ever sent to the session") == wakes || !strings.Contains(out, "Every sessionpipe check") {
			t.Errorf("wakes %v exit %d %s %s", wakes, code, out, errs)
		}
	}
}

type finishWriteHook func()

func (h finishWriteHook) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte("Done: wake text saved")) {
		h()
	}
	return len(p), nil
}

func TestFinishLeavesAReplacementWhenConfigurationWriteStops(t *testing.T) {
	r := newFinishRig(t, spSession)
	s := finishSetup{cfg: r.load(), raw: []byte(r.before), wakeText: []byte("Example task"), maxSends: 3, wakes: &finishPart{chosen: true}, on: &finishPart{chosen: true}, reload: config.Load}
	s.folder, _ = os.Stat(s.cfg.Loop.StateDir)
	edited := r.before + "\n"
	hook := finishWriteHook(func() {
		if err := os.Rename(s.wakeFile(), s.wakeFile()+".previous"); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(s.wakeFile(), []byte("Keep me"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(r.path, []byte(edited), 0600); err != nil {
			t.Fatal(err)
		}
	})
	var out bytes.Buffer
	_, code := s.apply(env{ctx: t.Context(), stdout: hook, stderr: &out}, sinkInPlace)
	got, err := os.ReadFile(s.wakeFile())
	enabled, _, _ := r.state()
	if code != exitFailed || enabled || err != nil || string(got) != "Keep me" || r.config() != edited || !strings.Contains(out.String(), "wake file changed") {
		t.Fatalf("exit %d enabled %v file %v output %s", code, enabled, err, out.String())
	}
}

func finishSupervised(t *testing.T, running, installed bool) {
	t.Helper()
	old := finishSupervision
	finishSupervision = func(context.Context, string) (bool, bool) { return running, installed }
	t.Cleanup(func() { finishSupervision = old })
}

func TestFinishSaysWhetherASupervisorAlreadyRuns(t *testing.T) {
	const yours, sends = "starting that stays your step", "Sends to the session may begin at the next check."
	for name, c := range map[string]struct {
		running, installed, wakes bool
		want                      string
		sends                     bool
	}{
		"a supervisor runs, wakes configured":      {true, false, true, "A supervisor for this loop is running now", true},
		"a service is installed, wakes configured": {false, true, true, "This loop's service is installed", true},
		"neither, wakes configured":                {false, false, true, yours, false},
		"a supervisor runs, no wakes":              {true, false, false, "A supervisor for this loop is running now", false},
	} {
		t.Run(name, func(t *testing.T) {
			r := newFinishRig(t, spSession)
			finishSupervised(t, false, false)
			if c.wakes {
				if code, out, errs := r.finish("3\nyes\n", "--task", "Example task", "--max-sends", "3"); code != exitOK {
					t.Fatalf("%d %s %s", code, out, errs)
				}
			}
			finishSupervised(t, c.running, c.installed)
			_, out, errs := r.finish("no\n")
			review, _, asked := strings.Cut(out, "Type yes")
			if !asked || !strings.Contains(review, c.want) || strings.Contains(review, sends) != c.sends {
				t.Fatalf("the review: %s\n%s", out, errs)
			}
			if c.want != yours && strings.Contains(review, yours) {
				t.Errorf("the review still leaves the supervisor to the person:\n%s", review)
			}
		})
	}
}

func TestFinishStopsWhenASupervisorAppearsDuringTheReview(t *testing.T) {
	r := newFinishRig(t, spSession)
	finishSupervised(t, false, false)
	code, out := r.after(func() { finishSupervised(t, true, false) })
	if enabled, _, _ := r.state(); code != exitFailed || enabled || !strings.Contains(out, "appeared or went away while you read the review") {
		t.Fatalf("exit %d, on %v: %s", code, enabled, out)
	}
}

func TestFinishIsRefusedOnWindowsBeforeTheReview(t *testing.T) {
	r := newFinishRig(t, spSession)
	old := finishGOOS
	finishGOOS = "windows"
	t.Cleanup(func() { finishGOOS = old })
	code, out, errOut := r.finish("yes\n")
	if code != exitFailed || out != "" || !strings.Contains(errOut, "finish does not run on Windows") {
		t.Fatalf("exit %d: %s\n%s", code, errOut, out)
	}
	if all, _ := r.calls(); len(all) > 0 {
		t.Errorf("ran %q", all)
	}
	r.unchanged("Windows")
}

func TestFinishShowsAPartAgainWhenALeftOutPartChangesIt(t *testing.T) {
	const sends = "Sends to the session may begin at the next check."
	r := newFinishRig(t, spSession)
	finishSupervised(t, false, true)
	code, out, errs := r.finish("2\n2\nno\n", finishEverything(finishRepo(t))...)
	first, rest, asked := strings.Cut(out, "Type yes")
	if code != exitFailed || !asked || !strings.Contains(first, sends) {
		t.Fatalf("exit %d: %s\n%s", code, out, errs)
	}
	without, with, again := strings.Cut(rest, "Type yes")
	if !again || !strings.Contains(without, "With that choice, part 4 now reads:") || strings.Contains(without, sends) {
		t.Errorf("with wakes left out, part 4 was not shown again without its send line:\n%s", without)
	}
	if !strings.Contains(with, "With that choice, part 4 now reads:") || !strings.Contains(with, sends) {
		t.Errorf("with wakes put back, part 4 was not shown again with its send line:\n%s", with)
	}
	r.unchanged("an answer that is not yes")
}

func TestFinishListsTheReadItMadeAndTheFolderItCreates(t *testing.T) {
	r := newFinishRig(t, spSession)
	if err := os.RemoveAll(r.load().Loop.StateDir); err != nil {
		t.Fatal(err)
	}
	_, out, errs := r.finish("no\n")
	review, _, asked := strings.Cut(out, "Type yes")
	for _, want := range []string{"finish ran sessionpipe sink list, which changes nothing", "also creates the loop's state folder, which is missing", r.load().Loop.StateDir} {
		if !asked || !strings.Contains(review, want) {
			t.Errorf("the review lacks %q:\n%s\n%s", want, out, errs)
		}
	}
	if _, err := os.Lstat(r.load().Loop.StateDir); !os.IsNotExist(err) {
		t.Errorf("an answer that is not yes created the state folder: %v", err)
	}
}
