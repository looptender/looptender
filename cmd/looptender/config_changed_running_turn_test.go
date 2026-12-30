//go:build darwin || linux

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/testexec"
)

type runningTurn struct {
	*fixture
	dir, reg, key string
	turn          runner.Dir
}

func (r *runningTurn) phase(t *testing.T) runner.Phase {
	t.Helper()
	st, err := r.turn.Status()
	if err != nil {
		t.Fatal(err)
	}
	return st.Phase
}

func newRunningTurn(t *testing.T, target, agent string) *runningTurn {
	t.Helper()
	f := newFixture(t)
	cli := filepath.Join(f.dir, "agent-stand-in")
	testexec.Script(t, cli, "#!/bin/sh\ncat >/dev/null\nsleep 60\n")
	raw, err := os.ReadFile(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	i, j := strings.Index(text, "  adapter: bb"), strings.Index(text, "  prompt:")
	if i < 0 || j < i {
		t.Fatalf("%s", text)
	}
	text = text[:i] + strings.NewReplacer("CLI", cli, "WORKDIR", f.dir).Replace(agent) + text[j:]
	write(t, f.cfg, text, 0o600)
	r := &runningTurn{fixture: f, dir: filepath.Join(f.dir, "state")}
	r.turn = runner.Dir(filepath.Join(r.dir, "targets", target))
	if code, out, errs := f.run("enable"); code != exitOK {
		t.Fatal(out, errs)
	}
	f.tick()
	waitUntil(t, "the turn to run", func() bool { return r.phase(t) == runner.Running })
	t.Cleanup(func() { _ = r.turn.Stop() })
	r.reg, r.key = laneRegistry(t, f)
	return r
}

const codexStandIn = "  adapter: codex\n  provider: codex\n  codex: {workdir: \"WORKDIR\", cli: \"CLI\"}\n"

func TestAStopEndsTheRunningTurnOfAHeadlessLoopWhoseConfigurationChanged(t *testing.T) {
	stops := map[string]func(t *testing.T, r *runningTurn) (int, string){
		"stop":             func(t *testing.T, r *runningTurn) (int, string) { return r.stop("stop") },
		"stop immediately": func(t *testing.T, r *runningTurn) (int, string) { return r.stop("stop", "--immediately") },
		"client apply": func(t *testing.T, r *runningTurn) (int, string) {
			_, review, errs := runClientReview(t, "review", "stop", "--loop", r.key, "--directory", r.reg, "--json")
			if review.Preview == nil || !strings.Contains(strings.Join(review.Preview.Lines, "\n"), stopTurnEnds) {
				t.Fatalf("%+v %s", review, errs)
			}
			if r.phase(t) != runner.Running {
				t.Error("the review ended the turn")
			}
			code, reply, errs := runClientReview(t, "apply", "stop", "--loop", r.key, "--expect", review.Preview.Expect, "--directory", r.reg, "--json")
			if reply.Result == nil || reply.Result.Outcome != "done" {
				t.Fatalf("%+v %s", reply, errs)
			}
			return code, reply.Result.Text
		},
		"every loop": func(t *testing.T, r *runningTurn) (int, string) {
			c := r.studio(t)
			prep := c.prepareAs("example-session", panelGroupKey, "stop", true)
			if prep.Preview == nil || !strings.Contains(strings.Join(reviewTexts(prep.Preview.Lines), "\n"), "ended when you confirm") {
				t.Fatalf("%+v", prep)
			}
			done := c.confirm("example-session", panelGroupKey, "stop", prep.Preview.Form, holdOptions{})
			if done.Result == nil || done.Result.Outcome != "done" || !strings.Contains(done.Result.Text, "Stopped 1 loop now") {
				t.Fatalf("%+v", done.Result)
			}
			return exitOK, stopTurnEnded
		},
		"Studio": func(t *testing.T, r *runningTurn) (int, string) {
			c := r.studio(t)
			prep := c.prepareAs("example-session", r.key, "stop", true)
			if prep.Preview == nil || !strings.Contains(strings.Join(reviewTexts(prep.Preview.Lines), "\n"), stopTurnEnds) {
				t.Fatalf("%+v", prep)
			}
			done := c.confirm("example-session", r.key, "stop", prep.Preview.Form, holdOptions{})
			return exitOK, done.Result.Text
		},
	}
	edits := map[string]func(t *testing.T, r *runningTurn){
		"changed file": func(t *testing.T, r *runningTurn) {
			program, ran := recordingProgram(t)
			raw, _ := os.ReadFile(r.cfg)
			i := strings.Index(string(raw), "cli: ")
			write(t, r.cfg, string(raw)[:i]+"cli: \""+program+"\"}"+string(raw)[i+strings.Index(string(raw)[i:], "\n"):], 0o600)
			t.Cleanup(func() {
				if ran() != "" {
					t.Errorf("the changed file's program ran: %s", ran())
				}
			})
		},
		"route file after a moved state folder": func(t *testing.T, r *runningTurn) {
			write(t, recordOnlyFallbacks(t, r.fixture, filepath.Join(r.fixture.dir, "earlier"), "earlier"), "[", 0o600)
		},
		"file that does not parse": func(t *testing.T, r *runningTurn) { write(t, r.cfg, "loop: [\n", 0o600) },
	}
	for how, stop := range stops {
		for name, edit := range edits {
			t.Run(how+" "+name, func(t *testing.T) {
				r := newRunningTurn(t, state.Primary, codexStandIn)
				recordedBeforeAnEdit(t, r.cfg, r.dir, configChangedNote)
				edit(t, r)
				code, text := stop(t, r)
				if code != exitOK || !strings.Contains(text, stopTurnEnded) || strings.Contains(text, "does not end a running turn") {
					t.Errorf("%d %s", code, text)
				}
				waitUntil(t, "the turn to end", func() bool { return r.phase(t) != runner.Running })
				if ctl := holdsOf(t, r.dir); !ctl.Stop {
					t.Errorf("not saved: %+v", ctl)
				}
			})
		}
	}
}

func (r *runningTurn) stop(args ...string) (int, string) {
	code, out, errs := r.run(args...)
	return code, out + errs
}

func (r *runningTurn) studio(t *testing.T) *panelChanges {
	t.Helper()
	reader := &dockReader{directory: r.reg, refresh: dockDefaultRefresh, staleAfter: defaultStaleAfter, query: inspectDaemon, ctx: t.Context()}
	c, err := newPanelChanges(t.Context(), r.reg, reader, time.Now(), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	c.caller = ""
	return c
}

func TestAStopLeavesATurnItCannotTraceToTheRecordedFolder(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, r *runningTurn){
		"unreadable record": func(t *testing.T, r *runningTurn) { recordedBeforeAnEdit(t, r.cfg, r.dir, configUnreadableNote) },
		"route id that leaves the folder": func(t *testing.T, r *runningTurn) {
			recordedBeforeAnEdit(t, r.cfg, r.dir, configChangedNote)
			st, err := state.Load(r.dir)
			if err != nil {
				t.Fatal(err)
			}
			st.ActiveTarget = "../targets/primary"
			if err := state.Save(r.dir, st); err != nil {
				t.Fatal(err)
			}
		},
		"linked turn folder": func(t *testing.T, r *runningTurn) {
			recordedBeforeAnEdit(t, r.cfg, r.dir, configChangedNote)
			moved := filepath.Join(r.fixture.dir, "moved")
			if err := os.Rename(string(r.turn), moved); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(moved, string(r.turn)); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRunningTurn(t, state.Primary, codexStandIn)
			change(t, r)
			code, text := r.stop("stop")
			if code != exitOK || !strings.Contains(text, stopChangedLine) || strings.Contains(text, stopTurnEnded) {
				t.Errorf("%d %s", code, text)
			}
			if exists(filepath.Join(string(r.turn), "stop-request.json")) || r.phase(t) != runner.Running {
				t.Error("the turn was asked to stop")
			}
			if ctl, err := control.Load(r.dir); err != nil || !ctl.Stop {
				t.Errorf("%+v %v", ctl, err)
			}
		})
	}
}

func registeredID(t *testing.T, reg string) string {
	t.Helper()
	f, err := registry.Load(reg)
	if err != nil || len(f.Entries) != 1 {
		t.Fatal(err)
	}
	return f.Entries[0].ID
}

func TestClientStopReportsAnEndedTurn(t *testing.T) {
	r := newRunningTurn(t, state.Primary, codexStandIn)
	recordedBeforeAnEdit(t, r.cfg, r.dir, configChangedNote)
	rep, code := applyClientHold(t.Context(), r.reg, registeredID(t, r.reg), "stop")
	raw, _ := json.Marshal(rep)
	if code != exitOK || !rep.TurnEnded || rep.LeftBecause != configChangedReason || !strings.Contains(string(raw), `"turnEnded":true`) {
		t.Errorf("%d %s", code, raw)
	}
	if again, code := applyClientHold(t.Context(), r.reg, registeredID(t, r.reg), "pause"); code != exitOK || again.TurnEnded {
		t.Errorf("%d %+v", code, again)
	}
}
