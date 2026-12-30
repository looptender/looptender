//go:build darwin || linux

package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/telegram"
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
	return newRunningTurnOf(t, target, agent, "#!/bin/sh\ncat >/dev/null\nsleep 60\n")
}

func newRunningTurnOf(t *testing.T, target, agent, script string) *runningTurn {
	t.Helper()
	if home := os.Getenv("HOME"); filepath.Base(home) != "own-home" {
		t.Setenv("HOME", filepath.Join(t.TempDir(), "own-home"))
		t.Setenv("XDG_STATE_HOME", "")
	}
	f := newFixture(t)
	cli := filepath.Join(f.dir, "agent-stand-in")
	testexec.Script(t, cli, script)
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
			return exitOK, strings.Join(done.Result.Lines, "\n")
		},
		"Studio": func(t *testing.T, r *runningTurn) (int, string) {
			c := r.studio(t)
			prep := c.prepareAs("example-session", r.key, "stop", true)
			if prep.Preview == nil || !strings.Contains(strings.Join(reviewTexts(prep.Preview.Lines), "\n"), stopTurnEnds) {
				t.Fatalf("%+v", prep)
			}
			done := c.confirm("example-session", r.key, "stop", prep.Preview.Form, holdOptions{})
			if done.Result == nil || done.Result.Outcome != "done" {
				t.Fatalf("%+v", done)
			}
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
				if code != exitOK || !strings.Contains(text, saysEnded(how)) || strings.Contains(text, "does not end a running turn") {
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

func saysEnded(how string) string {
	if how == "every loop" {
		return ": stopped now."
	}
	return stopTurnEnded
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

const slowStandIn = "#!/bin/sh\ntrap '' TERM\ncat >/dev/null\nwhile :; do sleep 1; done\n"

func (r *runningTurn) kill(t *testing.T) {
	t.Helper()
	st, err := r.turn.Status()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(-st.Record.PID, syscall.SIGKILL) })
}

func TestAStopSaysWhenTheTurnWasAskedButNotSeenToEnd(t *testing.T) {
	for how, stop := range map[string]func(t *testing.T, r *runningTurn) string{
		"stop": func(t *testing.T, r *runningTurn) string {
			code, text := r.stop("stop")
			if code != exitOK {
				t.Errorf("%d", code)
			}
			return text
		},
		"client": func(t *testing.T, r *runningTurn) string {
			rep, code := applyClientHold(t.Context(), r.reg, registeredID(t, r.reg), "stop")
			if res := panelOutcome("stop", rep); code != exitOK || !rep.TurnAsked || rep.TurnEnded || res.Outcome != "partial" {
				t.Errorf("%d %+v %+v", code, rep, res)
			}
			return panelOutcome("stop", rep).Text
		},
		"Telegram": func(t *testing.T, r *runningTurn) string {
			rep, code := applyClientHold(t.Context(), r.reg, registeredID(t, r.reg), "stop")
			toast, text := formatTelegramHoldOutcome(telegram.ActionStop, rep, code)
			if toast != "Stop saved" {
				t.Error(toast)
			}
			return text
		},
		"every loop": func(t *testing.T, r *runningTurn) string {
			g := r.stopEveryLoop(t, false)
			if g.Outcome != "partial" || !strings.Contains(g.Text, panelGroupAskedLine(1)) || strings.Contains(g.Text, panelGroupUnendedLine(1)) {
				t.Errorf("%+v", g)
			}
			return strings.ReplaceAll(strings.Join(g.Lines, "\n"), "its running turn was asked to end and was not seen to end", stopTurnAsked)
		},
	} {
		t.Run(how, func(t *testing.T) {
			r := newRunningTurnOf(t, state.Primary, codexStandIn, slowStandIn)
			r.kill(t)
			recordedBeforeAnEdit(t, r.cfg, r.dir, configChangedNote)
			text := stop(t, r)
			if !strings.Contains(text, stopTurnAsked) || strings.Contains(text, stopTurnEnded) || strings.Contains(text, stopChangedLine) {
				t.Error(text)
			}
			if r.phase(t) == runner.NeverRun || !holdsOf(t, r.dir).Stop {
				t.Error("the stop was not saved")
			}
		})
	}
}

func (r *runningTurn) stopEveryLoop(t *testing.T, lanes bool) panelGroupResult {
	t.Helper()
	digest := controlDigest(holdsOf(t, r.dir))
	return panelGroupApply(t.Context(), r.reg, "stop", "", "", []panelGroupTarget{{Key: r.key, Digest: digest, Lanes: lanes}}, map[string]string{r.key: "example-loop"}, lanes)
}

func TestTelegramSaysTheTurnEnded(t *testing.T) {
	r := newRunningTurn(t, state.Primary, codexStandIn)
	recordedBeforeAnEdit(t, r.cfg, r.dir, configChangedNote)
	rep, code := applyClientHold(t.Context(), r.reg, registeredID(t, r.reg), "stop")
	if toast, text := formatTelegramHoldOutcome(telegram.ActionStop, rep, code); toast != "Stopped" || text != stopTurnEnded {
		t.Errorf("%s: %s", toast, text)
	}
}

func TestAStopWithLanesEndsTheTurnAndSaysTheLanesKeepRunning(t *testing.T) {
	t.Run("one loop", func(t *testing.T) {
		r := newRunningTurn(t, state.Primary, codexStandIn)
		recordedBeforeAnEdit(t, r.cfg, r.dir, configChangedNote)
		rep, _ := applyClientHoldWith(t.Context(), r.reg, registeredID(t, r.reg), "stop", "", "", holdOptions{Lanes: true})
		if res := panelOutcome("stop", rep); res.Outcome != "partial" || !strings.Contains(res.Text, stopTurnEnded+" "+stopChangedLanes) {
			t.Errorf("%+v", res)
		}
	})
	t.Run("every loop", func(t *testing.T) {
		r := newRunningTurn(t, state.Primary, codexStandIn)
		recordedBeforeAnEdit(t, r.cfg, r.dir, configChangedNote)
		g := r.stopEveryLoop(t, true)
		text := strings.Join(g.Lines, "\n")
		if g.Outcome != "partial" || !strings.Contains(text, "stopped now; its lanes are not stopped now and keep running until a check carries out the saved stop") || strings.Contains(text+g.Text, "next check goes on") {
			t.Errorf("%+v", g)
		}
	})
}

func TestAStopLeavesTheTurnOfAnotherLoopOrAnEarlierRoute(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, r, other *runningTurn){
		"turn folder replaced by a link to another loop's": func(t *testing.T, r, other *runningTurn) {
			if err := os.Rename(string(r.turn), string(r.turn)+"-aside"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(string(other.turn), string(r.turn)); err != nil {
				t.Fatal(err)
			}
		},
		"turn record copied from another loop": func(t *testing.T, r, other *runningTurn) {
			raw, err := os.ReadFile(filepath.Join(string(other.turn), "run.json"))
			if err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(string(r.turn), "run.json"), string(raw), 0o600)
		},
		"saved state that names another route": func(t *testing.T, r, other *runningTurn) {
			if err := os.Rename(string(r.turn), filepath.Join(r.dir, "targets", "earlier")); err != nil {
				t.Fatal(err)
			}
			st, err := state.Load(r.dir)
			if err != nil {
				t.Fatal(err)
			}
			st.ActiveTarget = "earlier"
			if err := state.Save(r.dir, st); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			r, other := newRunningTurn(t, state.Primary, codexStandIn), newRunningTurn(t, state.Primary, codexStandIn)
			r.kill(t)
			recordedBeforeAnEdit(t, r.cfg, r.dir, configChangedNote)
			change(t, r, other)
			if code, text := r.stop("stop"); code != exitOK {
				t.Errorf("%d %s", code, text)
			}
			if exists(filepath.Join(string(other.turn), "stop-request.json")) || other.phase(t) != runner.Running {
				t.Error("the other loop's turn was asked to stop")
			}
			if name == "saved state that names another route" && exists(filepath.Join(r.dir, "targets", "earlier", "stop-request.json")) {
				t.Error("the turn of the earlier route was asked to stop")
			}
		})
	}
}

func TestStoppingEveryLoopKeepsToItsTime(t *testing.T) {
	r := newRunningTurnOf(t, state.Primary, codexStandIn, slowStandIn)
	r.kill(t)
	recordedBeforeAnEdit(t, r.cfg, r.dir, configChangedNote)
	if rep, _ := applyClientHoldWith(t.Context(), r.reg, registeredID(t, r.reg), "stop", "", "", holdOptions{LeaveTurn: true}); rep.TurnAsked {
		t.Fatalf("%+v", rep)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	began := time.Now()
	cfg, err := config.Load(r.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := stopNow(ctx, cfg, stopNowWait, ""); !got.TurnAsked || got.TurnEnded || time.Since(began) > 2*time.Second {
		t.Errorf("%+v after %s", got, time.Since(began))
	}
}
