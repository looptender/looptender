package supervise

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

func laneModelHash(id string) string { return decide.ChildHashes([]string{id})[0] }

// Which lanes a check reads: those with no entry first, then those whose
// model was not reported and were read long enough ago, never more than the
// limit, never a lane already on record with a model.
func TestLaneModelsDue(t *testing.T) {
	now := t0
	entry := func(model string, age time.Duration) state.LaneModel {
		return state.LaneModel{Model: model, ReadAt: now.Add(-age)}
	}
	for _, c := range []struct {
		name   string
		direct []string
		rec    map[string]state.LaneModel
		limit  int
		want   []string
	}{
		{"no lanes", nil, nil, 4, nil},
		{"new lanes, in key order", []string{"b", "a", "c"}, nil, 4, []string{"a", "b", "c"}},
		{"at most the limit", []string{"e", "d", "c", "b", "a"}, nil, 4, []string{"a", "b", "c", "d"}},
		{"a lane on record with a model is not read again", []string{"a", "b"}, map[string]state.LaneModel{"a": entry("example-model-large", 100*time.Hour)}, 4, []string{"b"}},
		{"not reported and read recently: left", []string{"a"}, map[string]state.LaneModel{"a": entry("", 59*time.Minute)}, 4, nil},
		{"not reported and read an hour ago: read again", []string{"a"}, map[string]state.LaneModel{"a": entry("", time.Hour)}, 4, []string{"a"}},
		{"new lanes come before retries", []string{"a", "b", "c"}, map[string]state.LaneModel{"a": entry("", 2*time.Hour)}, 2, []string{"b", "c"}},
		{"a clock set back makes nothing due", []string{"a"}, map[string]state.LaneModel{"a": entry("", -5*time.Hour)}, 4, nil},
		{"a record entry for a lane no longer listed is ignored", []string{"a"}, map[string]state.LaneModel{"a": entry("example-model-large", 0), "z": entry("", 9*time.Hour)}, 4, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			direct := map[string]string{}
			for _, k := range c.direct {
				direct[k] = "thr_" + k
			}
			if got := laneModelsDue(direct, c.rec, now, c.limit); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got %v, want %v", got, c.want)
			}
		})
	}
}

func laneModelWorld(t *testing.T, lanes int) (*world, *fakeAdapter, []string) {
	t.Helper()
	w := newWorld(t, true, false)
	w.cfg.Loop.Agent.BB.Children = &config.BBChildren{RecordModels: true}
	dc := &decide.DirectChildren{Complete: true, States: map[string]decide.ChildState{}}
	p := w.primary(decide.Observation{State: decide.Idle, DirectChildren: dc})
	p.laneModels = map[string]adapter.LaneModel{}
	var ids []string
	for i := range lanes {
		id := fmt.Sprintf("thr_example_lane_%02d", i)
		ids = append(ids, id)
		dc.States[id] = decide.ChildState{Execution: "idle"}
		p.laneModels[id] = adapter.LaneModel{Provider: "example-provider", Model: "example-model-large", Effort: "medium"}
	}
	return w, p, ids
}

