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

func holdAfterWorld(t *testing.T, holdAfter int) *world {
	w := newWorld(t, true, false)
	w.cfg.Loop.Progress.IdleSpacing = &config.IdleSpacing{First: config.Duration{Duration: 10 * time.Minute}, Max: config.Duration{Duration: 2 * time.Hour}, HoldAfter: config.FlagCount(holdAfter)}
	return w
}

// idle_spacing.hold_after: 2. The fake counts each wake's request and turn,
// as BB's log does. Wakes go at 0 and 10 minutes; both change nothing, so at
// 30 minutes, when the third would be sent, the loop is held for a person
// instead, with the reason. Nothing more is sent while it is held. A resume
// is a control change: the next check wakes and the count starts over.
func TestIdleHoldAfterHoldsInPlaceOfTheNextWake(t *testing.T) {
	w := holdAfterWorld(t, 2)
	turns := &decide.TurnCounts{}
	p := w.primary(decide.Observation{State: decide.Idle, Turns: turns})
	p.onSend = func() { turns.Requests++; turns.Starts++ }
	steps := []struct {
		min  int
		want decide.Action
	}{{0, decide.Wake}, {5, decide.None}, {10, decide.Wake}, {15, decide.None}, {25, decide.None}, {30, decide.AwaitUser}, {35, decide.None}, {200, decide.None}}
	for _, s := range steps {
		if res := runTick(t, w, t0.Add(time.Duration(s.min)*time.Minute)); res.Action != string(s.want) {
			t.Fatalf("minute %d: %+v, want %s", s.min, res, s.want)
		}
	}
	if len(p.sent) != 2 {
		t.Fatalf("sent %d", len(p.sent))
	}
	ctl, err := control.Load(w.cfg.Loop.StateDir)
	if err != nil || !ctl.AwaitingUser || ctl.EpisodeHold || ctl.Note != "2"+decide.IdleHoldReason {
		t.Fatalf("control %+v %v", ctl, err)
	}
	// What resume does to the control record, without the command.
	if _, err := control.Update(w.cfg.Loop.StateDir, func(f *control.File) { f.AwaitingUser, f.Note = false, "" }); err != nil {
		t.Fatal(err)
	}
	at := t0.Add(205 * time.Minute)
	ctl, _ = control.Load(w.cfg.Loop.StateDir)
	if !ctl.UpdatedAt.After(t0) {
		t.Fatalf("control save time %v", ctl.UpdatedAt)
	}
	if res := runTick(t, w, at); res.Action != string(decide.Wake) || len(p.sent) != 3 {
		t.Fatalf("after resume: %+v", res)
	}
	st, err := state.Load(w.cfg.Loop.StateDir)
	if err != nil || st.IdleSpacing == nil || st.IdleSpacing.Unchanged != 0 {
		t.Fatalf("count after resume: %+v %v", st.IdleSpacing, err)
	}
}

// A comparison with a fact missing never holds: the loop is spaced exactly as
// without the key and woken when the wait has passed.
func TestIdleHoldAfterNeverHoldsOnAnIncompleteComparison(t *testing.T) {
	for name, mut := range map[string]func(t *testing.T, w *world, p *fakeAdapter){
		"an adapter that cannot count turns": func(_ *testing.T, _ *world, p *fakeAdapter) { p.obs.Turns = nil; p.onSend = nil },
		"a goal record that cannot be read": func(t *testing.T, w *world, _ *fakeAdapter) {
			if err := os.WriteFile(filepath.Join(w.cfg.Loop.StateDir, "goal.json"), []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"hold_after off": func(_ *testing.T, w *world, _ *fakeAdapter) { w.cfg.Loop.Progress.IdleSpacing.HoldAfter = 0 },
	} {
		t.Run(name, func(t *testing.T) {
			w := holdAfterWorld(t, 2)
			turns := &decide.TurnCounts{}
			p := w.primary(decide.Observation{State: decide.Idle, Turns: turns})
			p.onSend = func() { turns.Requests++; turns.Starts++ }
			mut(t, w, p)
			for _, s := range []struct {
				min  int
				want decide.Action
			}{{0, decide.Wake}, {5, decide.None}, {10, decide.Wake}, {25, decide.None}, {30, decide.Wake}, {65, decide.None}, {70, decide.Wake}} {
				if res := runTick(t, w, t0.Add(time.Duration(s.min)*time.Minute)); res.Action != string(s.want) {
					t.Fatalf("minute %d: %+v, want %s", s.min, res, s.want)
				}
			}
			if ctl, err := control.Load(w.cfg.Loop.StateDir); err != nil || ctl.AwaitingUser {
				t.Fatalf("held: %+v %v", ctl, err)
			}
		})
	}
}

// A dry-run check says it would hold and holds nothing.
func TestIdleHoldAfterDryRunHoldsNothing(t *testing.T) {
	w := holdAfterWorld(t, 1)
	turns := &decide.TurnCounts{}
	p := w.primary(decide.Observation{State: decide.Idle, Turns: turns})
	p.onSend = func() { turns.Requests++; turns.Starts++ }
	runTick(t, w, t0)
	o := w.opts(t0.Add(10 * time.Minute))
	o.DryRun = true
	res, err := Tick(context.Background(), w.cfg, o)
	if err != nil || res.Action != string(decide.AwaitUser) {
		t.Fatalf("dry run: %+v %v", res, err)
	}
	if ctl, err := control.Load(w.cfg.Loop.StateDir); err != nil || ctl.AwaitingUser {
		t.Fatalf("held by a dry run: %+v %v", ctl, err)
	}
}
