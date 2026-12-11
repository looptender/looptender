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
	w.cfg.Loop.Daemon.Interval = config.Duration{Duration: 30 * time.Minute}
	r := &rosterAdapter{fakeAdapter: &fakeAdapter{name: "primary", obs: decide.Observation{State: decide.Idle}}, roster: map[string]string{}}
	return w, r
}

func progressLaneTickFP(t *testing.T, w *world, r *rosterAdapter, now time.Time, fp string) Result {
	t.Helper()
	opts := progressOptions(w, now, fp)
	opts.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return r, nil }
	res, err := Tick(context.Background(), w.cfg, opts)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func progressLaneTick(t *testing.T, w *world, r *rosterAdapter, now time.Time) Result {
	t.Helper()
	return progressLaneTickFP(t, w, r, now, "same")
}

func resumeLoop(w *world) {
	control.Update(w.dir, func(f *control.File) { f.AwaitingUser = false })
}

func TestLaneProgressExtendsAWorkingCoordinatorAWindowAtATime(t *testing.T) {
	w, r := progressLaneWorld(t, true)
	r.roster["thr_lane1"] = "active"
	progressLaneTick(t, w, r, t0)
	r.roster["thr_lane1"] = "idle"
	progressLaneTick(t, w, r, t0.Add(30*time.Minute))
	if res := progressLaneTick(t, w, r, t0.Add(time.Hour)); res.Action == "await_user" {
		t.Fatalf("a finished lane did not count: %+v", res)
	}
	p, _ := state.LoadProgress(w.dir)
	if !p.ChangedAt.Equal(t0.Add(30 * time.Minute)) {
		t.Fatalf("progress ledger %+v", p)
	}
	lp, _ := state.LoadLaneProgress(w.dir)
	if lp == nil || lp.Counted == nil || lp.Counted.Kind != decide.LaneFinished || lp.Extensions != 1 {
		t.Fatalf("counted evidence %+v", lp)
	}
}

func TestLaneProgressAbuseEndsInAHold(t *testing.T) {
	for name, step := range map[string]func(i int, roster map[string]string){
		"flapping lane": func(i int, r map[string]string) { r["thr_lane1"] = []string{"active", "idle"}[i%2] },
		"poke and reply": func(i int, r map[string]string) {
			r["thr_lane1"] = "idle"
			if i%2 == 1 {
				r["thr_lane1"] = "active"
			}
		},
		"self-waking lane": func(i int, r map[string]string) {
			r["thr_lane1"], r["thr_lane2"] = []string{"idle", "active"}[i%2], "error"
		},
		"throwaway spawns": func(i int, r map[string]string) {
			for k := range r {
				r[k] = "idle"
			}
			r["thr_spawn"+strings.Repeat("x", i)] = "active"
		},
	} {
		t.Run(name, func(t *testing.T) {
			w, r := progressLaneWorld(t, true)
			for i := 0; i < 48; i++ {
				step(i, r.roster)
				now := t0.Add(time.Duration(i) * 30 * time.Minute)
				res := progressLaneTick(t, w, r, now)
				if res.Action != "await_user" {
					continue
				}
				if res.Reason != decide.LaneExtensionsSpentReason {
					t.Fatalf("held for another reason at %v: %+v", now, res)
				}
				if limit := t0.Add(time.Duration(decide.DefaultLaneExtensions+1)*time.Hour + 30*time.Minute); now.After(limit) {
					t.Fatalf("held at %v, after %v", now, limit)
				}
				resumeLoop(w)
				step(i+1, r.roster)
				if res := progressLaneTick(t, w, r, now.Add(time.Minute)); res.Action != "await_user" {
					t.Fatalf("resume with extensions spent did not hold: %+v", res)
				}
				resumeLoop(w)
				if res := progressLaneTickFP(t, w, r, now.Add(2*time.Minute), "moved"); res.Action == "await_user" {
					t.Fatalf("a Git change did not clear it: %+v", res)
				}
				return
			}
			t.Fatal("never held")
		})
	}
}

func TestLaneProgressResumeAfterAHold(t *testing.T) {
	w, r := progressLaneWorld(t, true)
	r.roster["thr_lane1"] = "active"
	progressLaneTick(t, w, r, t0)
	progressLaneTick(t, w, r, t0.Add(30*time.Minute))
	reads := r.reads
	res := progressLaneTick(t, w, r, t0.Add(time.Hour))
	if res.Action != "await_user" || res.Reason != decide.NoLaneProgressReason || r.reads != reads+1 {
		t.Fatalf("a lane only working did not hold: %+v reads %d", res, r.reads-reads)
	}
	resumeLoop(w)
	if res := progressLaneTick(t, w, r, t0.Add(48*time.Hour)); res.Action != "await_user" {
		t.Fatalf("resume with nothing new refunded time: %+v", res)
	}
	resumeLoop(w)
	r.roster["thr_lane1"] = "idle"
	if res := progressLaneTick(t, w, r, t0.Add(96*time.Hour)); res.Action == "await_user" {
		t.Fatalf("resume after a lane finished during the hold held again: %+v", res)
	}
}