func readLaneModelRecord(t *testing.T, w *world) *state.LaneModels {
	t.Helper()
	f, err := state.LoadLaneModels(w.cfg.Loop.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// Six direct lanes: four are read at the first check and two at the second;
// after that no lane is read again within the hour. One reports no model and
// one cannot be read: both are on record as not reported, so both are
// counted, and each is read again an hour after its read, not at every
// check. A lane that leaves the listing leaves the record. The decisions are
// those of a loop with no record at all.
func TestLaneModelsAreRecordedAFewLanesACheck(t *testing.T) {
	w, p, ids := laneModelWorld(t, 6)
	p.laneModels[ids[1]] = adapter.LaneModel{Provider: "example-provider"} // an older BB: no model
	delete(p.laneModels, ids[2])                                           // cannot be read
	plain := newWorld(t, true, false)
	plain.primary(decide.Observation{State: decide.Idle})

	for i := range 4 {
		at := t0.Add(time.Duration(i) * 5 * time.Minute)
		got, want := runTick(t, w, at), runTick(t, plain, at)
		if got.Action != want.Action || got.Reason != want.Reason {
			t.Fatalf("check %d: %s (%s), without lanes %s (%s)", i, got.Action, got.Reason, want.Action, want.Reason)
		}
		if i == 0 && len(p.laneReads) != laneModelReads {
			t.Fatalf("first check read %d lanes", len(p.laneReads))
		}
	}
	// Each lane was read exactly once in those four checks: the one that
	// cannot be read is not asked again at every check.
	if len(p.laneReads) != 6 {
		t.Fatalf("reads %v", p.laneReads)
	}
	f := readLaneModelRecord(t, w)
	if f == nil || len(f.Lanes) != 6 {
		t.Fatalf("record %+v", f)
	}
	by := map[string]state.LaneModel{}
	for _, l := range f.Lanes {
		by[l.Key] = l
	}
	if l := by[laneModelHash(ids[0])]; l.Provider != "example-provider" || l.Model != "example-model-large" || l.Effort != "medium" {
		t.Fatalf("lane 0: %+v", l)
	}
	if l := by[laneModelHash(ids[1])]; l.Reported() || l.Provider != "example-provider" {
		t.Fatalf("lane 1 (no model reported): %+v", l)
	}
	if l := by[laneModelHash(ids[2])]; l.Reported() || l.Effort != "" || l.Provider != "example-provider" || !l.ReadAt.Equal(t0) {
		t.Fatalf("lane 2 (could not be read): on record as not reported, with its read time: %+v", l)
	}
	// Within the hour nothing more is read.
	runTick(t, w, t0.Add(30*time.Minute))
	if len(p.laneReads) != 6 {
		t.Fatalf("read again: %v", p.laneReads[6:])
	}
	// An hour after their reads, the two lanes with no model are read once
	// more; the one that can now be read gets its model.
	p.laneModels[ids[2]] = adapter.LaneModel{Provider: "example-provider", Model: "example-model-small", Effort: "low"}
	runTick(t, w, t0.Add(70*time.Minute))
	again := append([]string(nil), p.laneReads[6:]...)
	sort.Strings(again)
	if want := []string{ids[1], ids[2]}; !reflect.DeepEqual(again, want) {
		t.Fatalf("retry read %v, want %v", again, want)
	}
	f = readLaneModelRecord(t, w)
	for _, l := range f.Lanes {
		if l.Key == laneModelHash(ids[2]) && (l.Model != "example-model-small" || l.Effort != "low") {
			t.Fatalf("lane 2 after its retry: %+v", l)
		}
	}
	// A lane that is no longer a direct lane leaves the record.
	delete(p.obs.DirectChildren.States, ids[5])
	runTick(t, w, t0.Add(75*time.Minute))
	if f := readLaneModelRecord(t, w); len(f.Lanes) != 5 {
		t.Fatalf("after a lane left: %d lanes", len(f.Lanes))
	}
}

// Four lanes that can never be read do not take every read of every check:
// each is asked once, recorded as not reported, and a fifth lane is read at
// the next check.
func TestLaneModelsUnreadableLanesDoNotStarveTheRest(t *testing.T) {
	w, p, ids := laneModelWorld(t, 5)
	keys := map[string]string{}
	var order []string
	for _, id := range ids {
		keys[laneModelHash(id)] = id
		order = append(order, laneModelHash(id))
	}
	sort.Strings(order)
	for _, k := range order[:4] { // the four read first, in key order
		delete(p.laneModels, keys[k])
	}
	runTick(t, w, t0)
	runTick(t, w, t0.Add(5*time.Minute))
	runTick(t, w, t0.Add(10*time.Minute))
	f := readLaneModelRecord(t, w)
	reported := 0
	for _, l := range f.Lanes {
		if l.Reported() {
			reported++
		}
	}
	if len(p.laneReads) != 5 || len(f.Lanes) != 5 || reported != 1 {
		t.Fatalf("reads %d, lanes %d, reported %d", len(p.laneReads), len(f.Lanes), reported)
	}
}

// laneModelTick is a check at the point where it reads lane models, with
// its own clock and a hard limit that leaves spare time beyond what the
// reports still to come have reserved.
func laneModelTick(t *testing.T, w *world, p *fakeAdapter, clock *time.Time, spare time.Duration) *tick {
	t.Helper()
	return &tick{ctx: context.Background(), cfg: w.cfg, loop: w.cfg.Loop, now: t0, res: &Result{},
		opts: Options{Clock: func() time.Time { return *clock }}, deadline: clock.Add(minReportTime + spare)}
}

// With less time left than a read is worth, no lane is read and nothing is
// recorded: the lanes wait for a later check.
func TestLaneModelsReadNothingWithTooLittleTimeLeft(t *testing.T) {
	for _, spare := range []time.Duration{-time.Hour, 0, minContextTime - time.Millisecond} {
		w, p, _ := laneModelWorld(t, 3)
		clock := t0
		tk := laneModelTick(t, w, p, &clock, spare)
		tk.readLaneModels(p, state.Primary, p.obs)
		if f := readLaneModelRecord(t, w); len(p.laneReads) != 0 || f != nil {
			t.Fatalf("spare %v: reads %v, record %+v", spare, p.laneReads, f)
		}
	}
	// With just enough, lanes are read.
	w, p, _ := laneModelWorld(t, 3)
	clock := t0
	tk := laneModelTick(t, w, p, &clock, minContextTime)
	tk.readLaneModels(p, state.Primary, p.obs)
	if f := readLaneModelRecord(t, w); len(p.laneReads) != 3 || f == nil || len(f.Lanes) != 3 {
		t.Fatalf("with enough time: reads %v, record %+v", p.laneReads, f)
	}
}

// A slow BB: the read of a lane blocks until its time runs out. It is given
// only the time the check has left, never more than laneModelTimeout; the
// lane is recorded as not reported; and with the time gone no second lane is
// started.
func TestLaneModelsSlowReadIsBoundedByTheTimeLeft(t *testing.T) {
	w, p, _ := laneModelWorld(t, 4)
	clock := t0
	const spare = 1200 * time.Millisecond
	tk := laneModelTick(t, w, p, &clock, spare)
	var given []time.Duration
	p.onLaneRead = func(ctx context.Context) {
		deadline, ok := ctx.Deadline()
		if !ok {
			t.Error("lane read with no time limit")
			return
		}
		given = append(given, time.Until(deadline))
		started := time.Now()
		<-ctx.Done()
		clock = clock.Add(time.Since(started)) // the check's clock moves with the wait
	}
	started := time.Now()
	tk.readLaneModels(p, state.Primary, p.obs)
	took := time.Since(started)
	if len(p.laneReads) != 1 || len(given) != 1 || given[0] > spare || given[0] > laneModelTimeout || took >= laneModelTimeout {
		t.Fatalf("reads %v, time given %v, took %v", p.laneReads, given, took)
	}
	f := readLaneModelRecord(t, w)
	if f == nil || len(f.Lanes) != 1 || f.Lanes[0].Reported() || !f.Lanes[0].ReadAt.Equal(t0) {
		t.Fatalf("record %+v", f)
	}
	// With plenty of time left a read still gets no more than laneModelTimeout.
	w, p, _ = laneModelWorld(t, 1)
	clock = t0
	tk = laneModelTick(t, w, p, &clock, time.Hour)
	p.onLaneRead = func(ctx context.Context) {
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > laneModelTimeout {
			t.Errorf("lane read given more than %v", laneModelTimeout)
		}
	}
	tk.readLaneModels(p, state.Primary, p.obs)
}

// A whole check whose time is used up before the lane reads still sends,
// saves its state and reads no lane.
func TestLaneModelsNeverHoldUpACheckThatIsOutOfTime(t *testing.T) {
	w, p, _ := laneModelWorld(t, 3)
	clock := time.Now()
	p.onSend = func() { clock = clock.Add(24 * time.Hour) } // the send used the check's time up
	o := w.opts(t0)
	o.Clock = func() time.Time { return clock }
	res, err := Tick(context.Background(), w.cfg, o)
	if err != nil || res.Action != string(decide.Wake) || len(p.sent) != 1 {
		t.Fatalf("check: %+v %v", res, err)
	}
	st, err := state.Load(w.cfg.Loop.StateDir)
	if err != nil || !st.LastSendAttemptAt.Equal(t0) {
		t.Fatalf("state not saved: %+v %v", st.LastSendAttemptAt, err)
	}
	if f := readLaneModelRecord(t, w); len(p.laneReads) != 0 || f != nil {
		t.Fatalf("reads %v, record %+v", p.laneReads, f)
	}
}

// What must leave the record alone and read no lane: a dry run, an
// incomplete or unverified listing, a record that cannot be read, and an
// adapter with no listing at all.
func TestLaneModelsAreNotReadOrWritten(t *testing.T) {
	for name, mut := range map[string]func(w *world, p *fakeAdapter, o *Options){
		"the key off, the default": func(w *world, _ *fakeAdapter, _ *Options) { w.cfg.Loop.Agent.BB.Children = nil },
		"only lane recovery on": func(w *world, _ *fakeAdapter, _ *Options) {
			w.cfg.Loop.Agent.BB.Children = &config.BBChildren{RetryErrored: true}
		},
		"a dry run":             func(_ *world, _ *fakeAdapter, o *Options) { o.DryRun = true },
		"an incomplete listing": func(_ *world, p *fakeAdapter, _ *Options) { p.obs.DirectChildren.Complete = false },
		"an unverified listing": func(_ *world, p *fakeAdapter, _ *Options) { p.obs.ChildrenUnverified = true },
		"no listing":            func(_ *world, p *fakeAdapter, _ *Options) { p.obs.DirectChildren = nil },
		"a record that cannot be read": func(w *world, _ *fakeAdapter, _ *Options) {
			_ = os.WriteFile(filepath.Join(w.cfg.Loop.StateDir, state.LaneModelsName), []byte("{"), 0o600)
		},
	} {
		t.Run(name, func(t *testing.T) {
			w, p, _ := laneModelWorld(t, 3)
			o := w.opts(t0)
			mut(w, p, &o)
			if _, err := Tick(context.Background(), w.cfg, o); err != nil {
				t.Fatal(err)
			}
			b, err := os.ReadFile(filepath.Join(w.cfg.Loop.StateDir, state.LaneModelsName))
			if len(p.laneReads) != 0 || (err == nil && string(b) != "{") {
				t.Fatalf("reads %v, file %q", p.laneReads, b)
			}
		})
	}
}

// An incomplete listing never drops what a complete one recorded.
func TestLaneModelsSurviveAnIncompleteListing(t *testing.T) {
	w, p, _ := laneModelWorld(t, 2)
	runTick(t, w, t0)
	p.obs.DirectChildren = &decide.DirectChildren{Complete: false, States: map[string]decide.ChildState{}}
	runTick(t, w, t0.Add(5*time.Minute))
	if f := readLaneModelRecord(t, w); f == nil || len(f.Lanes) != 2 {
		t.Fatalf("record %+v", f)
	}
}
