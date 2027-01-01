package supervise

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/prbacklog"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/state"
)

func workingLanes(ids ...string) decide.Observation {
	c := &decide.DirectChildren{Complete: true, States: map[string]decide.ChildState{"thr_example_done": {Execution: "idle"}}}
	for _, id := range ids {
		c.States[id] = decide.ChildState{Execution: "active"}
	}
	return decide.Observation{State: decide.Idle, ActiveChildren: len(ids), ActiveChildIDs: ids, DirectChildren: c}
}

func laneSlotsWorld(t *testing.T, ids ...string) (*world, *fakeAdapter) {
	w := newWorld(t, true, false)
	w.cfg.Loop.Progress.LaneSlots = 4
	p := w.primary(workingLanes(ids...))
	p.obs.TurnCompletedAt = t0.Add(-2 * time.Hour)
	return w, p
}

func TestLaneSlotsNoticeOncePerSetOfWorkingLanes(t *testing.T) {
	w, p := laneSlotsWorld(t, "thr_example_a")
	now := t0
	check := func(name string, want int) {
		t.Helper()
		res := runTick(t, w, now)
		if len(p.sent) != want {
			t.Fatalf("%s: %d sent, want %d: %+v", name, len(p.sent), want, res)
		}
	}
	lanes := func(ids ...string) {
		p.obs = workingLanes(ids...)
		p.obs.TurnCompletedAt = now.Add(-2 * time.Hour)
	}
	if res := runTick(t, w, now); res.Action != "wake" || res.Reason != decide.LaneSlotsWakeReason || len(p.sent) != 1 {
		t.Fatalf("one of four working: %+v, %d sent", res, len(p.sent))
	}
	if n := p.sent[0]; !strings.Contains(n, "1 of 4 lane slots is in use") || !strings.Contains(n, "grants no permission") || !strings.Contains(n, "nothing is asked of you") || strings.Contains(n, "keep going") {
		t.Fatalf("notice: %q", n)
	}
	for i := 0; i < 24*12; i++ {
		now = now.Add(5 * time.Minute)
		p.obs.TurnCompletedAt = t0.Add(time.Minute)
		check("a day with the same lane", 1)
	}
	lanes("thr_example_a", "thr_example_b")
	check("a new lane", 2)
	now = now.Add(2 * time.Hour)
	lanes("thr_example_b", "thr_example_a")
	check("the same lanes in another order", 2)
	lanes("thr_example_b")
	check("a finished lane", 3)
	now = now.Add(10 * time.Minute)
	lanes("thr_example_c")
	check("another change inside the interval", 3)
	now = now.Add(time.Hour)
	check("the same change after the interval", 4)
}

func TestLaneSlotsNoticeIsNotRepeatedAfterAnUnknownSendOrLostState(t *testing.T) {
	w, p := laneSlotsWorld(t, "thr_example_a")
	p.sendErr = errors.New("connection lost after the request was written")
	if _, err := Tick(context.Background(), w.cfg, w.opts(t0)); err == nil || len(p.sent) != 1 {
		t.Fatalf("err %v, %d sent", err, len(p.sent))
	}
	p.sendErr = nil
	if err := snapshot.Remove(filepath.Join(w.dir, state.FileName)); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for h := 2; h < 12; h += 2 {
		if res := runTick(t, w, t0.Add(time.Duration(h)*time.Hour)); res.Action != "none" || len(p.sent) != 1 {
			t.Fatalf("after %dh: %+v, %d sent", h, res, len(p.sent))
		}
	}
}

func TestLaneSlotsNoticeIsRecordedBeforeItIsSent(t *testing.T) {
	w, p := laneSlotsWorld(t, "thr_example_a")
	recorded := false
	p.onSend = func() {
		n, err := state.LoadLaneSlotsNotice(w.dir)
		recorded = err == nil && n != nil && n.At.Equal(t0)
	}
	runTick(t, w, t0)
	if !recorded {
		t.Fatal("the notice was sent before it was recorded")
	}
	b, _ := os.ReadFile(filepath.Join(w.dir, state.LaneSlotsName))
	if strings.Contains(string(b), "thr_example") {
		t.Fatalf("the record names a lane: %s", b)
	}
}

