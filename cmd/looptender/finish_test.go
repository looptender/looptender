package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/nativelane"
)

type finishRig struct {
	*standInSinks
	path   string
	before string
}

func newFinishRig(t *testing.T, session string) *finishRig {
	t.Helper()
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
	code := finishCommand(e, append([]string{"-c", r.path}, args...), strings.NewReader(answer), r.find, none)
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
	for _, want := range []string{"1. Let sessionpipe", "2. Turn the loop on", sinkHolds, sinkUndo, sessionpipeSinkLine(r.load().Loop.Agent.Sessionpipe.EventsFile), "Not included: wakes", "Not included: lanes", " disable -c "} {
		if !strings.Contains(review, want) {
			t.Errorf("the review lacks %q:\n%s", want, review)
		}
	}
	if strings.Contains(after, "sessionpipe sink add ") || strings.Contains(after, wakeAskOn) || !strings.Contains(after, chatPasteHeading) {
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
	for _, want := range []string{"This loop will SEND to a session", "| Fictional task: carry on", "at most 3 sends", "Caps            2 running, 5 a day", "example-model", "stored logins", repo} {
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
	if _, adds := r.calls(); code != exitOK || len(adds) > 0 || !strings.Contains(out, "1. Turn the loop on") || !strings.Contains(out, "/example/other.jsonl") {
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
