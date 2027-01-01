package supervise

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter/bb"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

func laneNoticesOf(t *testing.T, dir string) state.LaneNotices {
	t.Helper()
	rec, err := state.LoadLaneNotices(dir)
	if err != nil {
		t.Fatal(err)
	}
	if rec == nil {
		return state.LaneNotices{}
	}
	return *rec
}

func lanesUnder(f *fakeThreads, parent string) string {
	var ids []string
	for _, c := range f.children[parent] {
		ids = append(ids, c.ID+"="+c.Notices)
	}
	slices.Sort(ids)
	return strings.Join(ids, " ")
}

func createdWorld(t *testing.T, lanes ...bb.ListedChild) (*world, *fakeAdapter, *fakeAdapter, *fakeThreads) {
	t.Helper()
	w, p, f := newThreadWorld(t)
	w.cfg.Loop.SwitchBack = config.SwitchBack{Enabled: true, MinAfter: config.Duration{Duration: time.Hour}, RetryEvery: config.Duration{Duration: 30 * time.Minute}}
	w.cfg.Loop.Probe = config.Probe{Kind: "command", Command: []string{"x"}}
	w.probeOK["primary"] = true
	p.obs = decide.Observation{State: decide.Idle}
	working := 0
	for _, l := range lanes {
		if l.Status == "active" {
			working++
		}
	}
	created := &fakeAdapter{obs: decide.Observation{State: decide.Idle, ActiveChildren: working}}
	w.adapters["claude-other"] = created
	f.children = map[string][]bb.ListedChild{"thr_created_1": lanes, "thr_primary": {{ID: "thr_own_lane", Status: "idle", Notices: "auto"}}}
	if err := state.Save(w.dir, state.File{ActiveTarget: "claude-other", TargetSetBy: state.SetByNewThread, LastHandoffAt: t0.Add(-48 * time.Hour), LastSendAttemptAt: t0.Add(-time.Minute),
		NewThreads: map[string]state.CreatedThread{"claude-other": {Thread: "thr_created_1", Title: "example", CreatedAt: t0.Add(-48 * time.Hour), From: state.Primary, Continues: "thr_primary"}}}); err != nil {
		t.Fatal(err)
	}
	return w, p, created, f
}

func lane(id, status, notices string) bb.ListedChild {
	return bb.ListedChild{ID: id, Status: status, Notices: notices}
}

func TestAReturnMovesLanesFirstAndNamesTheOneThatFinished(t *testing.T) {
	w, p, created, f := createdWorld(t, lane("thr_lane_a", "active", "auto"), lane("thr_lane_b", "active", "auto"), lane("thr_lane_c", "active", "stuck"))
	f.onQuiet = func(id string) {
		if rec := laneNoticesOf(t, w.dir); rec.Lanes[id].Restore != "auto" || rec.Ahead == nil {
			t.Errorf("%s was silenced before that was recorded: %+v", id, rec)
		}
		if id == "thr_lane_a" {
			f.child(id).Status = "idle"
		}
	}
	p.onSend = func() {
		if got := lanesUnder(f, "thr_primary"); got != "thr_lane_a=auto thr_lane_b=auto thr_lane_c=stuck thr_own_lane=auto" {
			t.Errorf("before the brief: %s", got)
		}
		if rec := laneNoticesOf(t, w.dir); len(rec.Lanes) != 0 || rec.Ahead == nil {
			t.Errorf("before the brief: %+v", rec)
		}
	}
	res := mustThreadTick(t, w, f, t0)
	if res.Action != "switch_back" || res.Target != state.Primary || len(p.sent) != 1 || len(created.sent) != 0 {
		t.Fatalf("%+v %v", res, p.sent)
	}
	if !strings.Contains(p.sent[0], "[looptender:lanes-finished count=1]\n@thread:thr_lane_a. They finished or stopped") {
		t.Fatal(p.sent[0])
	}
	if got := strings.Join(f.noticeCalls, ","); got != "off thr_lane_a,off thr_lane_b,auto thr_lane_a,auto thr_lane_b" {
		t.Fatal(got)
	}
	if rec := laneNoticesOf(t, w.dir); rec.Ahead != nil || len(rec.Finished) != 0 || len(rec.Lanes) != 0 || rec.Loud != 0 {
		t.Fatalf("%+v", rec)
	}
	if m := childMove(t, w.dir); !m.Done || m.Moved != 3 || m.To != "thr_primary" {
		t.Fatalf("%+v", m)
	}
}

