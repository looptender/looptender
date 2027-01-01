package supervise

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter/bb"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

func childrenOf(f *fakeThreads, parent string, n, archived int) []string {
	if f.children == nil {
		f.children = map[string][]bb.ListedChild{}
	}
	ids := []string{}
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("thr_child_%02d", i)
		f.children[parent] = append(f.children[parent], bb.ListedChild{ID: id, Archived: i < archived})
		ids = append(ids, id)
	}
	return ids
}

func childMove(t *testing.T, dir string) state.ChildMove {
	t.Helper()
	st, _ := state.Load(dir)
	if st.ChildMove == nil {
		t.Fatal("no child move recorded")
	}
	return *st.ChildMove
}

func TestChildrenFollowANewThreadHandoff(t *testing.T) {
	w, p, f := newThreadWorld(t)
	childrenOf(f, "thr_primary", 15, 1)
	obs := limited
	obs.HealthyChildren = []string{"thr_child_01", "thr_child_02"}
	obs.ErroredChildren = []string{"thr_child_03", "thr_child_04", "thr_child_05"}
	p.obs = obs
	res := mustThreadTick(t, w, f, t0)
	if res.Target != "claude-other" || res.ChildrenMoved != 14 || res.ChildrenPending != 0 {
		t.Fatalf("%+v", res)
	}
	m := childMove(t, w.dir)
	if !m.Done || m.Moved != 14 || m.Skipped != 1 || m.Failed != 0 || len(m.Remaining) != 0 || m.From != "thr_primary" || m.To != "thr_created_1" {
		t.Fatalf("%+v", m)
	}
	if len(f.moves) != 14 || len(f.children["thr_primary"]) != 1 || len(f.children["thr_created_1"]) != 14 || f.childLists != 3 {
		t.Fatalf("moves=%d left=%d new=%d listings=%d", len(f.moves), len(f.children["thr_primary"]), len(f.children["thr_created_1"]), f.childLists)
	}
	prompt := f.spawned[0].Prompt
	if !strings.Contains(prompt, "Child threads: once keepgoing records this handoff, it moves the direct child threads") || !strings.Contains(prompt, "5 direct child thread(s), 3 of them in error") || !strings.Contains(prompt, "stays in error until that limit resets") {
		t.Fatalf("first prompt: %q", prompt)
	}
	w.adapters["claude-other"] = &fakeAdapter{obs: decide.Observation{State: decide.Idle}}
	mustThreadTick(t, w, f, t0.Add(time.Minute))
	if len(f.moves) != 14 || f.childLists != 3 {
		t.Fatalf("moved again: %d %d", len(f.moves), f.childLists)
	}
}

func TestChildMoveIsBounded(t *testing.T) {
	w, _, f := newThreadWorld(t)
	childrenOf(f, "thr_primary", 60, 0)
	mustThreadTick(t, w, f, t0)
	m := childMove(t, w.dir)
	if m.Moved != state.MaxMovedChildren || m.Skipped != 10 || !m.Done || len(f.children["thr_primary"]) != 10 {
		t.Fatalf("%+v left=%d", m, len(f.children["thr_primary"]))
	}
}

