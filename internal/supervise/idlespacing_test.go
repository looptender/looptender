package supervise

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

// idleSpacingInput's facts, one row each. An idle wake is recorded at t0 on
// a session whose log holds 3 turn requests and 3 turn starts; the check 5
// minutes later sees what the row changed. Unchanged is 1 when the wake
// counts as having changed nothing, and 0 when the spacing starts over.
func TestIdleSpacingInputFacts(t *testing.T) {
	m := time.Minute
	before := &decide.TurnCounts{Requests: 3, Starts: 3}
	ended := &decide.TurnCounts{Requests: 4, Starts: 4} // the wake's own request and turn
	type world struct {
		tk  *tick
		obs decide.Observation
		ctl control.File
	}
	cases := []struct {
		name    string
		mut     func(t *testing.T, w *world)
		want    int
		cleared bool
		noTurns bool // an adapter that cannot count turns, at the wake and after
	}{
		{"an adapter that cannot count turns: a later idle check counts", func(*testing.T, *world) {}, 1, false, true},
		{"nothing changed and the wake's turn ended: unchanged", func(*testing.T, *world) {}, 1, false, false},
		{"the wake's request is not in the log yet: not counted", func(_ *testing.T, w *world) { w.obs.Turns = before }, 0, false, false},
		{"the wake's turn has not started: not counted", func(_ *testing.T, w *world) { w.obs.Turns = &decide.TurnCounts{Requests: 4, Starts: 3} }, 0, false, false},
		{"a person's message started another turn: reset", func(_ *testing.T, w *world) { w.obs.Turns = &decide.TurnCounts{Requests: 5, Starts: 5} }, 0, false, false},
		{"a person's message queued into the wake's turn: reset", func(_ *testing.T, w *world) { w.obs.Turns = &decide.TurnCounts{Requests: 5, Starts: 4} }, 0, false, false},
		{"another turn started without a new request: reset", func(_ *testing.T, w *world) { w.obs.Turns = &decide.TurnCounts{Requests: 4, Starts: 5} }, 0, false, false},
		{"a child outcome notice: reset", func(_ *testing.T, w *world) { w.obs.ChildOutcome = 9 }, 0, false, false},
		{"a goal revision: reset", func(t *testing.T, w *world) {
			if _, err := control.WriteGoal(w.tk.loop.StateDir, "example-loop", "thr_example", control.GoalSpec{Title: "Example goal", ObjectiveRefs: []string{"example/objective.md"}, AcceptanceRefs: []string{"example/acceptance.md"}}, "", 0); err != nil {
				t.Fatal(err)
			}
		}, 0, false, false},
		{"a target change: reset", func(_ *testing.T, w *world) {
			w.tk.st.ActiveTarget, w.tk.st.TargetSetBy = "example-fallback", state.SetByHandoff
		}, 0, false, false},
		{"a handoff or switch-back: reset", func(_ *testing.T, w *world) { w.tk.st.LastHandoffAt = t0.Add(m) }, 0, false, false},
		{"Git progress: reset", func(_ *testing.T, w *world) { w.tk.st.ProgressChangedAt = t0.Add(m) }, 0, false, false},
		{"a control change, such as resume: reset", func(_ *testing.T, w *world) { w.ctl.UpdatedAt = t0.Add(m) }, 0, false, false},
		{"the session in error: record cleared", func(_ *testing.T, w *world) { w.obs.State = decide.Error }, 0, true, false},
		{"a direct lane in error: record cleared", func(_ *testing.T, w *world) { w.obs.ErroredChildren = []string{"thr_example_lane"} }, 0, true, false},
		{"the key turned off: record cleared", func(_ *testing.T, w *world) { w.tk.loop.Progress.IdleSpacing = nil }, 0, true, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			loop := config.Loop{Name: "example-loop", StateDir: t.TempDir()}
			loop.Progress.Repositories = []string{"/example/repo"}
			loop.Progress.IdleSpacing = &config.IdleSpacing{First: config.Duration{Duration: 10 * m}, Max: config.Duration{Duration: 2 * time.Hour}}
			w := &world{tk: &tick{loop: loop, now: t0}, ctl: control.File{UpdatedAt: t0.Add(-time.Hour)}}
			w.obs = decide.Observation{State: decide.Idle, Turns: before}
			if c.noTurns {
				w.obs.Turns = nil
			}
			in := decide.Input{IdleSpacing: w.tk.idleSpacingInput(w.obs, w.ctl)}
			w.tk.recordIdleWake(in, false)
			if w.tk.st.IdleSpacing == nil {
				t.Fatal("no record after the wake")
			}
			w.tk.now = t0.Add(5 * m)
			w.obs.Turns = ended
			c.mut(t, w)
			if c.noTurns {
				w.obs.Turns = nil
			}
			got := w.tk.idleSpacingInput(w.obs, w.ctl)
			if got.Unchanged != c.want {
				t.Fatalf("Unchanged %d, want %d", got.Unchanged, c.want)
			}
			if c.want == 1 && got.SinceIdleWake != 5*m {
				t.Fatalf("SinceIdleWake %v", got.SinceIdleWake)
			}
			if (w.tk.st.IdleSpacing == nil) != c.cleared {
				t.Fatalf("record %+v, cleared want %v", w.tk.st.IdleSpacing, c.cleared)
			}
		})
	}
}