func TestLaneSlotsNoticeNeedsAReadableRecord(t *testing.T) {
	w, p := laneSlotsWorld(t, "thr_example_a")
	path := filepath.Join(w.dir, state.LaneSlotsName)
	for _, body := range []string{"{", `{"version":2,"lanes":"x","at":"2030-01-02T03:04:05Z"}`, `{"version":1}`} {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		res := runTick(t, w, t0)
		after, _ := os.ReadFile(path)
		if res.Action != "none" || len(p.sent) != 0 || len(res.Warnings) == 0 || string(after) != body {
			t.Fatalf("%s: %+v, %d sent, record %s", body, res, len(p.sent), after)
		}
	}
}

func TestLaneSlotsNoticeWithheld(t *testing.T) {
	for name, mut := range map[string]func(*testing.T, *world, *fakeAdapter){
		"without the key":  func(_ *testing.T, w *world, _ *fakeAdapter) { w.cfg.Loop.Progress.LaneSlots = 0 },
		"turn end unknown": func(_ *testing.T, _ *world, p *fakeAdapter) { p.obs.TurnCompletedAt = time.Time{} },
		"incomplete list":  func(_ *testing.T, _ *world, p *fakeAdapter) { p.obs.DirectChildren.Complete = false },
		"unverified lanes": func(_ *testing.T, _ *world, p *fakeAdapter) { p.obs.ChildrenUnverified = true },
		"a lane not named": func(_ *testing.T, _ *world, p *fakeAdapter) { p.obs.ActiveChildren = 2 },
		"a lane starting": func(_ *testing.T, _ *world, p *fakeAdapter) {
			p.obs.DirectChildren.States["thr_example_b"] = decide.ChildState{Execution: "starting"}
		},
		"the device deferred": func(t *testing.T, _ *world, _ *fakeAdapter) { setHost(t, true, 20) },
		"the device overloaded with deferral off": func(t *testing.T, _ *world, _ *fakeAdapter) {
			pinAdmission(t, decide.DeferAtOff)
			setHost(t, true, 150)
		},
		"paused": func(t *testing.T, w *world, _ *fakeAdapter) {
			if _, err := control.Update(w.dir, func(f *control.File) { f.Paused = true }); err != nil {
				t.Fatal(err)
			}
		},
		"stopped": func(t *testing.T, w *world, _ *fakeAdapter) {
			if _, err := control.Update(w.dir, func(f *control.File) { f.Stop = true }); err != nil {
				t.Fatal(err)
			}
		},
		"the daily lane cap": func(t *testing.T, w *world, _ *fakeAdapter) { laneCaps(t, w, 5, 1, nativelane.Settled) },
	} {
		t.Run(name, func(t *testing.T) {
			w, p := laneSlotsWorld(t, "thr_example_a")
			mut(t, w, p)
			res := runTick(t, w, t0)
			if len(p.sent) != 0 {
				t.Fatalf("%+v, sent %q", res, p.sent)
			}
			if n, err := state.LoadLaneSlotsNotice(w.dir); n != nil || err != nil {
				t.Fatalf("recorded without a send: %+v %v", n, err)
			}
		})
	}
}

func laneCaps(t *testing.T, w *world, active, perDay int, states ...string) {
	t.Helper()
	if err := nativelane.Enable(w.dir, active, perDay, "claude-code"); err != nil {
		t.Fatal(err)
	}
	matches, _ := filepath.Glob(filepath.Join(nativelane.Dir(w.dir), "*.json"))
	if len(matches) != 1 {
		t.Fatalf("lane record: %v", matches)
	}
	b, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatal(err)
	}
	var f nativelane.File
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	announced := t0
	for i, s := range states {
		f.Lanes = append(f.Lanes, nativelane.Lane{ID: "docs-" + string(rune('a'+i)), Loop: "example-loop", Route: "primary", Adapter: "claude-code", Repo: "/example/repo", Base: "main", Branch: "docs", Worktree: "/example/worktree", SpawnedAt: t0.Add(-time.Hour), State: s, SettledAt: &announced, AnnouncedAt: &announced})
	}
	b, _ = json.Marshal(f)
	if err := os.WriteFile(matches[0], b, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestLooptenderLanesCountTowardTheCapsAndTheSet(t *testing.T) {
	running, settled := nativelane.Running, nativelane.Settled
	for name, tc := range map[string]struct {
		active, perDay int
		states         []string
		ids            int
		atCap          bool
	}{
		"room":                     {2, 5, []string{running, settled}, 1, false},
		"running cap":              {1, 5, []string{running}, 1, true},
		"daily cap, none running":  {2, 1, []string{settled}, 0, true},
		"daily cap, still running": {2, 1, []string{running}, 1, true},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, true, false)
			laneCaps(t, w, tc.active, tc.perDay, tc.states...)
			tk := &tick{loop: w.cfg.Loop, now: t0, nativeLanes: nativelane.Summary{Exists: true}}
			ids, atCap, ok := tk.workingNativeLanes()
			if len(ids) != tc.ids || atCap != tc.atCap || !ok {
				t.Fatalf("%v, at cap %t, read %t", ids, atCap, ok)
			}
		})
	}
}

