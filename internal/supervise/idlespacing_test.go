package supervise

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

func TestIdleSpacingInputFacts(t *testing.T) {
	m := time.Minute
	before := &decide.TurnCounts{Requests: 3, Starts: 3}
	ended := &decide.TurnCounts{Requests: 4, Starts: 4}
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
		noTurns bool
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
		{"a direct lane entering error: reset", func(_ *testing.T, w *world) { w.obs.ErroredChildren = []string{"thr_example_lane"} }, 0, false, false},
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

func TestIdleSpacingIgnoresFailedWakes(t *testing.T) {
	w := newWorld(t, true, false)
	w.cfg.Loop.Progress.IdleSpacing = &config.IdleSpacing{First: config.Duration{Duration: 10 * time.Minute}, Max: config.Duration{Duration: 2 * time.Hour}}
	p := w.primary(decide.Observation{State: decide.Idle, Turns: &decide.TurnCounts{}})
	p.sendErr = errors.New("uncertain delivery")
	for i := range 3 {
		before := len(p.sent)
		_, _ = Tick(context.Background(), w.cfg, w.opts(t0.Add(time.Duration(i)*5*time.Minute)))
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

func TestIdleRepeatRecordsUnchangedWakesWhileOff(t *testing.T) {
	w := newWorld(t, true, false)
	turns := &decide.TurnCounts{}
	p := w.primary(decide.Observation{State: decide.Idle, Turns: turns})
	p.onSend = func() { turns.Requests++; turns.Starts++ }
	for i := range 11 {
		if i == 6 {
			turns.Requests++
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
	t.Run("the session in error ends the run", func(t *testing.T) {
		tk, obs, ctl := newTick(t)
		obs.State = decide.Error
		tk.idleSpacingInput(obs, ctl)
		if rec := idleRepeatRecord(t, tk.loop.StateDir); rec.Last != nil || len(rec.Days) != 1 {
			t.Fatalf("record %+v", rec)
		}
	})
	t.Run("a direct lane entering error is a change", func(t *testing.T) {
		tk, obs, ctl := newTick(t)
		obs.ErroredChildren = []string{"thr_example_lane"}
		tk.recordIdleWake(decide.Input{IdleSpacing: tk.idleSpacingInput(obs, ctl)}, false)
		if got := day(t, tk); got != (state.IdleRepeatDay{Day: "2026-11-09", Wakes: 2}) {
			t.Fatalf("%+v", got)
		}
	})
	t.Run("the same lane still in error is not a change", func(t *testing.T) {
		loop := config.Loop{Name: "example-loop", StateDir: t.TempDir()}
		tk := &tick{loop: loop, now: t0}
		obs := decide.Observation{State: decide.Idle, Turns: &decide.TurnCounts{}, ErroredChildren: []string{"thr_example_lane"}}
		ctl := control.File{UpdatedAt: t0.Add(-time.Hour)}
		tk.recordIdleWake(decide.Input{IdleSpacing: tk.idleSpacingInput(obs, ctl)}, false)
		tk.now, obs.Turns = t0.Add(5*m), ended
		tk.recordIdleWake(decide.Input{IdleSpacing: tk.idleSpacingInput(obs, ctl)}, false)
		if got := day(t, tk); got != (state.IdleRepeatDay{Day: "2026-11-09", Wakes: 2, Unchanged: 1, WouldWait: 1}) {
			t.Fatalf("%+v", got)
		}
	})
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

type holdWorld struct {
	*world
	fp string
}

func holdAfterWorld(t *testing.T, holdAfter int) *holdWorld {
	w := newWorld(t, true, false)
	w.cfg.Loop.Progress.Repositories = []string{"/example/repo"}
	w.cfg.Loop.Progress.IdleSpacing = &config.IdleSpacing{First: config.Duration{Duration: 10 * time.Minute}, Max: config.Duration{Duration: 2 * time.Hour}, HoldAfter: config.FlagCount(holdAfter)}
	return &holdWorld{world: w, fp: "unchanged"}
}

func (w *holdWorld) opts(now time.Time) Options {
	o := w.world.opts(now)
	o.Fingerprint = func([]string) (string, error) { return w.fp, nil }
	return o
}

func (w *holdWorld) tick(t *testing.T, now time.Time) Result {
	t.Helper()
	res, err := Tick(context.Background(), w.cfg, w.opts(now))
	if err != nil {
		t.Fatalf("tick: %v", err)
	}
	return res
}

type holdStep struct {
	min  int
	want decide.Action
}

func (w *holdWorld) run(t *testing.T, steps []holdStep) {
	t.Helper()
	for _, s := range steps {
		if res := w.tick(t, t0.Add(time.Duration(s.min)*time.Minute)); res.Action != string(s.want) {
			t.Fatalf("minute %d: %+v, want %s", s.min, res, s.want)
		}
	}
}

func (w *holdWorld) countingPrimary() (*fakeAdapter, *decide.TurnCounts) {
	turns := &decide.TurnCounts{}
	p := w.primary(decide.Observation{State: decide.Idle, Turns: turns})
	p.onSend = func() { turns.Requests++; turns.Starts++ }
	return p, turns
}

func TestIdleHoldAfterHoldsInPlaceOfTheNextWake(t *testing.T) {
	w := holdAfterWorld(t, 2)
	p, _ := w.countingPrimary()
	w.run(t, []holdStep{{0, decide.Wake}, {5, decide.None}, {10, decide.Wake}, {15, decide.None}, {25, decide.None}, {30, decide.AwaitUser}, {35, decide.None}, {200, decide.None}})
	if len(p.sent) != 2 {
		t.Fatalf("sent %d", len(p.sent))
	}
	ctl, err := control.Load(w.cfg.Loop.StateDir)
	if err != nil || !ctl.AwaitingUser || ctl.EpisodeHold || ctl.Note != "2"+decide.IdleHoldReason {
		t.Fatalf("control %+v %v", ctl, err)
	}
	if _, err := control.Update(w.cfg.Loop.StateDir, func(f *control.File) { f.AwaitingUser, f.Note = false, "" }); err != nil {
		t.Fatal(err)
	}
	if ctl, _ = control.Load(w.cfg.Loop.StateDir); !ctl.UpdatedAt.After(t0) {
		t.Fatalf("control save time %v", ctl.UpdatedAt)
	}
	if res := w.tick(t, t0.Add(205*time.Minute)); res.Action != string(decide.Wake) || len(p.sent) != 3 {
		t.Fatalf("after resume: %+v", res)
	}
	st, err := state.Load(w.cfg.Loop.StateDir)
	if err != nil || st.IdleSpacing == nil || st.IdleSpacing.Unchanged != 0 {
		t.Fatalf("count after resume: %+v %v", st.IdleSpacing, err)
	}
}

func TestIdleHoldAfterNeverHoldsOnAnIncompleteComparison(t *testing.T) {
	for name, mut := range map[string]func(t *testing.T, w *holdWorld, p *fakeAdapter){
		"no repositories tracked":            func(_ *testing.T, w *holdWorld, _ *fakeAdapter) { w.cfg.Loop.Progress.Repositories = nil },
		"an adapter that cannot count turns": func(_ *testing.T, _ *holdWorld, p *fakeAdapter) { p.obs.Turns = nil; p.onSend = nil },
		"a goal record that cannot be read": func(t *testing.T, w *holdWorld, _ *fakeAdapter) {
			if err := os.WriteFile(filepath.Join(w.cfg.Loop.StateDir, "goal.json"), []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"hold_after off": func(_ *testing.T, w *holdWorld, _ *fakeAdapter) { w.cfg.Loop.Progress.IdleSpacing.HoldAfter = 0 },
	} {
		t.Run(name, func(t *testing.T) {
			w := holdAfterWorld(t, 2)
			p, _ := w.countingPrimary()
			mut(t, w, p)
			w.run(t, []holdStep{{0, decide.Wake}, {5, decide.None}, {10, decide.Wake}, {25, decide.None}, {30, decide.Wake}, {65, decide.None}, {70, decide.Wake}})
			if ctl, err := control.Load(w.cfg.Loop.StateDir); err != nil || ctl.AwaitingUser {
				t.Fatalf("held: %+v %v", ctl, err)
			}
		})
	}
}

func TestIdleHoldAfterNeverHoldsASessionThatCommits(t *testing.T) {
	w := holdAfterWorld(t, 1)
	p, _ := w.countingPrimary()
	for i := range 8 {
		w.fp = "commit-" + strconv.Itoa(i)
		if res := w.tick(t, t0.Add(time.Duration(i)*5*time.Minute)); res.Action != string(decide.Wake) {
			t.Fatalf("check %d: %+v", i, res)
		}
	}
	if ctl, err := control.Load(w.cfg.Loop.StateDir); err != nil || ctl.AwaitingUser || len(p.sent) != 8 {
		t.Fatalf("held or not woken: %+v sent %d %v", ctl, len(p.sent), err)
	}
}

func TestIdleHoldAfterCountsFromWhenTheKeyIsSet(t *testing.T) {
	w := holdAfterWorld(t, 0)
	p, _ := w.countingPrimary()
	w.run(t, []holdStep{{0, decide.Wake}, {10, decide.Wake}, {30, decide.Wake}, {70, decide.Wake}, {150, decide.Wake}})
	if st, err := state.Load(w.cfg.Loop.StateDir); err != nil || st.IdleSpacing == nil || st.IdleSpacing.Unchanged != 4 {
		t.Fatalf("before the key: %+v %v", st.IdleSpacing, err)
	}
	w.cfg.Loop.Progress.IdleSpacing.HoldAfter = 2
	w.run(t, []holdStep{{155, decide.Wake}, {160, decide.None}, {165, decide.Wake}, {180, decide.None}, {185, decide.AwaitUser}})
	if ctl, err := control.Load(w.cfg.Loop.StateDir); err != nil || ctl.Note != "2"+decide.IdleHoldReason || len(p.sent) != 7 {
		t.Fatalf("hold: %+v sent %d %v", ctl, len(p.sent), err)
	}
	plain := holdAfterWorld(t, 0)
	a, _ := plain.tickFacts(t)
	plain.cfg.Loop.Progress.IdleSpacing.HoldAfter = 3
	b, _ := plain.tickFacts(t)
	plain.cfg.Loop.Progress.IdleSpacing = nil
	c, _ := plain.tickFacts(t)
	if a == b || a != c {
		t.Fatalf("digests: no key %s, key %s, no spacing %s", a, b, c)
	}
}

func (w *holdWorld) tickFacts(t *testing.T) (now, after string) {
	t.Helper()
	tk := &tick{loop: w.cfg.Loop, now: t0}
	return tk.idleFacts(decide.Observation{State: decide.Idle, Turns: &decide.TurnCounts{}}, control.File{})
}

func TestIdleHoldAfterDryRunHoldsNothing(t *testing.T) {
	w := holdAfterWorld(t, 1)
	w.countingPrimary()
	w.tick(t, t0)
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

func TestIdleSpacingErroredLanesAreAWatchedFact(t *testing.T) {
	m := time.Minute
	a, b := "thr_example_lane_a", "thr_example_lane_b"
	cases := []struct {
		name      string
		at, after []string
		want      int
	}{
		{"the same lane still in error: unchanged", []string{a}, []string{a}, 1},
		{"the same two still in error: unchanged", []string{a, b}, []string{a, b}, 1},
		{"no lane in error at either: unchanged", nil, nil, 1},
		{"a lane entering error: reset", nil, []string{a}, 0},
		{"another lane entering error: reset", []string{a}, []string{a, b}, 0},
		{"a lane leaving error: reset", []string{a, b}, []string{a}, 0},
		{"the last lane leaving error: reset", []string{a}, nil, 0},
		{"one lane recovered as another failed: reset", []string{a}, []string{b}, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			loop := config.Loop{Name: "example-loop", StateDir: t.TempDir()}
			loop.Progress.Repositories = []string{"/example/repo"}
			loop.Progress.IdleSpacing = &config.IdleSpacing{First: config.Duration{Duration: 10 * m}, Max: config.Duration{Duration: 2 * time.Hour}, HoldAfter: 1}
			tk := &tick{loop: loop, now: t0}
			ctl := control.File{UpdatedAt: t0.Add(-time.Hour)}
			obs := decide.Observation{State: decide.Idle, Turns: &decide.TurnCounts{Requests: 3, Starts: 3}, ErroredChildren: c.at}
			tk.recordIdleWake(decide.Input{IdleSpacing: tk.idleSpacingInput(obs, ctl)}, false)
			if tk.st.IdleSpacing == nil {
				t.Fatal("no record after the wake")
			}
			tk.now, obs.Turns, obs.ErroredChildren = t0.Add(5*m), &decide.TurnCounts{Requests: 4, Starts: 4}, c.after
			got := tk.idleSpacingInput(obs, ctl)
			if got.Unchanged != c.want || tk.st.IdleSpacing == nil {
				t.Fatalf("Unchanged %d, want %d; record %+v", got.Unchanged, c.want, tk.st.IdleSpacing)
			}
			if wantHold := map[bool]int{true: 0, false: 1}[len(c.after) > 0]; got.HoldAfter != wantHold {
				t.Fatalf("HoldAfter %d, want %d", got.HoldAfter, wantHold)
			}
		})
	}
}

func TestIdleSpacingSpacesWakesWhileAnAnnouncedLaneStaysInError(t *testing.T) {
	w := holdAfterWorld(t, 0)
	p, turns := w.countingPrimary()
	a, b := "thr_example_lane_a", "thr_example_lane_b"
	p.obs.ErroredChildren = []string{a}
	steps := []struct {
		min     int
		errored []string
		message bool
		want    decide.Action
		notice  bool
	}{
		{0, []string{a}, false, decide.Wake, true},
		{5, []string{a}, false, decide.None, false},
		{10, []string{a}, false, decide.Wake, false},
		{15, []string{a}, false, decide.None, false},
		{25, []string{a}, false, decide.None, false},
		{30, []string{a}, false, decide.Wake, false},
		{35, []string{a}, false, decide.None, false},
		{40, []string{a, b}, false, decide.Wake, true},
		{45, []string{a, b}, false, decide.None, false},
		{47, []string{a}, false, decide.Wake, false},
		{52, []string{a}, false, decide.None, false},
		{60, []string{a}, true, decide.Wake, false},
		{65, []string{a}, false, decide.None, false},
	}
	for _, s := range steps {
		p.obs.ErroredChildren = s.errored
		if s.message {
			turns.Requests++
			turns.Starts++
		}
		before := len(p.sent)
		res := w.tick(t, t0.Add(time.Duration(s.min)*time.Minute))
		if res.Action != string(s.want) || res.ChildErrorNote != s.notice {
			t.Fatalf("minute %d: %+v, want %s notice %v", s.min, res, s.want, s.notice)
		}
		if sent := len(p.sent) - before; sent != map[bool]int{true: 1, false: 0}[s.want == decide.Wake] {
			t.Fatalf("minute %d: sent %d", s.min, sent)
		}
	}
	if len(p.sent) != 6 {
		t.Fatalf("sent %d, want 6 (13 checks)", len(p.sent))
	}
}

func TestIdleHoldAfterNeverHoldsWhileALaneIsInError(t *testing.T) {
	w := holdAfterWorld(t, 2)
	p, _ := w.countingPrimary()
	p.obs.ErroredChildren = []string{"thr_example_lane"}
	w.run(t, []holdStep{{0, decide.Wake}, {5, decide.None}, {10, decide.Wake}, {25, decide.None}, {30, decide.Wake}, {65, decide.None}, {70, decide.Wake}})
	if ctl, err := control.Load(w.cfg.Loop.StateDir); err != nil || ctl.AwaitingUser {
		t.Fatalf("held: %+v %v", ctl, err)
	}
}

type exampleTurns struct {
	id   string
	read bool
}

func (r *exampleTurns) LastTurn() (string, bool) { return r.id, r.read }

func TestIdleSpacingInputFactsFromTheRunnersLastTurn(t *testing.T) {
	m := time.Minute
	cases := []struct {
		name      string
		afterWake exampleTurns
		later     exampleTurns
		want      int
		verified  bool
	}{
		{"the wake's own turn ended and nothing changed: unchanged, on a complete comparison", exampleTurns{"turn_b", true}, exampleTurns{"turn_b", true}, 1, true},
		{"another turn ran after the wake's: reset", exampleTurns{"turn_b", true}, exampleTurns{"turn_c", true}, 0, true},
		{"the wake's turn could not be read: reset", exampleTurns{"turn_b", false}, exampleTurns{"turn_b", true}, 0, true},
		{"the wake left no record: reset", exampleTurns{"", true}, exampleTurns{"", true}, 0, true},
		{"the record cannot be read at the later check: reset and incomplete", exampleTurns{"turn_b", true}, exampleTurns{"turn_b", false}, 0, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			loop := config.Loop{Name: "example-loop", StateDir: t.TempDir()}
			loop.Progress.Repositories = []string{"/example/repo"}
			loop.Progress.IdleSpacing = &config.IdleSpacing{First: config.Duration{Duration: 10 * m}, Max: config.Duration{Duration: 50 * m}, HoldAfter: 6}
			turns := &exampleTurns{"turn_a", true}
			tk := &tick{loop: loop, now: t0, idleTurns: turns}
			ctl := control.File{UpdatedAt: t0.Add(-time.Hour)}
			obs := decide.Observation{State: decide.Idle}
			in := decide.Input{IdleSpacing: tk.idleSpacingInput(obs, ctl)}
			if !in.IdleSpacing.Verified {
				t.Fatal("a runner's last turn is a complete comparison")
			}
			*turns = c.afterWake
			tk.recordIdleWake(in, false)
			tk.now = t0.Add(5 * m)
			*turns = c.later
			got := tk.idleSpacingInput(obs, ctl)
			if got.Unchanged != c.want || got.Verified != c.verified {
				t.Fatalf("Unchanged %d Verified %v, want %d %v", got.Unchanged, got.Verified, c.want, c.verified)
			}
		})
	}
}

func TestIdleSpacingFactsWithoutATurnFactAreIncomplete(t *testing.T) {
	loop := config.Loop{Name: "example-loop", StateDir: t.TempDir()}
	loop.Progress.Repositories = []string{"/example/repo"}
	loop.Progress.IdleSpacing = &config.IdleSpacing{First: config.Duration{Duration: 10 * time.Minute}, Max: config.Duration{Duration: 50 * time.Minute}}
	tk := &tick{loop: loop, now: t0}
	if in := tk.idleSpacingInput(decide.Observation{State: decide.Idle}, control.File{}); in.Verified {
		t.Fatal("no turn counts and no runner record must stay incomplete")
	}
}

func TestIdleWakesThatChangeNothingTurnEarlyChecksOff(t *testing.T) {
	spacing := &config.IdleSpacing{First: config.Duration{Duration: time.Minute}, Max: config.Duration{Duration: time.Hour}}
	for name, tc := range map[string]struct {
		spacing  *config.IdleSpacing
		counts   bool
		unusable bool
	}{
		"spacing off":                          {nil, true, false},
		"spacing on":                           {spacing, true, false},
		"an adapter that cannot count turns":   {nil, false, false},
		"the record of idle wakes is unusable": {nil, true, true},
	} {
		t.Run(name, func(t *testing.T) {
			loop := config.Loop{Name: "example-loop", StateDir: t.TempDir()}
			loop.Progress.IdleSpacing = tc.spacing
			if tc.unusable {
				if err := os.WriteFile(filepath.Join(loop.StateDir, state.IdleRepeatFileName), []byte("{"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			tk := &tick{loop: loop, now: t0}
			obs, ctl := decide.Observation{State: decide.Idle}, control.File{UpdatedAt: t0.Add(-time.Hour)}
			turns := int64(0)
			wake := func() bool {
				if tc.counts {
					obs.Turns = &decide.TurnCounts{Requests: turns, Starts: turns}
				}
				tk.recordIdleWake(decide.Input{IdleSpacing: tk.idleSpacingInput(obs, ctl)}, false)
				turns++
				tk.now = tk.now.Add(time.Minute)
				return state.EarlyChecksOff(loop.StateDir)
			}
			for i := 1; i <= state.MaxUnchangedEarlyChecks; i++ {
				if wake() {
					t.Fatalf("off at wake %d", i)
				}
			}
			if !wake() {
				t.Fatal("still on after five wakes that changed nothing")
			}
			ctl.UpdatedAt = tk.now
			if wake() {
				t.Fatal("a change did not turn early checks on again")
			}
		})
	}
}

func TestLongTurnsKeepEarlyChecksWithoutARepository(t *testing.T) {
	for _, tc := range []struct {
		turn time.Duration
		off  bool
	}{{3 * time.Minute, false}, {time.Minute, true}} {
		t.Run(tc.turn.String(), func(t *testing.T) {
			w := newWorld(t, true, false)
			p := w.primary(decide.Observation{State: decide.Idle})
			for i := range state.MaxUnchangedEarlyChecks + 1 {
				at := t0.Add(time.Duration(i) * 10 * time.Minute)
				if i > 0 {
					p.turnEnded = at.Add(tc.turn - 10*time.Minute)
				}
				if r, err := Tick(context.Background(), w.cfg, w.opts(at)); err != nil || r.Action != "wake" {
					t.Fatalf("check %d: %+v %v", i, r, err)
				}
			}
			if off := state.EarlyChecksOff(w.cfg.Loop.StateDir); off != tc.off {
				t.Fatalf("early checks off = %v after five turns of %s", off, tc.turn)
			}
		})
	}
}
