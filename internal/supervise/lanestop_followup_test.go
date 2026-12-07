package supervise

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

func notStartedLanes(w *laneStopWorld) {
	w.tree.add(laneRoot, "thr_lane_p", "pending", 1)
	w.tree.queued["thr_lane_p"] = 1
	w.tree.add(laneRoot, "thr_lane_q", "pending", 0)
	w.tree.add(laneRoot, "thr_lane_i", "idle", 2)
	w.tree.queued["thr_lane_i"] = 2
	w.tree.add(laneRoot, "thr_lane_a", "active", 0)
	w.tree.queued[laneRoot] = 5
}

func TestNotStartedLanesAreLeftAloneByDefault(t *testing.T) {
	w := newLaneStopWorld(t)
	notStartedLanes(w)
	w.askStop(t, true, t0)
	res := w.tick(t, t0.Add(time.Minute))
	if len(w.tree.dequeued) != 0 || strings.Join(w.tree.laneStops, ",") != "thr_lane_a" {
		t.Fatalf("dequeued %v, stopped %v", w.tree.dequeued, w.tree.laneStops)
	}
	if l := res.LaneStop; l.NotStarted != 3 || l.QueuedKept != 3 || l.Dequeued != 0 || l.QueuedDeleted != 0 || l.Stopped != 1 {
		t.Fatalf("%+v", l)
	}
	if r := w.stopReports(); len(r) != 1 || !strings.Contains(r[0].Text, "3 not started: 3 queued message(s) kept; BB may run them") || strings.Contains(r[0].Text, "deleted") {
		t.Fatalf("%+v", r)
	}
}

func TestDropQueuedDeletesOnlyTheLanesQueues(t *testing.T) {
	w := newLaneStopWorld(t)
	notStartedLanes(w)
	at := t0.UTC()
	if _, err := control.Update(w.dir, func(f *control.File) { f.Stop, f.StopLanesAt, f.StopLanesDropQueued = true, &at, true }); err != nil {
		t.Fatal(err)
	}
	recorded := 0
	laneStopHook = func(id string) {
		key, _ := state.LaneKey(w.dir)
		l, _ := state.LoadLedger(w.dir)
		for _, p := range l.Pending {
			if p.Action == laneStopAction && p.Target == state.LaneHash(key, id) {
				recorded++
				return
			}
		}
		t.Errorf("%s acted on before it was recorded", id)
	}
	defer func() { laneStopHook = nil }()
	res := w.tick(t, t0.Add(time.Minute))
	if got := strings.Join(w.tree.dequeued, ","); got != "thr_lane_p,thr_lane_q,thr_lane_i" {
		t.Fatalf("dequeued %s", got)
	}
	for _, id := range w.tree.dequeued {
		if id == laneRoot {
			t.Fatal("the supervised thread's own queue was touched")
		}
	}
	if w.tree.queued[laneRoot] != 5 || recorded != 4 {
		t.Fatalf("root queue %d, %d recorded", w.tree.queued[laneRoot], recorded)
	}
	if l := res.LaneStop; l.Dequeued != 2 || l.QueuedDeleted != 3 || l.NotStarted != 1 || l.Stopped != 1 {
		t.Fatalf("%+v", l)
	}
	if r := w.stopReports(); len(r) != 1 || !strings.Contains(r[0].Text, "3 queued message(s) deleted from 2 lane(s), as asked; their text was not kept") {
		t.Fatalf("%+v", r)
	}
}

func TestReportFromInsideTheThreadComesAfterItsStop(t *testing.T) {
	w := newLaneStopWorld(t)
	plantLanes(t, w)
	w.caller = laneRoot
	w.tree.stopFails = fmt.Errorf("bb thread stop: thread_host_offline")
	w.askStop(t, true, t0)
	res := w.tick(t, t0.Add(time.Minute))
	if got := strings.Join(w.tree.order, ","); !strings.HasSuffix(got, ",parent") {
		t.Fatalf("order %s", got)
	}
	r := w.stopReports()
	if res.LaneStop.Parent != "stop_failed" || len(r) != 1 || !strings.Contains(r[0].Text, "the stop of primary failed") {
		t.Fatalf("%+v %+v", res.LaneStop, r)
	}
}

func TestALaterStopOfTheThreadIsReported(t *testing.T) {
	for name, first := range map[string]func(w *laneStopWorld){
		"not observed first": func(w *laneStopWorld) { w.tree.obsErr = fmt.Errorf("exit status 1") },
		"its stop failed":    func(w *laneStopWorld) { w.tree.stopFails = fmt.Errorf("bb thread stop: thread_host_offline") },
	} {
		w := newLaneStopWorld(t)
		plantLanes(t, w)
		first(w)
		w.askStop(t, true, t0)
		w.tick(t, t0.Add(time.Minute))
		if r := w.stopReports(); len(r) != 1 {
			t.Fatalf("%s: %+v", name, r)
		}
		w.tree.obsErr, w.tree.stopFails = nil, nil
		w.tick(t, t0.Add(2*time.Minute))
		r := w.stopReports()
		if len(r) != 2 || r[1].Text != "example-loop: stopped primary" {
			t.Fatalf("%s: %+v", name, r)
		}
		if len(w.tree.laneStops) != 3 {
			t.Fatalf("%s: lanes stopped again: %v", name, w.tree.laneStops)
		}
	}
}