func TestACrashWhileLanesMoveLeavesNoneSilentOrBehind(t *testing.T) {
	for name, arm := range map[string]func(*fakeThreads){
		"before a lane is changed":      func(f *fakeThreads) { f.onMove = func(string) { panic("simulated exit") } },
		"after a lane is changed":       func(f *fakeThreads) { f.onQuiet = func(string) { panic("simulated exit") } },
		"before a setting is put back":  func(f *fakeThreads) { f.onNotices = func(string) { panic("simulated exit") } },
		"after the second lane changed": func(f *fakeThreads) { f.onQuiet = func(id string) { secondLaneExits(id) } },
	} {
		for hold, set := range map[string]func(*control.File){
			"stopped": func(c *control.File) { c.Stop = true },
			"paused":  func(c *control.File) { c.Paused = true },
			"running": nil,
		} {
			t.Run(name+", then "+hold, func(t *testing.T) {
				w, p, _, f := createdWorld(t, lane("thr_lane_a", "active", "auto"), lane("thr_lane_b", "active", "auto"))
				arm(f)
				crashed := w.sessions
				t.Cleanup(func() { closeCrashedFiles(t, crashed) })
				crashes(t, w, func() { threadTick(t, w, f, t0, nil) })
				w.sessions = t.TempDir()
				f.onMove, f.onQuiet, f.onNotices = nil, nil, nil
				if set != nil {
					control.Update(w.dir, set)
					moved := len(f.moves)
					mustThreadTick(t, w, f, t0.Add(time.Minute))
					if f.child("thr_lane_a").Notices != "auto" || f.child("thr_lane_b").Notices != "auto" || len(laneNoticesOf(t, w.dir).Lanes) != 0 {
						t.Fatalf("still silent: %v", f.children)
					}
					if len(f.moves) != moved || len(p.sent) != 0 {
						t.Fatalf("a held loop moved lanes or sent: %v %v", f.moves, p.sent)
					}
					control.Update(w.dir, func(c *control.File) { c.Stop, c.Paused = false, false })
				}
				w.probeOK["primary"] = false
				res := mustThreadTick(t, w, f, t0.Add(2*time.Minute))
				if res.Target != "claude-other" || len(p.sent) != 0 || lanesUnder(f, "thr_created_1") != "thr_lane_a=auto thr_lane_b=auto" || lanesUnder(f, "thr_primary") != "thr_own_lane=auto" {
					t.Fatalf("%+v %v", res, f.children)
				}
				if rec := laneNoticesOf(t, w.dir); rec.Ahead != nil || len(rec.Lanes) != 0 {
					t.Fatalf("%+v", rec)
				}
			})
		}
	}
}

func secondLaneExits(id string) {
	if id == "thr_lane_b" {
		panic("simulated exit")
	}
}

func TestARefusedBriefBringsTheLanesBack(t *testing.T) {
	w, p, _, f := createdWorld(t, lane("thr_lane_a", "active", "auto"), lane("thr_lane_b", "idle", "auto"))
	p.sendErr = errors.New("bb thread tell: refused")
	res := mustThreadTick(t, w, f, t0)
	if res.Target != "claude-other" || len(p.sent) != 1 {
		t.Fatalf("%+v", res)
	}
	if lanesUnder(f, "thr_created_1") != "thr_lane_a=auto thr_lane_b=auto" || lanesUnder(f, "thr_primary") != "thr_own_lane=auto" {
		t.Fatalf("%v", f.children)
	}
	if rec := laneNoticesOf(t, w.dir); rec.Ahead != nil || len(rec.Lanes) != 0 {
		t.Fatalf("%+v", rec)
	}
}