func TestLaneSlotsNoticeUsesCachedBacklog(t *testing.T) {
	const usual = "If a separate, already authorized item is ready to start, open a lane for it. " +
		"Hold back if it overlaps open work, needs a person's decision, or finished work is waiting for review. "
	const reached = "This loop has reached its limit on open pull requests. Use the free slots for authorized review, fixes and integration of existing work. Before starting another branch, state an explicit reason and your existing authority to do so. "
	const unknown = "Inspect the open pull requests before expanding work. "
	limit := &config.PRBacklog{Repo: "example/project", MaxOpen: 5, RefreshInterval: config.Duration{Duration: 15 * time.Minute}, MaxAge: config.Duration{Duration: time.Hour}}
	policy := limit.Policy()
	other := policy
	other.Repo = "example/other"
	observed := t0.Add(-30 * time.Minute)
	full := func(open int, at time.Time) *prbacklog.Cache {
		return prbacklog.Update(nil, policy, prbacklog.Report{Complete: true, Summary: &prbacklog.Summary{Open: open, Oldest: at.Add(-time.Hour)}}, at)
	}
	count := 5
	for _, tc := range []struct {
		name     string
		settings *config.PRBacklog
		cache    *prbacklog.Cache
		advice   string
	}{
		{"no limit", nil, full(5, observed), usual},
		{"below", limit, full(4, observed), usual},
		{"at", limit, full(5, observed), reached},
		{"above", limit, full(6, observed), reached},
		{"count only", limit, prbacklog.Update(nil, policy, prbacklog.Report{CountOnly: &count, Failure: "timeout"}, observed), reached},
		{"missing", limit, nil, unknown},
		{"expired", limit, full(4, t0.Add(-time.Hour-time.Second)), unknown},
		{"failed", limit, prbacklog.Update(full(4, observed), policy, prbacklog.Report{Failure: "query_failed"}, t0), unknown},
		{"other settings", limit, prbacklog.Update(nil, other, prbacklog.Report{CountOnly: &count, Failure: "timeout"}, observed), unknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, p := laneSlotsWorld(t, "thr_example_a")
			w.cfg.Loop.PRBacklog = tc.settings
			if err := state.Save(w.dir, state.File{PRBacklog: tc.cache}); err != nil {
				t.Fatal(err)
			}
			before, err := state.Load(w.dir)
			if err != nil {
				t.Fatal(err)
			}
			opts := w.opts(t0)
			opts.BacklogQuery = func(context.Context, ...string) ([]byte, error) {
				t.Fatal("lane slots notice queried GitHub")
				return nil, nil
			}
			res, err := Tick(context.Background(), w.cfg, opts)
			if err != nil || res.Reason != decide.LaneSlotsWakeReason || len(p.sent) != 1 {
				t.Fatalf("%+v sent=%d err=%v", res, len(p.sent), err)
			}
			after, err := state.Load(w.dir)
			if err != nil || !reflect.DeepEqual(before.PRBacklog, after.PRBacklog) {
				t.Fatalf("cache changed from %+v to %+v: %v", before.PRBacklog, after.PRBacklog, err)
			}
			want := "[looptender:lane-slots used=1 slots=4]\n" +
				"looptender notice: 1 of 4 lane slots is in use. looptender cannot see whether other work is ready. " + tc.advice +
				"If no authorized work is ready, nothing is asked of you: end the turn. " +
				"This notice grants no permission, and looptender has not started, stopped or messaged any lane. " +
				"It is not sent again until a lane starts or finishes.\n"
			if p.sent[0] != want {
				t.Fatalf("got %q, want %q", p.sent[0], want)
			}
		})
	}
}