func TestChildMovePrioritizesErroredAndActiveOverIdle(t *testing.T) {
	w, _, f := newThreadWorld(t)
	f.children = map[string][]bb.ListedChild{"thr_primary": {}}
	for i := 0; i < 56; i++ {
		f.children["thr_primary"] = append(f.children["thr_primary"], bb.ListedChild{ID: fmt.Sprintf("thr_a_%02d", i), Status: "idle"})
	}
	f.children["thr_primary"] = append(f.children["thr_primary"],
		bb.ListedChild{ID: "thr_z_start", Status: "starting"},
		bb.ListedChild{ID: "thr_z_run", Status: "running"},
		bb.ListedChild{ID: "thr_z_act", Status: "active"},
		bb.ListedChild{ID: "thr_y_err", Status: "error"},
	)
	res := mustThreadTick(t, w, f, t0)
	m := childMove(t, w.dir)
	if m.Moved != state.MaxMovedChildren || m.Skipped != 10 || !m.Done {
		t.Fatalf("%+v", m)
	}
	if len(f.moves) != state.MaxMovedChildren || f.moves[0] != "thr_y_err" {
		t.Fatalf("first move=%v len=%d", f.moves[:min(5, len(f.moves))], len(f.moves))
	}
	moved := map[string]bool{}
	for _, id := range m.MovedIDs {
		moved[id] = true
	}
	for _, want := range []string{"thr_y_err", "thr_z_act", "thr_z_run", "thr_z_start"} {
		if !moved[want] {
			t.Fatalf("priority child %s was left behind", want)
		}
	}
	for _, warn := range res.Warnings {
		if strings.Contains(warn, "beyond the") {
			t.Fatalf("unexpected warning when only idle children skipped: %v", res.Warnings)
		}
	}
}

func TestChildMoveWarnsWhenErroredOrActiveSkippedBeyondCap(t *testing.T) {
	w, _, f := newThreadWorld(t)
	f.children = map[string][]bb.ListedChild{"thr_primary": {}}
	for i := 0; i < 51; i++ {
		f.children["thr_primary"] = append(f.children["thr_primary"], bb.ListedChild{ID: fmt.Sprintf("thr_err_%02d", i), Status: "error"})
	}
	f.children["thr_primary"] = append(f.children["thr_primary"], bb.ListedChild{ID: "thr_act_01", Status: "active"})
	res := mustThreadTick(t, w, f, t0)
	m := childMove(t, w.dir)
	if m.Moved != state.MaxMovedChildren || m.Skipped != 2 || !m.Done {
		t.Fatalf("%+v", m)
	}
	joined := strings.Join(res.Warnings, "\n")
	if !strings.Contains(joined, "2 child thread(s) left on the predecessor beyond the 50-child cap include 1 in error, 1 active and 0 with something queued") {
		t.Fatalf("warnings=%q", joined)
	}
	if strings.Contains(joined, "thr_err_") || strings.Contains(joined, "thr_act_") {
		t.Fatalf("warning exposed child ID: %q", joined)
	}
}

func TestChildMoveIsConfirmedAndRetriedBoundedly(t *testing.T) {
	w, _, f := newThreadWorld(t)
	childrenOf(f, "thr_primary", 4, 0)
	f.ignoredMoves = map[string]bool{"thr_child_01": true}
	f.failMoves = map[string]bool{"thr_child_02": true}
	mustThreadTick(t, w, f, t0)
	m := childMove(t, w.dir)
	if m.Moved != 2 || m.Done || strings.Join(m.Remaining, ",") != "thr_child_01,thr_child_02" || m.Attempts["thr_child_01"] != 1 {
		t.Fatalf("%+v", m)
	}
	w.adapters["claude-other"] = &fakeAdapter{obs: decide.Observation{State: decide.Idle}}
	for i := 1; i <= 4; i++ {
		mustThreadTick(t, w, f, t0.Add(time.Duration(i)*time.Minute))
	}
	m = childMove(t, w.dir)
	if m.Moved != 2 || m.Failed != 2 || !m.Done || len(m.Remaining) != 0 || len(f.moves) != 2+2*state.MaxChildMoveAttempts {
		t.Fatalf("%+v moves=%d", m, len(f.moves))
	}
}