func TestAHoldWhileLanesMoveSendsNoBrief(t *testing.T) {
	w, p, created, f := createdWorld(t, lane("thr_lane_a", "active", "auto"), lane("thr_lane_b", "active", "auto"))
	f.onQuiet = func(string) { control.Update(w.dir, func(c *control.File) { c.Paused = true }) }
	res := mustThreadTick(t, w, f, t0)
	if res.Action != "none" || res.Reason != returnHeldReason || len(p.sent)+len(created.sent) != 0 || len(f.moves) != 1 {
		t.Fatalf("%+v %v", res, f.moves)
	}
	if f.child("thr_lane_a").Notices != "auto" || f.child("thr_lane_b").Notices != "auto" {
		t.Fatalf("%v", f.children)
	}
	f.onQuiet = nil
	control.Update(w.dir, func(c *control.File) { c.Paused = false })
	w.probeOK["primary"] = false
	mustThreadTick(t, w, f, t0.Add(time.Minute))
	if lanesUnder(f, "thr_created_1") != "thr_lane_a=auto thr_lane_b=auto" {
		t.Fatalf("%v", f.children)
	}
}

func TestLanesStillMoveWhenBBDoesNotTakeTheSetting(t *testing.T) {
	for name, c := range map[string]struct {
		notices string
		err     error
		calls   int
	}{
		"BB refuses it":       {"auto", errors.New("bb thread update: unknown_option"), 2},
		"BB does not show it": {"", nil, 0},
	} {
		w, p, _, f := createdWorld(t, lane("thr_lane_a", "active", c.notices), lane("thr_lane_b", "active", c.notices))
		f.quietErr = c.err
		res := mustThreadTick(t, w, f, t0)
		if res.Target != state.Primary || len(p.sent) != 1 || len(f.children["thr_created_1"]) != 0 || len(f.noticeCalls) != c.calls {
			t.Errorf("%s: %+v %v %v", name, res, f.children, f.noticeCalls)
		}
		if rec := laneNoticesOf(t, w.dir); rec.Loud != 2 || len(rec.Lanes) != 0 {
			t.Errorf("%s: %+v", name, rec)
		}
	}
}

func TestAPersonsSettingIsNotChanged(t *testing.T) {
	for _, setting := range []string{"off", "stuck"} {
		w, _, _, f := createdWorld(t, lane("thr_lane_a", "active", setting))
		mustThreadTick(t, w, f, t0)
		if got := f.child("thr_lane_a").Notices; got != setting || len(f.noticeCalls) != 0 || len(f.children["thr_created_1"]) != 0 || laneNoticesOf(t, w.dir).Loud != 0 {
			t.Errorf("%s: %s %v", setting, got, f.noticeCalls)
		}
	}
}

func TestASilencedLaneIsRestoredUnderAnyHold(t *testing.T) {
	silenced := func(dir string) {
		if err := state.SaveLaneNotices(dir, &state.LaneNotices{Lanes: map[string]state.LaneNotice{"thr_lane_a": {Restore: "auto", From: "thr_created_1", To: "thr_primary", Candidate: "claude-other", At: t0}}}); err != nil {
			t.Fatal(err)
		}
	}
	for name, hold := range map[string]func(*control.File){
		"stopped":   func(c *control.File) { c.Stop = true },
		"paused":    func(c *control.File) { c.Paused = true },
		"awaiting":  func(c *control.File) { c.AwaitingUser = true },
		"completed": func(c *control.File) { c.Completed = true },
		"disabled":  func(c *control.File) { c.Enabled = false },
	} {
		w, _, _, f := createdWorld(t, lane("thr_lane_a", "active", "off"))
		silenced(w.dir)
		control.Update(w.dir, hold)
		mustThreadTick(t, w, f, t0)
		if f.child("thr_lane_a").Notices != "auto" || len(laneNoticesOf(t, w.dir).Lanes) != 0 || len(f.moves) != 0 {
			t.Errorf("%s: %v %v", name, f.children, f.moves)
		}
	}
	w, _, _, f := createdWorld(t, lane("thr_lane_a", "active", "stuck"))
	silenced(w.dir)
	control.Update(w.dir, func(c *control.File) { c.Paused = true })
	mustThreadTick(t, w, f, t0)
	if f.child("thr_lane_a").Notices != "stuck" || len(f.noticeCalls) != 0 || len(laneNoticesOf(t, w.dir).Lanes) != 0 {
		t.Errorf("a value a person set since: %v %v", f.children, f.noticeCalls)
	}
	w, _, _, f = createdWorld(t)
	silenced(w.dir)
	control.Update(w.dir, func(c *control.File) { c.Paused = true })
	mustThreadTick(t, w, f, t0)
	if len(laneNoticesOf(t, w.dir).Lanes) != 0 {
		t.Error("a lane that is gone is still recorded")
	}
	w, _, _, f = createdWorld(t, lane("thr_lane_a", "active", "off"))
	silenced(w.dir)
	control.Update(w.dir, func(c *control.File) { c.Paused = true })
	f.noticesErr = errors.New("bb thread update: failed")
	res := mustThreadTick(t, w, f, t0)
	if len(laneNoticesOf(t, w.dir).Lanes) != 1 || !strings.Contains(strings.Join(res.Warnings, "\n"), "still have their notifications turned off") {
		t.Errorf("a failed restore was forgotten: %v", res.Warnings)
	}
	f.noticesErr = nil
	mustThreadTick(t, w, f, t0.Add(time.Minute))
	if f.child("thr_lane_a").Notices != "auto" || len(laneNoticesOf(t, w.dir).Lanes) != 0 {
		t.Errorf("not tried again: %v", f.children)
	}
}

