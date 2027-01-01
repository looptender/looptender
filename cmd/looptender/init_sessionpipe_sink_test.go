package main

import (
	"bufio"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/testexec"
)

type standInSinks struct {
	t       *testing.T
	dir     string
	program string
}

func newStandInSinks(t *testing.T) *standInSinks {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in is a shell script; the real program covers Windows")
	}
	ownWritableHome(t)
	asPersonOutsideBB(t)
	onTerminal(t, true)
	dir := t.TempDir()
	s := &standInSinks{t: t, dir: dir, program: filepath.Join(dir, "sessionpipe")}
	testexec.Script(t, s.program, `#!/bin/sh
d='`+dir+`'
printf '%s\n' "$*" >> "$d/calls"
env > "$d/env-$1"
case "$1" in
status)
  [ -f "$d/no-list" ] && exit 1
  printf '{"version":"0.22.1","harnesses":{},"sinks":[%s]}' "$(cat "$d/sinks" 2>/dev/null)" ;;
sink)
  case "$(cat "$d/mode" 2>/dev/null)" in
  refuse) exit 1 ;;
  pause) mv "$d/paused" "$(cat "$d/pause-path")" ;;
  quiet) exit 0 ;;
  lose-list) touch "$d/no-list"; exit 0 ;;
  hang) exec sleep 20 ;;
  esac
  printf '{"name":"%s","url":"%s","tier":%s}' "$7" "$3" "$5" > "$d/sinks" ;;
esac
`)
	return s
}

func (s *standInSinks) set(name, value string) {
	s.t.Helper()
	if err := os.WriteFile(filepath.Join(s.dir, name), []byte(value), 0o600); err != nil {
		s.t.Fatal(err)
	}
}

func (s *standInSinks) find(name string) (string, error) {
	if name == "sessionpipe" {
		return s.program, nil
	}
	return "", os.ErrNotExist
}

func (s *standInSinks) calls() (all, adds []string) {
	b, _ := os.ReadFile(filepath.Join(s.dir, "calls"))
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if line != "" {
			all = append(all, line)
		}
		if strings.HasPrefix(line, "sink ") {
			adds = append(adds, line)
		}
	}
	return all, adds
}

func (s *standInSinks) setup(answer string, args ...string) (dir, events, out string) {
	s.t.Helper()
	if !slices.Contains(args, "--events-file") {
		answer = "\n" + answer
	}
	code, dir, out, errOut := runObservedInit(s.t, answer, s.find, append([]string{"--session", spSession, "--name", "observed-example"}, args...)...)
	if code != exitOK {
		s.t.Fatalf("exit %d: %s\n%s", code, errOut, out)
	}
	cfg, err := config.Load(filepath.Join(dir, config.FileName))
	if err != nil {
		s.t.Fatal(err)
	}
	return dir, cfg.Loop.Agent.Sessionpipe.EventsFile, out
}