func TestStopWinsOverChildMoves(t *testing.T) {
	for _, hold := range []string{"stop", "pause", "awaiting user"} {
		t.Run(hold, func(t *testing.T) {
			w, _, f := newThreadWorld(t)
			childrenOf(f, "thr_primary", 5, 0)
			f.onMove = func(child string) {
				if child == "thr_child_01" {
					control.Update(w.dir, func(c *control.File) {
						c.Stop, c.Paused, c.AwaitingUser = hold == "stop", hold == "pause", hold == "awaiting user"
					})
				}
			}
			mustThreadTick(t, w, f, t0)
			m := childMove(t, w.dir)
			if m.Moved != 2 || len(m.Remaining) != 3 || m.Done {
				t.Fatalf("%+v", m)
			}
			w.adapters["claude-other"] = &fakeAdapter{obs: decide.Observation{State: decide.Idle}}
			mustThreadTick(t, w, f, t0.Add(time.Minute))
			if len(f.moves) != 2 {
				t.Fatalf("held check moved children: %v", f.moves)
			}
			control.Update(w.dir, func(c *control.File) { c.Stop, c.Paused, c.AwaitingUser = false, false, false })
			mustThreadTick(t, w, f, t0.Add(2*time.Minute))
			m = childMove(t, w.dir)
			if !m.Done || m.Moved != 5 || len(f.moves) != 5 || len(f.children["thr_primary"]) != 0 {
				t.Fatalf("%+v moves=%v", m, f.moves)
			}
		})
	}
}

func TestChildMoveAfterACrash(t *testing.T) {
	w, _, f := newThreadWorld(t)
	childrenOf(f, "thr_primary", 5, 0)
	f.onMove = func(child string) {
		if child == "thr_child_02" {
			panic("simulated process exit while moving children")
		}
	}
	crashes(t, w, func() { threadTick(t, w, f, t0, nil) })
	f.onMove = nil
	w.adapters["claude-other"] = &fakeAdapter{obs: decide.Observation{State: decide.Idle}}
	res := mustThreadTick(t, w, f, t0.Add(time.Minute))
	m := childMove(t, w.dir)
	if res.Target != "claude-other" || !m.Done || m.Moved != 5 || len(f.children["thr_primary"]) != 0 || len(f.children["thr_created_1"]) != 5 {
		t.Fatalf("%+v %+v left=%v", res, m, f.children["thr_primary"])
	}
	if len(f.moves) != 5 {
		t.Fatalf("%v", f.moves)
	}
}

func TestChildMoveWaitsForAListing(t *testing.T) {
	w, _, f := newThreadWorld(t)
	childrenOf(f, "thr_primary", 3, 0)
	f.childListErr = fmt.Errorf("bb thread list: failed")
	res := mustThreadTick(t, w, f, t0)
	if m := childMove(t, w.dir); m.Listed || m.Done || len(f.moves) != 0 || !strings.Contains(strings.Join(res.Warnings, "\n"), "could not list them") {
		t.Fatalf("%+v %v", m, res.Warnings)
	}
	f.childListErr = nil
	w.adapters["claude-other"] = &fakeAdapter{obs: decide.Observation{State: decide.Idle}}
	mustThreadTick(t, w, f, t0.Add(time.Minute))
	if m := childMove(t, w.dir); !m.Done || m.Moved != 3 {
		t.Fatalf("%+v", m)
	}
}

func TestChildMoveOptOutAndDryRun(t *testing.T) {
	w, _, f := newThreadWorld(t)
	childrenOf(f, "thr_primary", 3, 0)
	no := false
	for i := range w.cfg.FallbackSet.Candidates {
		if c := &w.cfg.FallbackSet.Candidates[i]; c.ID == "claude-other" {
			c.BB.MoveChildren = &no
		}
	}
	mustThreadTick(t, w, f, t0)
	if st, _ := state.Load(w.dir); st.ChildMove != nil || f.childLists != 0 || len(f.moves) != 0 || strings.Contains(f.spawned[0].Prompt, "Child threads:") {
		t.Fatalf("opted out: %+v lists=%d", st.ChildMove, f.childLists)
	}
	d, _, g := newThreadWorld(t)
	childrenOf(g, "thr_primary", 3, 0)
	opts := d.opts(t0)
	opts.DryRun = true
	opts.Threads = func(string) ThreadCreator { return g }
	if _, err := Tick(t.Context(), d.cfg, opts); err != nil || g.childLists != 0 || len(g.moves) != 0 {
		t.Fatalf("dry run: %v lists=%d", err, g.childLists)
	}
}