func TestLaneProgressSpinningCoordinatorIsHeld(t *testing.T) {
	for _, c := range []struct {
		name   string
		lanes  bool
		before map[string]string
		after  map[string]string
	}{
		{"no lanes", true, map[string]string{}, map[string]string{}},
		{"lane goes into error", true, map[string]string{"thr_lane1": "active"}, map[string]string{"thr_lane1": "error"}},
		{"new idle lane", true, map[string]string{}, map[string]string{"thr_lane1": "idle"}},
		{"not opted in", false, map[string]string{"thr_lane1": "active"}, map[string]string{"thr_lane1": "idle"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, r := progressLaneWorld(t, c.lanes)
			r.roster = c.before
			progressLaneTick(t, w, r, t0)
			r.roster = c.after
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

func TestLaneProgressBaselineAfterATargetChange(t *testing.T) {
	for _, kind := range []string{"handoff in place", "re-parented lanes"} {
		t.Run(kind, func(t *testing.T) {
			w, r := progressLaneWorld(t, true)
			progressLaneTick(t, w, r, t0)
			progressLaneTick(t, w, r, t0.Add(30*time.Minute))
			switch kind {
			case "handoff in place":
				w.cfg.Loop.Agent.BB = &config.BB{Thread: "thr_successor"}
				r.roster = map[string]string{"thr_lane1": "active", "thr_lane2": "active"}
			case "re-parented lanes":
				lp, _ := state.LoadLaneProgress(w.dir)
				lp.Identity = "another-coordinator"
				b, _ := json.Marshal(lp)
				os.WriteFile(filepath.Join(w.dir, state.LaneProgressName), b, 0600)
				r.roster = map[string]string{"thr_lane1": "active"}
			}
			if res := progressLaneTick(t, w, r, t0.Add(time.Hour)); res.Action != "await_user" {
				t.Fatalf("lanes carried over counted as started: %+v", res)
			}
		})
	}
}

func TestLaneProgressOffThenOnGrantsNothing(t *testing.T) {
	w, r := progressLaneWorld(t, true)
	progressLaneTick(t, w, r, t0)
	w.cfg.Loop.Progress.Lanes = false
	for i := 1; i <= 6; i++ {
		r.roster["thr_week"+strings.Repeat("x", i)] = "active"
		progressLaneTickFP(t, w, r, t0.Add(time.Duration(i)*24*time.Hour), "day"+strings.Repeat("x", i))
	}
	w.cfg.Loop.Progress.Lanes = true
	last := t0.Add(6 * 24 * time.Hour)
	progressLaneTickFP(t, w, r, last.Add(30*time.Minute), "day"+strings.Repeat("x", 6))
	if res := progressLaneTickFP(t, w, r, last.Add(time.Hour), "day"+strings.Repeat("x", 6)); res.Action != "await_user" {
		t.Fatalf("lanes from the week it was off counted: %+v", res)
	}
}

func TestLaneProgressCountsLooptenderLanesAtTheirRealEnd(t *testing.T) {
	for name, c := range map[string]struct {
		settled time.Time
		held    bool
	}{
		"finished shortly before resume":       {t0.Add(47*time.Hour + 30*time.Minute), false},
		"finished long before resume, too old": {t0.Add(5 * time.Hour), true},
	} {
		t.Run(name, func(t *testing.T) {
			w, r := progressLaneWorld(t, true)
			progressLaneTick(t, w, r, t0)
			progressLaneTick(t, w, r, t0.Add(30*time.Minute))
			if res := progressLaneTick(t, w, r, t0.Add(time.Hour)); res.Action != "await_user" {
				t.Fatalf("%+v", res)
			}
			settled := c.settled
			f := nativelane.File{Version: nativelane.Version, Enabled: true, MaxActive: 1, MaxPerDay: 1, Lanes: []nativelane.Lane{{ID: "docs-page", Loop: "example", Route: "primary", SpawnedAt: t0.Add(10 * time.Minute), State: nativelane.Settled, SettledAt: &settled, AnnouncedAt: &settled}}}
			b, _ := json.Marshal(f)
			if err := os.MkdirAll(nativelane.Dir(w.dir), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(nativelane.Dir(w.dir), "lanes.json"), b, 0600); err != nil {
				t.Fatal(err)
			}
			resumeLoop(w)
			res := progressLaneTick(t, w, r, t0.Add(48*time.Hour))
			if (res.Action == "await_user") != c.held {
				t.Fatalf("held %t: %+v", c.held, res)
			}
			if c.held {
				return
			}
			lp, _ := state.LoadLaneProgress(w.dir)
			if lp == nil || lp.Counted == nil || lp.Counted.Kind != decide.NativeLaneFinished || !lp.Counted.At.Equal(settled) {
				t.Fatalf("counted %+v", lp)
			}
		})
	}
}

func TestLaneProgressYieldsBeforeTheRecheck(t *testing.T) {
	w, r := progressLaneWorld(t, true)
	progressLaneTick(t, w, r, t0)
	progressLaneTick(t, w, r, t0.Add(30*time.Minute))
	w.cfg.Loop.Yield = &config.Yield{BusyCommand: []string{"x"}}
	opts := progressOptions(w, t0.Add(time.Hour), "same")
	opts.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return r, nil }
	opts.Busy = func(context.Context, config.Yield) (bool, error) { return true, nil }
	reads := r.reads
	res, err := Tick(context.Background(), w.cfg, opts)
	if err != nil || !res.Yielded || res.Action == "await_user" || r.reads != reads {
		t.Fatalf("%+v %v reads %d", res, err, r.reads-reads)
	}
}

func TestLaneExtensionLeavesStallTimingOnGit(t *testing.T) {
	w, r := progressLaneWorld(t, true)
	r.roster["thr_lane1"] = "active"
	progressLaneTick(t, w, r, t0)
	r.roster["thr_lane1"] = "idle"
	progressLaneTick(t, w, r, t0.Add(30*time.Minute))
	res := progressLaneTick(t, w, r, t0.Add(time.Hour))
	if res.Action == "await_user" || res.UnchangedFor != "1h0m0s" {
		t.Fatalf("extension moved the Git-only time: %+v", res)
	}
	st, _ := state.Load(w.dir)
	if !st.LastProgressAt.Equal(t0) {
		t.Fatalf("last progress %v", st.LastProgressAt)
	}
}

func TestLaneExtensionsRenewOnlyOnGitMovementInTheListedRepositories(t *testing.T) {
	w, r := progressLaneWorld(t, true)
	tick := func(now time.Time, fp string, repos ...string) Result {
		t.Helper()
		opts := progressOptions(w, now, fp)
		w.cfg.Loop.Progress.Repositories = repos
		opts.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return r, nil }
		res, err := Tick(context.Background(), w.cfg, opts)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	var now time.Time
	for i := 0; ; i++ {
		if i > 48 {
			t.Fatal("never held")
		}
		r.roster["thr_lane1"] = []string{"active", "idle"}[i%2]
		now = t0.Add(time.Duration(i) * 30 * time.Minute)
		if res := tick(now, "same", "/example/repo"); res.Action == "await_user" {
			if res.Reason != decide.LaneExtensionsSpentReason {
				t.Fatalf("%+v", res)
			}
			break
		}
	}
	resumeLoop(w)
	now = now.Add(time.Minute)
	if res := tick(now, "other-list", "/example/repo", "/example/other"); res.Action != "await_user" || res.Reason != decide.LaneExtensionsSpentReason {
		t.Fatalf("a repository-list edit renewed the extensions: %+v", res)
	}
	resumeLoop(w)
	now = now.Add(time.Minute)
	r.roster["thr_lane1"] = "active"
	if res := tick(now, "other-list-moved", "/example/repo", "/example/other"); res.Action == "await_user" {
		t.Fatalf("Git movement in the new list did not clear: %+v", res)
	}
	lp, _ := state.LoadLaneProgress(w.dir)
	if state.LaneExtensionsUsed(lp) != 0 {
		t.Fatalf("Git movement in the new list did not renew the extensions: %+v", lp)
	}
	r.roster["thr_lane1"] = "idle"
	tick(now.Add(30*time.Minute), "other-list-moved", "/example/repo", "/example/other")
	if res := tick(now.Add(time.Hour), "other-list-moved", "/example/repo", "/example/other"); res.Action == "await_user" {
		t.Fatalf("renewed extensions were not available: %+v", res)
	}
	lp, _ = state.LoadLaneProgress(w.dir)
	if state.LaneExtensionsUsed(lp) != 1 {
		t.Fatalf("lane activity after renewal: %+v", lp)
	}
}
