package supervise

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/state"
)

type rosterAdapter struct {
	*fakeAdapter
	roster map[string]string
	reads  int
}

func (r *rosterAdapter) children() *decide.DirectChildren {
	c := &decide.DirectChildren{Complete: true, States: map[string]decide.ChildState{}}
	for id, s := range r.roster {
		c.States[id] = decide.ChildState{Execution: s}
	}
	return c
}

func (r *rosterAdapter) Observe(ctx context.Context) (decide.Observation, error) {
	obs, err := r.fakeAdapter.Observe(ctx)
	obs.DirectChildren = r.children()
	for id, s := range r.roster {
		if s == "active" {
			obs.ActiveChildren++
			obs.ActiveChildIDs = append(obs.ActiveChildIDs, id)
		}
	}
	return obs, err
}

func (r *rosterAdapter) AssignmentChildren(context.Context) *decide.DirectChildren {
	r.reads++
	return r.children()
}

func progressLaneWorld(t *testing.T, lanes bool) (*world, *rosterAdapter) {
	w := newWorld(t, true, false)
	w.cfg.Loop.Progress.Lanes = lanes
	r := &rosterAdapter{fakeAdapter: &fakeAdapter{name: "primary", obs: decide.Observation{State: decide.Idle}}, roster: map[string]string{}}
	return w, r
}

func progressLaneTick(t *testing.T, w *world, r *rosterAdapter, now time.Time) Result {
	t.Helper()
	opts := progressOptions(w, now, "same")
	opts.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return r, nil }
	res, err := Tick(context.Background(), w.cfg, opts)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestLaneProgressKeepsACoordinatorWithWorkingLanesGoing(t *testing.T) {
	w, r := progressLaneWorld(t, true)
	r.roster["thr_lane1"] = "active"
	progressLaneTick(t, w, r, t0)
	r.roster["thr_lane1"] = "idle"
	progressLaneTick(t, w, r, t0.Add(50*time.Minute))
	if res := progressLaneTick(t, w, r, t0.Add(70*time.Minute)); res.Action == "await_user" {
		t.Fatalf("a finished lane did not count: %+v", res)
	}
	p, _ := state.LoadProgress(w.dir)
	if !p.ChangedAt.Equal(t0.Add(50 * time.Minute)) {
		t.Fatalf("progress ledger %+v", p)
	}
	lp, _ := state.LoadLaneProgress(w.dir)
	if lp == nil || lp.Counted == nil || lp.Counted.Kind != decide.LaneFinished {
		t.Fatalf("counted evidence %+v", lp)
	}
	reads := r.reads
	res := progressLaneTick(t, w, r, t0.Add(2*time.Hour))
	if res.Action != "await_user" || res.Reason != decide.NoLaneProgressReason {
		t.Fatalf("idle lanes did not hold: %+v", res)
	}
	if r.reads != reads+1 {
		t.Fatalf("roster read %d times before the hold", r.reads-reads)
	}
	control.Update(w.dir, func(f *control.File) { f.AwaitingUser = false })
	if res := progressLaneTick(t, w, r, t0.Add(121*time.Minute)); res.Action != "await_user" {
		t.Fatalf("resume with no new evidence refunded time: %+v", res)
	}
	control.Update(w.dir, func(f *control.File) { f.AwaitingUser = false })
	r.roster["thr_lane2"] = "active"
	if res := progressLaneTick(t, w, r, t0.Add(122*time.Minute)); res.Action == "await_user" {
		t.Fatalf("resume after a new lane held again: %+v", res)
	}
}

func TestLaneProgressStillCatchesASpinningCoordinator(t *testing.T) {
	for _, c := range []struct {
		name   string
		lanes  bool
		roster map[string]string
	}{
		{"no lanes", true, map[string]string{}},
		{"lanes in error", true, map[string]string{"thr_lane1": "error"}},
		{"not opted in", false, map[string]string{"thr_lane1": "active"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, r := progressLaneWorld(t, c.lanes)
			r.roster = map[string]string{"thr_lane1": "active"}
			if !c.lanes || len(c.roster) == 0 {
				r.roster = map[string]string{}
			}
			progressLaneTick(t, w, r, t0)
			r.roster = c.roster
			progressLaneTick(t, w, r, t0.Add(30*time.Minute))
			res := progressLaneTick(t, w, r, t0.Add(time.Hour))
			if res.Action != "await_user" || !strings.HasPrefix(res.Reason, "no Git progress within") {
				t.Fatalf("%+v", res)
			}
			if !c.lanes && (res.Reason == decide.NoLaneProgressReason || r.reads != 0) {
				t.Fatalf("lanes read without the key: %+v reads %d", res, r.reads)
			}
			if _, err := os.Stat(filepath.Join(w.dir, state.LaneProgressName)); c.lanes == os.IsNotExist(err) {
				t.Fatalf("lane progress record presence %v with lanes %t", err, c.lanes)
			}
		})
	}
}

func TestLaneProgressCountsLooptenderLanes(t *testing.T) {
	w, r := progressLaneWorld(t, true)
	progressLaneTick(t, w, r, t0)
	settled := t0.Add(50 * time.Minute)
	f := nativelane.File{Version: nativelane.Version, Enabled: true, MaxActive: 1, MaxPerDay: 1, Lanes: []nativelane.Lane{{ID: "docs-page", Loop: "example", Route: "primary", SpawnedAt: t0.Add(10 * time.Minute), State: nativelane.Settled, SettledAt: &settled, AnnouncedAt: &settled}}}
	b, _ := json.Marshal(f)
	if err := os.MkdirAll(nativelane.Dir(w.dir), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nativelane.Dir(w.dir), "lanes.json"), b, 0600); err != nil {
		t.Fatal(err)
	}
	if res := progressLaneTick(t, w, r, t0.Add(70*time.Minute)); res.Action == "await_user" {
		t.Fatalf("a settled Looptender lane did not count: %+v", res)
	}
	lp, _ := state.LoadLaneProgress(w.dir)
	if lp == nil || lp.Counted == nil || lp.Counted.Kind != decide.NativeLaneFinished || !lp.Counted.At.Equal(settled) {
		t.Fatalf("counted %+v", lp)
	}
}