func TestSetupAddsTheSinkOnceAfterATypedYes(t *testing.T) {
	s := newStandInSinks(t)
	t.Setenv("ANTHROPIC_API_KEY", "fictional-key")
	_, events, out := s.setup("yes\n")
	_, adds := s.calls()
	if want := "sink add file:" + events + " --tier 0 --name looptender"; len(adds) != 1 || adds[0] != want {
		t.Fatalf("ran %q, want once %q", adds, want)
	}
	review, after, _ := strings.Cut(out, "Type yes to run it")
	for _, want := range []string{"\n  " + sessionpipeSinkLine(events) + "\n", events, "sessionpipe sink remove looptender",
		"sessionpipe sink list", "still writes to this file", "no other loop uses it", "Keep shared or pre-existing files",
		"every agent session on this computer, not only this one", "title, folder, repository, branch, model, link and account id", "this computer's name", "no conversation text", "folder mode excludes other accounts", "Check access lists", "start of a first prompt"} {
		if !strings.Contains(review, want) {
			t.Errorf("the review lacks %q:\n%s", want, review)
		}
	}
	if !strings.Contains(after, "sessionpipe lists the sink") || !strings.Contains(after, "Two steps to try it") || strings.Contains(after, "sink add") {
		t.Errorf("after adding, the steps still ask for it:\n%s", after)
	}
	for _, name := range []string{"env-sink", "env-status"} {
		env, err := os.ReadFile(filepath.Join(s.dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(env), "ANTHROPIC_API_KEY") || !strings.Contains(string(env), "PATH=") {
			t.Errorf("%s is not the allow-listed environment", name)
		}
	}
}

func TestSetupLeavesTheSinkToThePersonWithoutATypedYes(t *testing.T) {
	for name, answer := range map[string]string{"no answer": "", "enter": "\n", "y": "y\n", "YES": "YES\n", "no": "no\n", "yes and more": "yes please\n"} {
		t.Run(name, func(t *testing.T) {
			s := newStandInSinks(t)
			_, events, out := s.setup(answer)
			if _, adds := s.calls(); len(adds) != 0 {
				t.Errorf("ran %q", adds)
			}
			if !strings.Contains(out, "Not run. Nothing was changed in sessionpipe.") || strings.Count(out, "\n  "+sessionpipeSinkLine(events)+"\n") != 2 {
				t.Errorf("the command is not printed for the person:\n%s", out)
			}
		})
	}
}

func TestSetupRunsNoSessionpipeCommandWhereNoPersonAnswers(t *testing.T) {
	for name, c := range map[string]struct {
		terminal bool
		vars     map[string]string
		args     []string
	}{
		"no terminal":          {terminal: false},
		"non-interactive":      {terminal: true, args: []string{"--non-interactive"}},
		"json":                 {terminal: true, args: []string{"--non-interactive", "--json"}},
		"dry run":              {terminal: true, args: []string{"--dry-run"}},
		"a BB thread":          {terminal: true, vars: map[string]string{"BB_THREAD_ID": "thr_example"}},
		"a supervised session": {terminal: true, vars: map[string]string{"LOOPTENDER_SUPERVISED_LOOP": "/example/state"}},
		"an older marker":      {terminal: true, vars: map[string]string{"KEEPGOING_SUPERVISED_LOOP": "/example/state"}},
		"a Claude Code chat":   {terminal: true, vars: map[string]string{"CLAUDE_CODE_SESSION_ID": chatID}},
		"a Claude Code shell":  {terminal: true, vars: map[string]string{"CLAUDECODE": "1"}},
		"a Codex chat":         {terminal: true, vars: map[string]string{"CODEX_SESSION_ID": chatCodexID}},
		"an older Codex":       {terminal: true, vars: map[string]string{"CODEX_THREAD_ID": chatCodexID}},
	} {
		t.Run(name, func(t *testing.T) {
			s := newStandInSinks(t)
			onTerminal(t, c.terminal)
			for k, v := range c.vars {
				t.Setenv(k, v)
			}
			code, _, out, errOut := runObservedInit(t, "\nyes\nyes\nyes\n", s.find, append([]string{"--session", spSession, "--name", "observed-example"}, c.args...)...)
			if code != exitOK {
				t.Fatalf("exit %d: %s", code, errOut)
			}
			if all, _ := s.calls(); len(all) != 0 {
				t.Errorf("ran %q", all)
			}
			if name != "dry run" && (!strings.Contains(out, sinkManual) || !strings.Contains(out, sinkList) || !strings.Contains(out, "sessionpipe sink add ")) {
				t.Errorf("the command is not printed:\n%s", out)
			}
		})
	}
}

func TestSetupNeverReplacesAnotherSink(t *testing.T) {
	for name, c := range map[string]struct {
		sinks, events string
		want          []string
	}{
		"same name, another file": {`{"name":"looptender","url":"file:/example/other.jsonl","tier":0}`, "", []string{"already has a sink named looptender", strconv.Quote("/example/other.jsonl"), "set sessionpipe.events_file", "Keep the existing sink"}},
		"same name, a receiver":   {`{"name":"looptender","url":"https://receiver.example.com/FICTIONAL","tier":2}`, "", []string{"writes somewhere else", "Keep the existing sink"}},
		"this file, above tier 0": {`{"name":"mine","url":"file:EVENTS","tier":1}`, "events.jsonl", []string{"already writes this file at tier 1"}},
	} {
		t.Run(name, func(t *testing.T) {
			s := newStandInSinks(t)
			var args []string
			if c.events != "" {
				events := filepath.Join(t.TempDir(), c.events)
				c.sinks = strings.ReplaceAll(c.sinks, "EVENTS", events)
				args = []string{"--events-file", events}
			}
			s.set("sinks", c.sinks)
			_, _, out := s.setup("yes\nyes\n", args...)
			if _, adds := s.calls(); len(adds) != 0 {
				t.Errorf("ran %q", adds)
			}
			for _, want := range append(c.want, "Nothing was changed there") {
				if !strings.Contains(out, want) {
					t.Errorf("output lacks %q:\n%s", want, out)
				}
			}
			if strings.Contains(out, "FICTIONAL") || strings.Contains(out, "Type yes") || strings.Contains(out, "sink remove") {
				t.Errorf("the output asks, recommends removal or shows a receiver's address:\n%s", out)
			}
		})
	}
}

func TestSetupFindsItsSinkAlreadyThere(t *testing.T) {
	s := newStandInSinks(t)
	events := filepath.Join(t.TempDir(), "events.jsonl")
	s.set("sinks", `{"name":"mine","url":"file:`+events+`","tier":0}`)
	_, _, out := s.setup("yes\n", "--events-file", events)
	if _, adds := s.calls(); len(adds) != 0 {
		t.Errorf("ran %q", adds)
	}
	if !strings.Contains(out, "already writes this events file") || !strings.Contains(out, "Two steps to try it") {
		t.Errorf("output:\n%s", out)
	}
}

func TestSetupReportsASinkItCouldNotConfirmAndNeverRetries(t *testing.T) {
	old := sinkAddTimeout
	sinkAddTimeout = 2 * time.Second
	t.Cleanup(func() { sinkAddTimeout = old })
	for mode, want := range map[string]string{
		"refuse":    "ended with code 1 and does not list the sink, so it was not added",
		"quiet":     "Whether sessionpipe added the sink is unknown",
		"lose-list": "Whether sessionpipe added the sink is unknown",
		"hang":      "Whether sessionpipe added the sink is unknown",
	} {
		t.Run(mode, func(t *testing.T) {
			s := newStandInSinks(t)
			s.set("mode", mode)
			_, _, out := s.setup("yes\nyes\nyes\n")
			if _, adds := s.calls(); len(adds) != 1 {
				t.Errorf("ran it %d times", len(adds))
			}
			if !strings.Contains(out, want) || !strings.Contains(out, "not tried again") || !strings.Contains(out, "Three steps to try it") {
				t.Errorf("output lacks %q:\n%s", want, out)
			}
		})
	}
	t.Run("no list beforehand", func(t *testing.T) {
		s := newStandInSinks(t)
		s.set("no-list", "")
		_, _, out := s.setup("yes\n")
		if _, adds := s.calls(); len(adds) != 0 || strings.Contains(out, "Type yes") || strings.Contains(out, "sessionpipe sink add ") {
			t.Errorf("ran %q:\n%s", adds, out)
		}
	})
}

func TestSetupOffersTheSinkOnlyForAPrivateFile(t *testing.T) {
	for name, c := range map[string]struct {
		folder, file os.FileMode
		offered      bool
	}{
		"a private folder":                  {folder: 0o700, offered: true},
		"an open folder":                    {folder: 0o755},
		"an open folder, a private file":    {folder: 0o755, file: 0o600},
		"a group writable file":             {folder: 0700, file: 0660},
		"an open folder, a readable file":   {folder: 0o755, file: 0o644},
		"a private folder, a readable file": {folder: 0o700, file: 0o644, offered: true},
	} {
		t.Run(name, func(t *testing.T) {
			s := newStandInSinks(t)
			folder := filepath.Join(t.TempDir(), "events")
			if err := os.Mkdir(folder, c.folder); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(folder, c.folder); err != nil {
				t.Fatal(err)
			}
			events := filepath.Join(folder, "events.jsonl")
			if c.file != 0 {
				if err := os.WriteFile(events, nil, c.file); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(events, c.file); err != nil {
					t.Fatal(err)
				}
			}
			_, _, out := s.setup("yes\n", "--events-file", events)
			if _, adds := s.calls(); (len(adds) == 1) != c.offered {
				t.Errorf("ran %q:\n%s", adds, out)
			}
			if !c.offered && !strings.Contains(out, "other users of this computer could read the events file") {
				t.Errorf("the output does not say why:\n%s", out)
			}
		})
	}
}

func TestSetupThatWakesAsksForTheSinkSeparately(t *testing.T) {
	wake := []string{"--wake-when-idle", "--task", "Fictional text", "--max-sends", "3"}
	for name, c := range map[string]struct {
		answers, steps string
		adds           int
	}{
		"yes to both":          {"yes\nyes\n", "Three steps to try it", 1},
		"yes to the wake only": {"yes\nno\n", "Four steps to try it", 0},
	} {
		t.Run(name, func(t *testing.T) {
			s := newStandInSinks(t)
			_, _, out := s.setup(c.answers, wake...)
			all, adds := s.calls()
			if len(adds) != c.adds || slices.ContainsFunc(all, func(l string) bool { return strings.HasPrefix(l, "ask") || strings.HasPrefix(l, "control") }) {
				t.Errorf("ran %q", all)
			}
			for _, want := range []string{"This loop will SEND", c.steps, "\n  " + wakeAskOn + "\n", "\n  " + wakeAllowFolder + "\n"} {
				if !strings.Contains(out, want) {
					t.Errorf("output lacks %q:\n%s", want, out)
				}
			}
		})
	}
	s := newStandInSinks(t)
	code, dir, out, _ := runObservedInit(t, "\nno\nyes\n", s.find, append([]string{"--session", spSession, "--name", "observed-example"}, wake...)...)
	if all, _ := s.calls(); code == exitOK || len(all) != 0 {
		t.Errorf("a refused wake setup: exit %d, ran %q:\n%s", code, all, out)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Error("a refused wake setup left a directory")
	}
}

type sinkReviewAnswer struct {
	change func() error
	err    error
}

func (a *sinkReviewAnswer) Read(p []byte) (int, error) {
	a.err = a.change()
	return copy(p, "yes\n"), nil
}

func TestSetupRechecksSinkBeforeAddingIt(t *testing.T) {
	for _, name := range []string{"conflict", "listing", "privacy", "replacement", "existing file", "folder"} {
		t.Run(name, func(t *testing.T) {
			s := newStandInSinks(t)
			dir := t.TempDir()
			if err := os.Chmod(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			events := filepath.Join(dir, "events")
			if name == "existing file" {
				if err := os.WriteFile(events, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			answer := &sinkReviewAnswer{change: func() error {
				switch name {
				case "folder":
					if err := os.Rename(dir, dir+"-original"); err != nil {
						return err
					}
					return os.Mkdir(dir, 0o700)
				case "existing file":
					if err := os.Rename(events, events+"-original"); err != nil {
						return err
					}
					return os.WriteFile(events, nil, 0o600)
				case "replacement":
					return os.WriteFile(filepath.Join(dir, "events"), nil, 0600)
				case "conflict":
					return os.WriteFile(filepath.Join(s.dir, "sinks"), []byte(`{"name":"looptender","url":"file:/example/other","tier":0}`), 0o600)
				case "listing":
					return os.WriteFile(filepath.Join(s.dir, "no-list"), nil, 0o600)
				default:
					return os.Chmod(dir, 0o755)
				}
			}}
			var out strings.Builder
			e := env{ctx: t.Context(), stdout: &out, stderr: &out}
			result := offerSink(e, initPrompter{terminal: true, r: bufio.NewReader(answer)}, s.find, filepath.Join(dir, "events"), filepath.Join(dir, "example.yaml"))
			if answer.err != nil {
				t.Fatal(answer.err)
			}
			if _, adds := s.calls(); len(adds) != 0 || result == sinkInPlace || !strings.Contains(out.String(), "Type yes") {
				t.Fatalf("got %v, adds %q: %s", result, adds, out.String())
			}
		})
	}
}

func TestSetupRefusesQueuedSinkAnswer(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	events := filepath.Join(dir, "events")
	s := newStandInSinks(t)
	code, _, out, errOut := runObservedReader(t, strings.NewReader("yes\nyes\n"), s.find, "--session", spSession, "--name", "orchard", "--events-file", events, "--wake-when-idle", "--task", "Check the orchard", "--max-sends", "3")
	if _, adds := s.calls(); code != exitOK || !strings.Contains(out, "Type yes to run it") || len(adds) != 0 {
		t.Fatalf("queued answer: %d %v %s", code, adds, errOut)
	}
}

func TestSetupSinkConflictWinsOverReady(t *testing.T) {
	for _, sinks := range []string{
		`{"name":"mine","url":"file:EVENTS","tier":0,"paused":true}`,
		`{"name":"mine","url":"file:EVENTS","tier":0},{"name":"other","url":"file:EVENTS","tier":1}`,
		`{"name":"other","url":"file:EVENTS","tier":1},{"name":"mine","url":"file:EVENTS","tier":0}`,
	} {
		s := newStandInSinks(t)
		file := filepath.Join(s.dir, "events")
		s.set("sinks", strings.ReplaceAll(sinks, "EVENTS", file))
		l, err := readSinks(t.Context(), s.program, file, "example.yaml")
		if err != nil || l.here || l.conflict == "" {
			t.Errorf("unsafe sink listing: %+v %v", l, err)
		}
	}
}

func TestSetupSinkRefusesSharedLinks(t *testing.T) {
	s := newStandInSinks(t)
	if err := os.Chmod(s.dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(s.dir, "events")
	if err := os.WriteFile(file, nil, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(file, filepath.Join(t.TempDir(), "second")); err != nil {
		t.Fatal(err)
	}
	if eventsFileIsPrivate(file) {
		t.Fatal("accepted linked file")
	}
}

func TestSetupReusesAnActiveSinkWhenAnotherOwnsTheDefaultName(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		s := newStandInSinks(t)
		events := filepath.Join(s.dir, "orchard.jsonl")
		sinks := []string{
			`{"name":"orchard","url":"file:` + events + `","tier":0}`,
			`{"name":"looptender","url":"file:/example/grove.jsonl","tier":0}`,
		}
		if reverse {
			slices.Reverse(sinks)
		}
		s.set("sinks", strings.Join(sinks, ","))
		_, selected, out := s.setup("yes\n", "--events-file", events)
		all, adds := s.calls()
		if selected != events || len(all) != 1 || len(adds) != 0 || !strings.Contains(out, "already writes this events file") {
			t.Errorf("reuse %v: calls %q selected %q output %s", reverse, all, selected, out)
		}
		for _, unsafe := range []string{"sink remove", "sink add", "set sessionpipe.events_file", "resolve the problem", "Type yes"} {
			if strings.Contains(out, unsafe) {
				t.Errorf("reuse %v suggests %q", reverse, unsafe)
			}
		}
	}
}