func TestChildrenFollowSwitchBack(t *testing.T) {
	w, p, f := newThreadWorld(t)
	childrenOf(f, "thr_primary", 2, 0)
	w.cfg.Loop.SwitchBack = config.SwitchBack{Enabled: true, MinAfter: config.Duration{Duration: time.Hour}, RetryEvery: config.Duration{Duration: 30 * time.Minute}}
	w.cfg.Loop.Probe = config.Probe{Kind: "command", Command: []string{"x"}}
	obs := limited
	obs.ResetsAt = t0.Add(2 * time.Hour)
	p.obs = obs
	mustThreadTick(t, w, f, t0)
	f.children["thr_created_1"] = append(f.children["thr_created_1"], bb.ListedChild{ID: "thr_child_new"})
	w.adapters["claude-other"] = &fakeAdapter{obs: decide.Observation{State: decide.Idle}}
	w.probeOK["primary"] = true
	p.obs = decide.Observation{State: decide.Idle}
	res := mustThreadTick(t, w, f, t0.Add(2*time.Hour+time.Minute))
	m := childMove(t, w.dir)
	if res.Action != "switch_back" || m.From != "thr_created_1" || m.To != "thr_primary" || m.Moved != 3 || len(f.children["thr_primary"]) != 3 || len(f.children["thr_created_1"]) != 0 {
		t.Fatalf("%+v %+v", res, m)
	}
}

func TestUnrelatedChildMoveRecordIsDropped(t *testing.T) {
	w, p, f := newThreadWorld(t)
	childrenOf(f, "thr_primary", 3, 0)
	p.obs = decide.Observation{State: decide.Idle}
	state.Save(w.dir, state.File{ChildMove: &state.ChildMove{From: "thr_primary", To: "thr_somewhere_else", Candidate: "claude-other", At: t0, Listed: true, Remaining: []string{"thr_child_00", "thr_child_01", "thr_child_02"}}})
	res := mustThreadTick(t, w, f, t0)
	st, _ := state.Load(w.dir)
	if len(f.moves) != 0 || f.childLists != 0 || st.ChildMove != nil || !strings.Contains(strings.Join(res.Warnings, "\n"), "no longer matches") {
		t.Fatalf("moves=%v lists=%d record=%+v %v", f.moves, f.childLists, st.ChildMove, res.Warnings)
	}
}

func TestPendingChildMoveStopsWhenTheTargetChanges(t *testing.T) {
	w, p, f := newThreadWorld(t)
	childrenOf(f, "thr_primary", 3, 0)
	f.childListErr = fmt.Errorf("bb thread list: failed")
	mustThreadTick(t, w, f, t0)
	if m := childMove(t, w.dir); m.Listed || m.Done {
		t.Fatalf("%+v", m)
	}
	st, _ := state.Load(w.dir)
	st.ActiveTarget = state.Primary
	state.Save(w.dir, st)
	f.childListErr = nil
	p.obs = decide.Observation{State: decide.Idle}
	mustThreadTick(t, w, f, t0.Add(time.Minute))
	if st, _ := state.Load(w.dir); len(f.moves) != 0 || st.ChildMove != nil {
		t.Fatalf("moves=%v record=%+v", f.moves, st.ChildMove)
	}
}

func TestManyArchivedChildrenDoNotBlockTheMove(t *testing.T) {
	w, _, f := newThreadWorld(t)
	childrenOf(f, "thr_primary", 253, 250)
	mustThreadTick(t, w, f, t0)
	if m := childMove(t, w.dir); !m.Done || m.Moved != 3 || m.Skipped != 250 {
		t.Fatalf("%+v", m)
	}
}