// A failed idle wake is not recorded: it started no turn, so it is not a
// wake that changed nothing, and the next check wakes again rather than
// waiting a growing interval. The send still counts toward max_sends as
// every other attempt does.
func TestIdleSpacingIgnoresFailedWakes(t *testing.T) {
	w := newWorld(t, true, false)
	w.cfg.Loop.Progress.IdleSpacing = &config.IdleSpacing{First: config.Duration{Duration: 10 * time.Minute}, Max: config.Duration{Duration: 2 * time.Hour}}
	p := w.primary(decide.Observation{State: decide.Idle, Turns: &decide.TurnCounts{}})
	p.sendErr = errors.New("uncertain delivery")
	for i := range 3 {
		before := len(p.sent)
		_, _ = Tick(context.Background(), w.cfg, w.opts(t0.Add(time.Duration(i)*5*time.Minute))) // the send's error is returned
		if len(p.sent) != before+1 {
			t.Fatalf("check %d sent nothing", i)
		}
	}
	st, err := state.Load(w.cfg.Loop.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	if st.IdleSpacing != nil {
		t.Fatalf("failed wakes recorded: %+v", st.IdleSpacing)
	}
}

func idleRepeatRecord(t *testing.T, dir string) *state.IdleRepeatRecord {
	t.Helper()
	r, err := state.LoadIdleRepeat(dir)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// A loop with idle spacing off is woken at every check, exactly as before,
// and keeps a record for status of the wakes that followed one which changed
// nothing, with what the rule at its defaults would have done with each. The
// fake counts each wake's request and turn, as BB's log does. Checks run
// every 5 minutes for 50 minutes; a person's message arrives before the
// seventh. The rule would have let the wakes at 0 and 10 minutes through,
// then the one at 30 that follows the message, then the one at 40; the
// other seven wait. state.json gains nothing.
func TestIdleRepeatRecordsUnchangedWakesWhileOff(t *testing.T) {
	w := newWorld(t, true, false)
	turns := &decide.TurnCounts{}
	p := w.primary(decide.Observation{State: decide.Idle, Turns: turns})
	p.onSend = func() { turns.Requests++; turns.Starts++ }
	for i := range 11 {
		if i == 6 {
			turns.Requests++ // a turn looptender did not ask for
			turns.Starts++
		}
		before := len(p.sent)
		res := runTick(t, w, t0.Add(time.Duration(i)*5*time.Minute))
		if res.Action != string(decide.Wake) || len(p.sent) != before+1 {
			t.Fatalf("check %d: not woken: %+v", i, res)
		}
	}
	st, err := state.Load(w.cfg.Loop.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	if st.IdleSpacing != nil || len(st.IdleSpacedDays) != 0 {
		t.Fatalf("spacing record kept while off: %+v %+v", st.IdleSpacing, st.IdleSpacedDays)
	}
	rec := idleRepeatRecord(t, w.cfg.Loop.StateDir)
	want := state.IdleRepeatDay{Day: "2026-11-09", Wakes: 11, Unchanged: 9, WouldWait: 7}
	if len(rec.Days) != 1 || rec.Days[0] != want {
		t.Fatalf("days %+v, want %+v", rec.Days, want)
	}
	if r := rec.Last; r == nil || !r.ReplayWakeAt.Equal(t0.Add(40*time.Minute)) || r.ReplayUnchanged != 1 {
		t.Fatalf("replay %+v", r)
	}
}

// A failed wake and a dry-run check count nothing.
func TestIdleRepeatIgnoresFailedAndDryRunWakes(t *testing.T) {
	w := newWorld(t, true, false)
	p := w.primary(decide.Observation{State: decide.Idle, Turns: &decide.TurnCounts{}})
	p.sendErr = errors.New("uncertain delivery")
	_, _ = Tick(context.Background(), w.cfg, w.opts(t0))
	p.sendErr = nil
	o := w.opts(t0.Add(5 * time.Minute))
	o.DryRun = true
	if _, err := Tick(context.Background(), w.cfg, o); err != nil {
		t.Fatal(err)
	}
	if rec := idleRepeatRecord(t, w.cfg.Loop.StateDir); rec.Last != nil || len(rec.Days) != 0 {
		t.Fatalf("recorded: %+v", rec)
	}
}

// What ends a run of unchanged wakes under the rule ends it here too, and
// with the rule on nothing is counted and the history stays.
func TestIdleRepeatRecordBoundaries(t *testing.T) {
	m := time.Minute
	ended := &decide.TurnCounts{Requests: 1, Starts: 1}
	newTick := func(t *testing.T) (*tick, decide.Observation, control.File) {
		loop := config.Loop{Name: "example-loop", StateDir: t.TempDir()}
		tk := &tick{loop: loop, now: t0}
		obs := decide.Observation{State: decide.Idle, Turns: &decide.TurnCounts{}}
		ctl := control.File{UpdatedAt: t0.Add(-time.Hour)}
		tk.recordIdleWake(decide.Input{IdleSpacing: tk.idleSpacingInput(obs, ctl)}, false)
		tk.now = t0.Add(5 * m)
		obs.Turns = ended
		return tk, obs, ctl
	}
	day := func(t *testing.T, tk *tick) state.IdleRepeatDay {
		rec := idleRepeatRecord(t, tk.loop.StateDir)
		if len(rec.Days) != 1 {
			t.Fatalf("days %+v", rec.Days)
		}
		return rec.Days[0]
	}
	t.Run("nothing changed: counted and would wait", func(t *testing.T) {
		tk, obs, ctl := newTick(t)
		tk.recordIdleWake(decide.Input{IdleSpacing: tk.idleSpacingInput(obs, ctl)}, false)
		if got := day(t, tk); got != (state.IdleRepeatDay{Day: "2026-11-09", Wakes: 2, Unchanged: 1, WouldWait: 1}) {
			t.Fatalf("%+v", got)
		}
	})
	t.Run("a wake that carries a child-error notice is a change", func(t *testing.T) {
		tk, obs, ctl := newTick(t)
		tk.recordIdleWake(decide.Input{IdleSpacing: tk.idleSpacingInput(obs, ctl)}, true)
		if got := day(t, tk); got != (state.IdleRepeatDay{Day: "2026-11-09", Wakes: 2}) {
			t.Fatalf("%+v", got)
		}
	})
	t.Run("a control change is a change", func(t *testing.T) {
		tk, obs, ctl := newTick(t)
		ctl.UpdatedAt = t0.Add(m)
		tk.recordIdleWake(decide.Input{IdleSpacing: tk.idleSpacingInput(obs, ctl)}, false)
		if got := day(t, tk); got != (state.IdleRepeatDay{Day: "2026-11-09", Wakes: 2}) {
			t.Fatalf("%+v", got)
		}
	})
	for name, mut := range map[string]func(*decide.Observation){
		"the session in error ends the run":   func(o *decide.Observation) { o.State = decide.Error },
		"a direct lane in error ends the run": func(o *decide.Observation) { o.ErroredChildren = []string{"thr_example_lane"} },
	} {
		t.Run(name, func(t *testing.T) {
			tk, obs, ctl := newTick(t)
			mut(&obs)
			tk.idleSpacingInput(obs, ctl)
			if rec := idleRepeatRecord(t, tk.loop.StateDir); rec.Last != nil || len(rec.Days) != 1 {
				t.Fatalf("record %+v", rec)
			}
		})
	}
	t.Run("the rule turned on: nothing counted, history kept, input the rule's own", func(t *testing.T) {
		tk, obs, ctl := newTick(t)
		tk.loop.Progress.IdleSpacing = &config.IdleSpacing{First: config.Duration{Duration: 10 * m}, Max: config.Duration{Duration: 2 * time.Hour}}
		in := tk.idleSpacingInput(obs, ctl)
		if in.Unchanged != 0 {
			t.Fatalf("input %+v", in)
		}
		tk.recordIdleWake(decide.Input{IdleSpacing: in}, false)
		if got := day(t, tk); got.Wakes != 1 {
			t.Fatalf("counted while on: %+v", got)
		}
	})
	t.Run("a record that cannot be read: nothing counted, the file left alone", func(t *testing.T) {
		tk, obs, ctl := newTick(t)
		path := filepath.Join(tk.loop.StateDir, state.IdleRepeatFileName)
		if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
		tk.recordIdleWake(decide.Input{IdleSpacing: tk.idleSpacingInput(obs, ctl)}, false)
		if b, _ := os.ReadFile(path); string(b) != "{" {
			t.Fatalf("file rewritten: %s", b)
		}
	})
}

// The record changes no decision: with the rule off, the input Decide gets is
// the zero input whatever the record holds.
func TestIdleRepeatFeedsNoDecision(t *testing.T) {
	tk := &tick{loop: config.Loop{Name: "example-loop", StateDir: t.TempDir()}, now: t0}
	rec := &state.IdleRepeatRecord{Last: &state.IdleRepeat{Facts: "example", ReplayWakeAt: t0.Add(-time.Minute), ReplayUnchanged: 9}}
	if err := state.SaveIdleRepeat(tk.loop.StateDir, rec); err != nil {
		t.Fatal(err)
	}
	if in := tk.idleSpacingInput(decide.Observation{State: decide.Idle}, control.File{}); in != (decide.IdleSpacing{}) {
		t.Fatalf("input %+v", in)
	}
}