func TestManyLaneStopsDoNotPushABriefOut(t *testing.T) {
	w := &laneStopWorld{world: newWorld(t, true, true), others: true}
	w.cfg.Loop.Report = &config.Report{Events: []string{"all"}}
	w.tree = newLaneTree(w.primary(decide.Observation{State: decide.Active}))
	for i := 0; i < 50; i++ {
		id := fmt.Sprintf("thr_lane_%02d", i)
		w.tree.add(laneRoot, id, "active", 0)
		w.tree.stopErr[id] = &adapter.LaneStopError{Class: "thread_host_offline", Err: fmt.Errorf("x")}
	}
	if _, err := state.Reserve(w.dir, 0, 0, state.SendIntent{At: t0, Action: "handoff", Target: "claude-other"}); err != nil {
		t.Fatal(err)
	}
	w.tree.obsErr = fmt.Errorf("exit status 1")
	for i := 0; i < 2; i++ {
		w.askStop(t, true, t0.Add(time.Duration(i)*10*time.Minute))
		w.tick(t, t0.Add(time.Duration(i)*10*time.Minute+time.Minute))
	}
	l, _ := state.LoadLedger(w.dir)
	if len(l.Pending) == 0 || l.Pending[0].Action != "handoff" {
		t.Fatalf("the brief was pushed out: %d pending, first %+v", len(l.Pending), l.Pending[0])
	}
	w.tree.obsErr = nil
	w.tick(t, t0.Add(30*time.Minute))
	other := w.adapters["claude-other"]
	ctl, _ := control.Load(w.dir)
	if other == nil || other.stopped != 1 || !ctl.AwaitingUser || len(ctl.BriefHold) != 1 {
		t.Fatalf("claude-other %v, hold %v %+v", other, ctl.AwaitingUser, ctl.BriefHold)
	}
}

func TestALaneRestartedByAPersonIsNotStoppedAgain(t *testing.T) {
	w := newLaneStopWorld(t)
	plantLanes(t, w)
	w.tree.obs.State = decide.Idle
	w.tree.listFails["thr_lane_b"] = 1
	w.askStop(t, true, t0)
	if res := w.tick(t, t0.Add(time.Minute)); res.LaneStop.Outcome != "incomplete" || res.LaneStop.IncompleteBecause != "listing" {
		t.Fatalf("%+v", res.LaneStop)
	}
	if got := sorted(w.tree.laneStops); got != "thr_lane_a,thr_lane_c" {
		t.Fatalf("stopped %s", got)
	}
	w.tree.kids[laneRoot][0].Status = "active"
	res := w.tick(t, t0.Add(2*time.Minute))
	if got := sorted(w.tree.laneStops); got != "thr_lane_a,thr_lane_b1,thr_lane_c" {
		t.Fatalf("stopped %s: a restarted lane was stopped again", got)
	}
	if res.LaneStop.Stopped != 3 || res.LaneStop.Outcome != "done" {
		t.Fatalf("%+v", res.LaneStop)
	}
}

func TestNoSessionDirectoryLeavesEveryLaneAlone(t *testing.T) {
	w := newLaneStopWorld(t)
	w.tree.add(laneRoot, "thr_lane_a", "active", 0)
	noStateHome(t)
	w.askStop(t, true, t0)
	opts := w.opts(t0.Add(time.Minute))
	opts.SessionDir = ""
	opts.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return w.tree, nil }
	res, err := Tick(context.Background(), w.cfg, opts)
	if err != nil && !res.Recorded {
		t.Fatal(err)
	}
	if len(w.tree.laneStops) != 0 || res.LaneStop == nil || res.LaneStop.Failed["ownership_unconfirmed"] != 1 {
		t.Fatalf("stopped %v, %+v", w.tree.laneStops, res.LaneStop)
	}
}

func TestCallerLastWithABriefUnsettled(t *testing.T) {
	w := &laneStopWorld{world: newWorld(t, true, true), others: true, caller: laneRoot}
	w.cfg.Loop.Report = &config.Report{Events: []string{"all"}}
	w.tree = newLaneTree(w.primary(decide.Observation{State: decide.Active}))
	plantLanes(t, w)
	if _, err := state.Reserve(w.dir, 0, 0, state.SendIntent{At: t0, Action: "handoff", Target: "claude-other"}); err != nil {
		t.Fatal(err)
	}
	w.askStop(t, true, t0)
	w.tick(t, t0.Add(time.Minute))
	if got := strings.Join(w.tree.order, ","); !strings.HasSuffix(got, ",parent") || strings.Count(got, "thr_lane") != 3 {
		t.Fatalf("order %s", got)
	}
	if other := w.adapters["claude-other"]; other == nil || other.stopped != 1 {
		t.Fatalf("claude-other %v", other)
	}
}

func TestCallersLaneWaitsForTheWalkToFinish(t *testing.T) {
	w := newLaneStopWorld(t)
	plantLanes(t, w)
	w.tree.obs.State = decide.Idle
	w.caller = "thr_lane_a"
	w.tree.listFails["thr_lane_b"] = 1
	w.askStop(t, true, t0)
	w.tick(t, t0.Add(time.Minute))
	for _, id := range w.tree.laneStops {
		if id == "thr_lane_a" {
			t.Fatalf("the caller's lane was stopped by an incomplete pass: %v", w.tree.laneStops)
		}
	}
	w.tick(t, t0.Add(2*time.Minute))
	if got := w.tree.laneStops; got[len(got)-1] != "thr_lane_a" {
		t.Fatalf("stopped %v", got)
	}
}