func TestChildArchivedMidMoveIsSkipped(t *testing.T) {
	w, _, f := newThreadWorld(t)
	childrenOf(f, "thr_primary", 3, 0)
	f.failMoves = map[string]bool{"thr_child_02": true}
	f.onMove = func(child string) {
		if child == "thr_child_01" {
			for i, c := range f.children["thr_primary"] {
				if c.ID == "thr_child_02" {
					f.children["thr_primary"][i].Archived = true
				}
			}
		}
	}
	mustThreadTick(t, w, f, t0)
	if m := childMove(t, w.dir); !m.Done || m.Moved != 2 || m.Skipped != 1 || m.Failed != 0 {
		t.Fatalf("%+v", m)
	}
}

func TestTransferChildMoveContinuedOnlyWhileBound(t *testing.T) {
	for _, tc := range []struct {
		name    string
		binding string
		pending bool
		runs    bool
	}{
		{"bound to the destination", "thr_primary", false, true},
		{"bound elsewhere", "thr_other", false, false},
		{"another transfer pending", "thr_primary", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, p, f := newThreadWorld(t)
			p.obs = decide.Observation{State: decide.Idle}
			childrenOf(f, "thr_old_source", 2, 0)
			control.Update(w.dir, func(c *control.File) {
				c.BBTarget = tc.binding
				if tc.pending {
					c.PendingTransfer = &control.PendingBBTransfer{Version: 1, ID: "move_" + strings.Repeat("c", 32), From: "thr_primary", To: "thr_next",
						Before: strings.Repeat("1", 64), After: strings.Repeat("2", 64)}
				}
			})
			state.Save(w.dir, state.File{ChildMove: &state.ChildMove{From: "thr_old_source", To: "thr_primary", Transfer: "move_" + strings.Repeat("d", 32), At: t0}})
			mustThreadTick(t, w, f, t0)
			st, _ := state.Load(w.dir)
			if tc.runs != (len(f.moves) == 2) || (!tc.runs && st.ChildMove != nil) || (tc.runs && (st.ChildMove == nil || !st.ChildMove.Done)) {
				t.Fatalf("moves=%v record=%+v", f.moves, st.ChildMove)
			}
		})
	}
}

func TestChildMoveTakesWorkingLanesThenTheMostRecentlyActive(t *testing.T) {
	at := func(m int) time.Time { return t0.Add(time.Duration(m) * time.Minute) }
	sel := SelectChildrenForMove([]bb.ListedChild{
		{ID: "thr_a_old", Status: "idle", ActiveAt: at(1)},
		{ID: "thr_b_new", Status: "idle", ActiveAt: at(9)},
		{ID: "thr_c_unknown", Status: "idle"},
		{ID: "thr_d_queued", Status: "idle", Queued: true, ActiveAt: at(2)},
		{ID: "thr_e_background", Status: "idle", Busy: true, ActiveAt: at(3)},
		{ID: "thr_f_active", Status: "active", ActiveAt: at(5)},
		{ID: "thr_g_error", Status: "error", Queued: true},
	}, "", 6)
	if got := strings.Join(sel.Move, " "); got != "thr_g_error thr_f_active thr_e_background thr_d_queued thr_b_new thr_a_old" || sel.WorkingLeft() != 0 || sel.SkippedBeyond != 1 {
		t.Fatalf("%s %+v", got, sel)
	}
}

func TestAHandoffSaysHowManyWorkingLanesStayed(t *testing.T) {
	w, _, f := newThreadWorld(t)
	f.children = map[string][]bb.ListedChild{}
	for i := range state.MaxMovedChildren + 3 {
		f.children["thr_primary"] = append(f.children["thr_primary"], bb.ListedChild{ID: fmt.Sprintf("thr_lane_%02d", i), Status: "active"})
	}
	res := mustThreadTick(t, w, f, t0)
	if m := childMove(t, w.dir); m.WorkingLeft != 3 || m.Skipped != 3 {
		t.Fatalf("%+v", m)
	}
	said := false
	for _, r := range w.reports {
		said = said || strings.Contains(r.Text, "3 working lane(s) stayed with the earlier conversation") && r.Data["workingLanesLeft"] == 3
	}
	if !said {
		t.Fatalf("%+v %+v", w.reports, res)
	}
}