func TestADryRunRestoresNothing(t *testing.T) {
	w, _, _, f := createdWorld(t, lane("thr_lane_a", "active", "off"))
	if err := state.SaveLaneNotices(w.dir, &state.LaneNotices{Lanes: map[string]state.LaneNotice{"thr_lane_a": {Restore: "auto", From: "thr_created_1", To: "thr_primary", Candidate: "claude-other", At: t0}}}); err != nil {
		t.Fatal(err)
	}
	opts := w.opts(t0)
	opts.DryRun = true
	opts.Threads = func(string) ThreadCreator { return f }
	if _, err := Tick(t.Context(), w.cfg, opts); err != nil || len(f.noticeCalls) != 0 || len(f.moves) != 0 || len(laneNoticesOf(t, w.dir).Lanes) != 1 {
		t.Fatalf("%v %v", err, f.noticeCalls)
	}
}

func TestALaneThatFinishedOnTheWayOutIsNamedOnce(t *testing.T) {
	w, _, f := newThreadWorld(t)
	f.children = map[string][]bb.ListedChild{"thr_primary": {lane("thr_lane_a", "active", "auto"), lane("thr_lane_b", "active", "auto")}}
	f.onQuiet = func(id string) {
		if id == "thr_lane_b" {
			f.child(id).Status = "idle"
		}
	}
	res := mustThreadTick(t, w, f, t0)
	if res.Target != "claude-other" || lanesUnder(f, "thr_created_1") != "thr_lane_a=auto thr_lane_b=auto" || strings.Join(laneNoticesOf(t, w.dir).Finished, ",") != "thr_lane_b" {
		t.Fatalf("%+v %v", res, f.children)
	}
	created := &fakeAdapter{obs: decide.Observation{State: decide.Idle}}
	w.adapters["claude-other"] = created
	mustThreadTick(t, w, f, t0.Add(2*time.Hour))
	mustThreadTick(t, w, f, t0.Add(4*time.Hour))
	if len(created.sent) != 2 || !strings.Contains(created.sent[0], "[looptender:lanes-finished count=1]\n@thread:thr_lane_b.") || strings.Contains(created.sent[1], "lanes-finished") {
		t.Fatalf("%q", created.sent)
	}
}

func TestAnUnreadableNoticeRecordChangesNoSetting(t *testing.T) {
	w, _, f := newThreadWorld(t)
	f.children = map[string][]bb.ListedChild{"thr_primary": {lane("thr_lane_a", "active", "auto")}}
	path := filepath.Join(w.dir, state.LaneNoticesName)
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	res := mustThreadTick(t, w, f, t0)
	if res.Target != "claude-other" || lanesUnder(f, "thr_created_1") != "thr_lane_a=auto" || len(f.noticeCalls) != 0 || !strings.Contains(strings.Join(res.Warnings, "\n"), "no lane's notification setting is changed") {
		t.Fatalf("%+v %v", res, f.noticeCalls)
	}
	if b, _ := os.ReadFile(path); string(b) != "{" {
		t.Fatalf("the record was replaced: %q", b)
	}
	w, p, _, f := createdWorld(t, lane("thr_lane_a", "active", "auto"))
	if err := os.WriteFile(filepath.Join(w.dir, state.LaneNoticesName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if res := mustThreadTick(t, w, f, t0); res.Target != "claude-other" || len(p.sent) != 0 || len(f.moves) != 0 {
		t.Fatalf("a return did not wait for its working lane: %+v", res)
	}
}

func TestLanesLeftBehindFollowToAnInBetweenRoute(t *testing.T) {
	w, _, f := newThreadWorld(t)
	f.children = map[string][]bb.ListedChild{"thr_created_1": {lane("thr_lane_a", "active", "auto")}}
	if err := state.Save(w.dir, state.File{ActiveTarget: "same-account", TargetSetBy: state.SetBySwitchBack, LastHandoffAt: t0.Add(-time.Minute), LastSendAttemptAt: t0.Add(-time.Minute),
		NewThreads: map[string]state.CreatedThread{"claude-other": {Thread: "thr_created_1", Title: "example", CreatedAt: t0.Add(-48 * time.Hour), From: state.Primary, Continues: "thr_primary"}},
		ChildMove:  &state.ChildMove{From: "thr_created_1", To: "thr_same-account", Candidate: "claude-other", At: t0.Add(-time.Minute), Listed: true, Remaining: []string{"thr_lane_a"}}}); err != nil {
		t.Fatal(err)
	}
	res := mustThreadTick(t, w, f, t0)
	if m := childMove(t, w.dir); !m.Done || m.Moved != 1 || lanesUnder(f, "thr_same-account") != "thr_lane_a=auto" {
		t.Fatalf("%+v %v", m, res.Warnings)
	}
}

func TestOnlyLanesThatFollowLetAReturnLeaveEarly(t *testing.T) {
	no := false
	w, p, _, f := createdWorld(t, lane("thr_lane_a", "active", "auto"))
	for i := range w.cfg.FallbackSet.Candidates {
		if c := &w.cfg.FallbackSet.Candidates[i]; c.ID == "claude-other" {
			c.BB.MoveChildren = &no
		}
	}
	if res := mustThreadTick(t, w, f, t0); res.Target != "claude-other" || len(p.sent) != 0 || len(f.moves) != 0 {
		t.Fatalf("%+v", res)
	}
}

func TestLanesOfAnUnfinishedMoveFollowToAnInBetweenRoute(t *testing.T) {
	for name, c := range map[string]struct {
		refused error
		target  string
		thread  string
	}{
		"the return goes through": {nil, "same-account", "thr_same-account"},
		"the brief is refused":    {errors.New("bb thread tell: refused"), "claude-other", "thr_created_1"},
	} {
		t.Run(name, func(t *testing.T) {
			w, p, _, f := createdWorld(t, lane("thr_lane_a", "active", "auto"))
			w.probeOK["same-account"] = true
			b := &fakeAdapter{obs: decide.Observation{State: decide.Idle}, sendErr: c.refused}
			w.adapters["same-account"] = b
			f.children["thr_primary"] = append(f.children["thr_primary"], lane("thr_late", "active", "auto"))
			st, err := state.Load(w.dir)
			if err != nil {
				t.Fatal(err)
			}
			st.PrimaryResetsAt = t0.Add(100 * time.Hour)
			st.ChildMove = &state.ChildMove{From: "thr_primary", To: "thr_created_1", Candidate: "claude-other", At: t0.Add(-time.Minute), Listed: true, Remaining: []string{"thr_late"}}
			if err := state.Save(w.dir, st); err != nil {
				t.Fatal(err)
			}
			f.failMoves = map[string]bool{"thr_late": true}
			res := mustThreadTick(t, w, f, t0)
			if res.Target != c.target || len(b.sent) != 1 || len(p.sent) != 0 || lanesUnder(f, c.thread) != "thr_lane_a=auto" {
				t.Fatalf("%+v %v", res, f.children)
			}
			if rec := laneNoticesOf(t, w.dir); len(rec.Carried) != 1 || strings.Join(rec.Carried[0].Remaining, ",") != "thr_late" {
				t.Fatalf("the lane left behind is on no record: %+v", rec)
			}
			f.failMoves, w.probeOK["same-account"] = nil, false
			mustThreadTick(t, w, f, t0.Add(time.Minute))
			if lanesUnder(f, c.thread) != "thr_lane_a=auto thr_late=auto" || lanesUnder(f, "thr_primary") != "thr_own_lane=auto" {
				t.Fatalf("%v", f.children)
			}
			if rec := laneNoticesOf(t, w.dir); len(rec.Carried) != 0 || len(rec.Lanes) != 0 {
				t.Fatalf("%+v", rec)
			}
		})
	}
}
