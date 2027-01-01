package supervise

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/bb"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/probe"
	rd "github.com/looptender/looptender/internal/rundiscovery"
	"github.com/looptender/looptender/internal/rungraph"
	"github.com/looptender/looptender/internal/state"
)

type fakeThreads struct {
	t             *testing.T
	place         bb.Place
	placeErr      error
	listErr       error
	spawnErr      error
	createdAnyway bool
	crash         bool
	unlisted      bool
	extra         string
	titles        map[string][]string
	spawned       []bb.SpawnRequest
	places        []string
	nameCalls     []string
	taskTitle     string
	lists         int
	children      map[string][]bb.ListedChild
	childLists    int
	moves         []string
	childListErr  error
	ignoredMoves  map[string]bool
	failMoves     map[string]bool
	onMove        func(child string)
	onQuiet       func(child string)
	quietErr      error
	onNotices     func(child string)
	noticesErr    error
	noticeCalls   []string
}

func (f *fakeThreads) child(id string) *bb.ListedChild {
	for p := range f.children {
		for i := range f.children[p] {
			if f.children[p][i].ID == id {
				return &f.children[p][i]
			}
		}
	}
	return nil
}

func (f *fakeThreads) SetParentQuietly(ctx context.Context, child, parent string) error {
	f.noticeCalls = append(f.noticeCalls, "off "+child)
	if f.quietErr != nil {
		return f.quietErr
	}
	if err := f.SetParent(ctx, child, parent); err != nil {
		return err
	}
	f.child(child).Notices = "off"
	if f.onQuiet != nil {
		f.onQuiet(child)
	}
	return nil
}

func (f *fakeThreads) SetNotices(_ context.Context, child, value string) error {
	f.noticeCalls = append(f.noticeCalls, value+" "+child)
	if f.onNotices != nil {
		f.onNotices(child)
	}
	if f.noticesErr != nil {
		return f.noticesErr
	}
	f.child(child).Notices = value
	return nil
}

func (f *fakeThreads) ReadChild(_ context.Context, child string) (bb.ListedChild, bool, error) {
	if f.childListErr != nil {
		return bb.ListedChild{}, false, f.childListErr
	}
	if c := f.child(child); c != nil {
		return *c, false, nil
	}
	return bb.ListedChild{}, true, nil
}

func (f *fakeThreads) SourceTitle(_ context.Context, source string) string {
	f.nameCalls = append(f.nameCalls, source)
	return f.taskTitle
}

func (f *fakeThreads) ListChildren(_ context.Context, parent string) ([]bb.ListedChild, error) {
	f.childLists++
	if f.childListErr != nil {
		return nil, f.childListErr
	}
	return append([]bb.ListedChild{}, f.children[parent]...), nil
}

func (f *fakeThreads) SetParent(_ context.Context, child, parent string) error {
	if f.onMove != nil {
		f.onMove(child)
	}
	f.moves = append(f.moves, child)
	if f.failMoves[child] {
		return errors.New("bb thread update: failed")
	}
	if f.ignoredMoves[child] {
		return nil
	}
	for p, list := range f.children {
		for i, c := range list {
			if c.ID == child {
				f.children[p] = append(list[:i:i], list[i+1:]...)
				if f.children == nil {
					f.children = map[string][]bb.ListedChild{}
				}
				f.children[parent] = append(f.children[parent], c)
				return nil
			}
		}
	}
	return errors.New("bb thread update: thread_not_found")
}

func (f *fakeThreads) PlaceOf(_ context.Context, thread string) (bb.Place, error) {
	f.places = append(f.places, thread)
	return f.place, f.placeErr
}

func (f *fakeThreads) FindByTitle(_ context.Context, p bb.Place, title string) ([]string, error) {
	f.lists++
	if f.listErr != nil {
		return nil, f.listErr
	}
	ids := f.titles[title]
	if f.extra != "" && len(ids) > 0 {
		ids = append(append([]string(nil), ids...), f.extra)
	}
	return ids, nil
}

func (f *fakeThreads) Spawn(_ context.Context, r bb.SpawnRequest) (string, error) {
	f.spawned = append(f.spawned, r)
	id := fmt.Sprintf("thr_created_%d", len(f.spawned))
	if (f.spawnErr == nil || f.createdAnyway) && !f.unlisted {
		f.titles[r.Title] = append(f.titles[r.Title], id)
	}
	if f.crash {
		panic("simulated process exit after bb created the thread")
	}
	if f.spawnErr != nil {
		return "", f.spawnErr
	}
	return id, nil
}

func newThreadWorld(t *testing.T) (*world, *fakeAdapter, *fakeThreads) {
	t.Helper()
	w := newWorld(t, true, true)
	w.cfg.Loop.Limits.MaxNewThreads = 3
	w.probeOK = map[string]bool{"claude-other": true, "codex-main": true}
	for i := range w.cfg.FallbackSet.Candidates {
		if c := &w.cfg.FallbackSet.Candidates[i]; c.ID == "claude-other" {
			c.BB = &config.BB{NewThread: true, Model: "example-model", Reasoning: "high"}
		}
	}
	return w, w.primary(limited), &fakeThreads{t: t, place: bb.Place{Project: "proj_example", Environment: "env_example"}, titles: map[string][]string{}}
}

func sentTo(w *world, target string) int {
	if a := w.adapters[target]; a != nil {
		return len(a.sent)
	}
	return 0
}

func threadTick(t *testing.T, w *world, f *fakeThreads, at time.Time, built map[string]string) (Result, error) {
	t.Helper()
	opts := w.opts(at)
	opts.Threads = func(string) ThreadCreator { return f }
	build := opts.NewAdapter
	opts.NewAdapter = func(a config.Agent, dir, target string) (adapter.Adapter, error) {
		if built != nil && a.BB != nil {
			built[target] = a.BB.Thread
		}
		return build(a, dir, target)
	}
	return Tick(context.Background(), w.cfg, opts)
}

func mustThreadTick(t *testing.T, w *world, f *fakeThreads, at time.Time) Result {
	t.Helper()
	res, err := threadTick(t, w, f, at, nil)
	if err != nil {
		t.Fatalf("tick: %v", err)
	}
	return res
}

func TestHandoffToANewThreadCreatesItOnce(t *testing.T) {
	w, p, f := newThreadWorld(t)
	built := map[string]string{}
	res, err := threadTick(t, w, f, t0, built)
	if err != nil || res.Action != "handoff" || res.Target != "claude-other" || res.Handoff.NewThread != "thr_created_1" || res.Handoff.Continues != "thr_primary" || res.Handoff.Reconciled {
		t.Fatalf("%+v handoff=%+v err=%v", res, res.Handoff, err)
	}
	if len(f.spawned) != 1 || len(f.places) != 1 || f.places[0] != "thr_primary" {
		t.Fatalf("spawns=%d place lookups=%v", len(f.spawned), f.places)
	}
	r := f.spawned[0]
	if r.Project != "proj_example" || r.Environment != "env_example" || r.Provider != "claude-code" || r.Model != "example-model" || r.Reasoning != "high" || r.Permission != "accept-edits" ||
		!strings.HasPrefix(r.Title, "example-loop · continued ") {
		t.Fatalf("request %+v", r)
	}
	if !strings.Contains(r.Prompt, `You are taking over the "example-loop" loop`) || !strings.Contains(r.Prompt, "Continue from @thread:thr_primary.") || !strings.Contains(r.Prompt, "keep going") ||
		!strings.Contains(r.Prompt, `Loop ownership: this conversation does not own the "example-loop" loop. Its owner is unchanged by this handoff. From here you may run keepgoing pause, stop, await-user and complete for this loop. Do not run keepgoing resume or enable, and do not use --take-over, unless a person asks you to.`) {
		t.Fatalf("first prompt: %q", r.Prompt)
	}
	st, _ := state.Load(w.dir)
	created := st.NewThreads["claude-other"]
	if st.Target() != "claude-other" || created.Thread != "thr_created_1" || created.Title != r.Title || created.From != state.Primary || created.Continues != "thr_primary" ||
		st.NewThreadsCreated != 1 || !st.LastNewThreadAt.Equal(t0) || st.NewThreadIntent != nil || st.Handoffs != 1 || st.TargetSetBy != state.SetByNewThread {
		t.Fatalf("state %+v", st)
	}
	if len(p.sent) != 0 || p.stopped != 0 {
		t.Fatalf("the old conversation was touched: sent=%d stopped=%d", len(p.sent), p.stopped)
	}
	var handoffs int
	for _, e := range w.reports {
		if e.Type == "handoff" {
			handoffs++
			if e.Data["newThread"] != true || e.Data["to"] != "claude-other" || strings.Contains(e.Text, "thr_created") {
				t.Fatalf("report %+v", e)
			}
		}
	}
	if handoffs != 1 {
		t.Fatalf("%d handoff reports", handoffs)
	}
	for i := 1; i <= 5; i++ {
		if res, err := threadTick(t, w, f, t0.Add(time.Duration(i)*time.Minute), built); err != nil || res.Target != "claude-other" || res.Action != "wake" {
			t.Fatalf("check %d: %+v %v", i, res, err)
		}
	}
	if len(f.spawned) != 1 || f.lists != 0 || built["claude-other"] != "thr_created_1" || sentTo(w, "claude-other") != 5 {
		t.Fatalf("spawns=%d listings=%d adapter thread=%q sends=%d", len(f.spawned), f.lists, built["claude-other"], sentTo(w, "claude-other"))
	}
}

func TestCrashAfterCreationIsReconciledWithoutASecondThread(t *testing.T) {
	w, _, f := newThreadWorld(t)
	f.crash = true
	crashes(t, w, func() { threadTick(t, w, f, t0, nil) })
	st, _ := state.Load(w.dir)
	if st.NewThreadIntent == nil || st.NewThreadIntent.Candidate != "claude-other" || st.NewThreadIntent.Title != f.spawned[0].Title || st.Target() != state.Primary || len(st.NewThreads) != 0 || st.NewThreadsCreated != 1 {
		t.Fatalf("after the crash: %+v", st)
	}
	f.crash = false
	res := mustThreadTick(t, w, f, t0.Add(time.Minute))
	st, _ = state.Load(w.dir)
	if len(f.spawned) != 1 || f.lists != 1 || res.Target != "claude-other" || res.Handoff == nil || !res.Handoff.Reconciled || res.Handoff.NewThread != "thr_created_1" ||
		st.Target() != "claude-other" || st.NewThreads["claude-other"].Thread != "thr_created_1" || st.NewThreadsCreated != 1 || st.NewThreadIntent != nil {
		t.Fatalf("spawns=%d listings=%d result=%+v state=%+v", len(f.spawned), f.lists, res, st)
	}
	for i := 2; i < 6; i++ {
		mustThreadTick(t, w, f, t0.Add(time.Duration(i)*time.Minute))
	}
	if len(f.spawned) != 1 {
		t.Fatalf("%d threads created", len(f.spawned))
	}
}

func TestUnprovenCreationIsFoundOrHeldNeverRetried(t *testing.T) {
	t.Run("the thread was created and is listed", func(t *testing.T) {
		w, _, f := newThreadWorld(t)
		f.spawnErr, f.createdAnyway = bb.ErrSpawnUncertain, true
		res := mustThreadTick(t, w, f, t0)
		st, _ := state.Load(w.dir)
		if res.Action != "handoff" || res.Target != "claude-other" || res.Handoff.NewThread != "thr_created_1" || len(f.spawned) != 1 || f.lists != 1 || st.NewThreadsCreated != 1 || st.NewThreadIntent != nil {
			t.Fatalf("%+v state=%+v", res, st)
		}
	})
	for name, setup := range map[string]func(*fakeThreads){
		"created but missing from the listing": func(f *fakeThreads) { f.createdAnyway, f.unlisted = true, true },
		"not created at all":                   func(f *fakeThreads) {},
		"BB cannot be asked":                   func(f *fakeThreads) { f.createdAnyway, f.listErr = true, errors.New("listing unavailable") },
	} {
		t.Run(name, func(t *testing.T) {
			w, p, f := newThreadWorld(t)
			w.cfg.Loop.Limits.MaxNewThreads = 1
			f.spawnErr = bb.ErrSpawnUncertain
			setup(f)
			res := mustThreadTick(t, w, f, t0)
			ctl, _ := control.Load(w.dir)
			st, _ := state.Load(w.dir)
			if res.Action != "await_user" || !ctl.AwaitingUser || !strings.Contains(ctl.Note, f.spawned[0].Title) || !strings.Contains(ctl.Note, "cannot tell whether it exists") ||
				strings.Count(w.reportTypes(), "await_user") != 1 {
				t.Fatalf("%+v hold=%+v reports=%s", res, ctl, w.reportTypes())
			}
			if st.NewThreadsCreated != 1 || st.NewThreadIntent == nil || st.Target() != state.Primary || sentTo(w, "codex-main") != 0 || len(p.sent) != 0 || exactProbes(w, "codex-main") != 0 {
				t.Fatalf("state=%+v codex sends=%d primary sends=%d", st, sentTo(w, "codex-main"), len(p.sent))
			}
			f.spawnErr = nil
			for i := 1; i <= 6; i++ {
				control.Update(w.dir, func(c *control.File) { c.AwaitingUser = false })
				if res := mustThreadTick(t, w, f, t0.Add(time.Duration(i)*2*time.Hour)); res.Action != "await_user" {
					t.Fatalf("resume %d: %+v", i, res)
				}
			}
			st, _ = state.Load(w.dir)
			if len(f.spawned) != 1 || st.NewThreadsCreated != 1 || sentTo(w, "codex-main") != 0 || st.Target() != state.Primary {
				t.Fatalf("spawns=%d count=%d codex sends=%d", len(f.spawned), st.NewThreadsCreated, sentTo(w, "codex-main"))
			}
		})
	}
	t.Run("held, then the thread shows up in the listing", func(t *testing.T) {
		w, _, f := newThreadWorld(t)
		f.spawnErr, f.createdAnyway, f.unlisted = bb.ErrSpawnUncertain, true, true
		mustThreadTick(t, w, f, t0)
		f.titles[f.spawned[0].Title] = []string{"thr_created_1"}
		control.Update(w.dir, func(c *control.File) { c.AwaitingUser = false })
		res := mustThreadTick(t, w, f, t0.Add(time.Minute))
		if res.Target != "claude-other" || !res.Handoff.Reconciled || res.Handoff.NewThread != "thr_created_1" || len(f.spawned) != 1 {
			t.Fatalf("%+v", res)
		}
	})
	t.Run("two threads carry the title", func(t *testing.T) {
		w, _, f := newThreadWorld(t)
		f.spawnErr, f.createdAnyway = bb.ErrSpawnUncertain, true
		f.titles = map[string][]string{}
		creator := f
		opts := w.opts(t0)
		opts.Threads = func(string) ThreadCreator { return doubledTitle{creator} }
		res, err := Tick(context.Background(), w.cfg, opts)
		st, _ := state.Load(w.dir)
		if err != nil || res.Action != "await_user" || st.Target() != state.Primary || len(st.NewThreads) != 0 || len(f.spawned) != 1 || st.NewThreadsCreated != 1 {
			t.Fatalf("%+v state=%+v err=%v", res, st, err)
		}
	})
	t.Run("the supervisor ended and the thread is not listed", func(t *testing.T) {
		w, _, f := newThreadWorld(t)
		f.crash, f.unlisted = true, true
		crashes(t, w, func() { threadTick(t, w, f, t0, nil) })
		f.crash = false
		res := mustThreadTick(t, w, f, t0.Add(time.Minute))
		st, _ := state.Load(w.dir)
		if res.Action != "await_user" || len(f.spawned) != 1 || st.NewThreadsCreated != 1 || st.NewThreadIntent == nil || sentTo(w, "codex-main") != 0 {
			t.Fatalf("%+v state=%+v", res, st)
		}
	})
}

type doubledTitle struct{ *fakeThreads }

func (d doubledTitle) FindByTitle(ctx context.Context, p bb.Place, title string) ([]string, error) {
	ids, err := d.fakeThreads.FindByTitle(ctx, p, title)
	return append(ids, "thr_unrelated_copy"), err
}

func TestFailedCreationCountsAsARejectedBriefAndFallsThrough(t *testing.T) {
	w, p, f := newThreadWorld(t)
	f.spawnErr = bb.ErrSpawnRefused
	res := mustThreadTick(t, w, f, t0)
	st, _ := state.Load(w.dir)
	if res.Action != "handoff" || res.Target != "codex-main" || res.Handoff.NewThread != "" || st.HandoffBriefs != nil || st.NewThreadsCreated != 0 || !st.LastNewThreadAt.IsZero() || st.NewThreadIntent != nil || len(f.spawned) != 1 || f.lists != 1 {
		t.Fatalf("%+v state=%+v", res, st)
	}
	if !strings.Contains(strings.Join(res.Warnings, ";"), "new thread not created") || sentTo(w, "codex-main") != 1 || len(p.sent) != 0 {
		t.Fatalf("warnings %v", res.Warnings)
	}

	w, p, f = newThreadWorld(t)
	f.spawnErr = bb.ErrSpawnRefused
	delete(w.probeOK, "codex-main")
	w.cfg.FallbackSet.Redundancy.MinHealthy = 1
	obs := limited
	obs.ResetsAt = t0.Add(5 * time.Hour)
	p.obs = obs
	var last Result
	for minute := 0; minute < 30; minute++ {
		last = mustThreadTick(t, w, f, t0.Add(time.Duration(minute)*time.Minute))
	}
	st, _ = state.Load(w.dir)
	if len(f.spawned) != 2 || st.HandoffBriefs["claude-other"].Failed != 2 || exactProbes(w, "claude-other") != 2 || !strings.Contains(last.Reason, "every confirmed fallback is capped") || st.NewThreadsCreated != 0 {
		t.Fatalf("spawns=%d briefs=%+v last=%+v", len(f.spawned), st.HandoffBriefs, last)
	}

	w, _, f = newThreadWorld(t)
	f.placeErr = errors.New("unavailable")
	if res := mustThreadTick(t, w, f, t0); res.Target != "codex-main" || len(f.spawned) != 0 {
		t.Fatalf("%+v", res)
	}
	w, _, f = newThreadWorld(t)
	for i := range w.cfg.FallbackSet.Candidates {
		if c := &w.cfg.FallbackSet.Candidates[i]; c.ID == "claude-other" {
			c.BB.Project, c.BB.Environment = "proj_configured", "env_configured"
		}
	}
	if res := mustThreadTick(t, w, f, t0); res.Target != "claude-other" || len(f.places) != 0 || f.spawned[0].Project != "proj_configured" || f.spawned[0].Environment != "env_configured" {
		t.Fatalf("%+v places=%v", res, f.places)
	}
}

func TestNewThreadCap(t *testing.T) {
	t.Run("another fallback takes over", func(t *testing.T) {
		w, _, f := newThreadWorld(t)
		w.cfg.Loop.Limits.MaxNewThreads = 1
		state.Save(w.dir, state.File{NewThreadsCreated: 1})
		res := mustThreadTick(t, w, f, t0)
		if res.Target != "codex-main" || len(f.spawned) != 0 || exactProbes(w, "claude-other") != 0 || strings.Join(res.Handoff.Skipped, ",") != "claude-other: new_thread_cap" {
			t.Fatalf("%+v handoff=%+v", res, res.Handoff)
		}
		if ctl, _ := control.Load(w.dir); ctl.AwaitingUser {
			t.Fatal("held although another fallback took the loop")
		}
	})
	t.Run("no other fallback: a person is asked", func(t *testing.T) {
		w, p, f := newThreadWorld(t)
		w.cfg.Loop.Limits.MaxNewThreads = 1
		for i := range w.cfg.FallbackSet.Candidates {
			c := &w.cfg.FallbackSet.Candidates[i]
			c.Disabled = c.Disabled || c.ID == "codex-main"
		}
		w.cfg.FallbackSet.Redundancy.MinHealthy = 1
		state.Save(w.dir, state.File{NewThreadsCreated: 1})
		res := mustThreadTick(t, w, f, t0)
		ctl, _ := control.Load(w.dir)
		if res.Action != "await_user" || res.Reason != decide.NewThreadCapReason || !ctl.AwaitingUser || len(f.spawned) != 0 || len(p.sent) != 0 || exactProbes(w, "claude-other") != 0 {
			t.Fatalf("%+v hold=%+v", res, ctl)
		}
		control.Update(w.dir, func(c *control.File) { c.AwaitingUser = false })
		if res := mustThreadTick(t, w, f, t0.Add(time.Minute)); res.Action != "await_user" || len(f.spawned) != 0 {
			t.Fatalf("resume alone: %+v", res)
		}
		w.cfg.Loop.Limits.MaxNewThreads = 2
		control.Update(w.dir, func(c *control.File) { c.AwaitingUser = false })
		if res := mustThreadTick(t, w, f, t0.Add(2*time.Minute)); res.Target != "claude-other" || len(f.spawned) != 1 {
			t.Fatalf("after raising the cap: %+v", res)
		}
		if st, _ := state.Load(w.dir); st.NewThreadsCreated != 2 {
			t.Fatalf("count %d", st.NewThreadsCreated)
		}
	})
}

func TestStopAndPauseWinOverThreadCreation(t *testing.T) {
	for _, hold := range []string{"pause", "stop", "disabled", "awaiting user", "completed"} {
		for _, pending := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s pending=%t", hold, pending), func(t *testing.T) {
				w, p, f := newThreadWorld(t)
				if pending {
					state.Save(w.dir, state.File{NewThreadIntent: &state.NewThreadIntent{Candidate: "claude-other", Title: "keepgoing: example-loop (continued, 00000000)", Project: "proj_example", Environment: "env_example", From: state.Primary, RequestedAt: t0}})
					f.titles["keepgoing: example-loop (continued, 00000000)"] = []string{"thr_created_earlier"}
				}
				control.Update(w.dir, func(c *control.File) {
					c.Paused, c.Stop, c.AwaitingUser, c.Completed = hold == "pause", hold == "stop", hold == "awaiting user", hold == "completed"
					c.Enabled = hold != "disabled"
				})
				findsAndStops := hold == "stop" && pending
				built := map[string]string{}
				for i := 0; i < 3; i++ {
					res, err := threadTick(t, w, f, t0.Add(time.Duration(i)*time.Minute), built)
					want := "none"
					if findsAndStops && i == 0 {
						want = "stop"
					}
					if err != nil || res.Action != want || res.Target != state.Primary {
						t.Fatalf("check %d: %+v %v", i, res, err)
					}
				}
				st, _ := state.Load(w.dir)
				lists := map[bool]int{true: 1}[findsAndStops]
				if len(f.spawned) != 0 || f.lists != lists || len(f.places) != 0 || len(st.NewThreads) != 0 || (st.NewThreadIntent != nil) != pending || len(w.probes) != 0 {
					t.Fatalf("BB was asked under %s: spawns=%d listings=%d places=%d probes=%d state=%+v", hold, len(f.spawned), f.lists, len(f.places), len(w.probes), st)
				}
				if findsAndStops {
					if a := w.adapters["claude-other"]; a == nil || a.stopped != 1 || built["claude-other"] != "thr_created_earlier" || len(a.sent) != 0 {
						t.Fatalf("the created thread was not stopped once: %+v built=%v", a, built)
					}
					return
				}
				if hold == "stop" {
					p.obs = decide.Observation{State: decide.Active}
					if res := mustThreadTick(t, w, f, t0.Add(time.Hour)); res.Action != "stop" || p.stopped != 1 || len(f.spawned) != 0 {
						t.Fatalf("%+v", res)
					}
				}
			})
		}
	}
}

func TestSwitchBackFromACreatedThreadAndASecondHandoff(t *testing.T) {
	w, p, f := newThreadWorld(t)
	w.cfg.Loop.SwitchBack = config.SwitchBack{Enabled: true, MinAfter: config.Duration{Duration: time.Hour}, RetryEvery: config.Duration{Duration: 30 * time.Minute}}
	w.cfg.Loop.Probe = config.Probe{Kind: "command", Command: []string{"x"}}
	obs := limited
	obs.ResetsAt = t0.Add(2 * time.Hour)
	p.obs = obs
	if res := mustThreadTick(t, w, f, t0); res.Target != "claude-other" {
		t.Fatalf("%+v", res)
	}
	created := &fakeAdapter{obs: decide.Observation{State: decide.Idle}}
	w.adapters["claude-other"] = created
	if res := mustThreadTick(t, w, f, t0.Add(time.Hour)); res.Action != "wake" || res.Target != "claude-other" {
		t.Fatalf("before the reset: %+v", res)
	}
	w.probeOK["primary"] = true
	p.obs = decide.Observation{State: decide.Idle}
	res := mustThreadTick(t, w, f, t0.Add(2*time.Hour+time.Minute))
	st, _ := state.Load(w.dir)
	if res.Action != "switch_back" || res.Target != state.Primary || st.Target() != state.Primary || len(p.sent) != 1 || created.stopped != 0 {
		t.Fatalf("%+v state=%+v", res, st)
	}
	if st.NewThreads["claude-other"].Thread != "thr_created_1" || len(f.spawned) != 1 {
		t.Fatalf("%+v", st.NewThreads)
	}
	p.obs = limited
	res = mustThreadTick(t, w, f, t0.Add(5*time.Hour))
	st, _ = state.Load(w.dir)
	if res.Target != "claude-other" || res.Handoff.NewThread != "thr_created_2" || st.NewThreads["claude-other"].Thread != "thr_created_2" || st.NewThreadsCreated != 2 || f.spawned[0].Title == f.spawned[1].Title {
		t.Fatalf("%+v state=%+v", res, st)
	}
}

func TestNewThreadIsRecordedInTheRunGraphAndEventLog(t *testing.T) {
	w, _, f := newThreadWorld(t)
	mustThreadTick(t, w, f, t0)
	mustThreadTick(t, w, f, t0.Add(time.Minute))
	g := loadGraph(t, w.dir)
	sessions := map[string]rungraph.Source{}
	for _, l := range g.Links {
		if l.Kind == rd.SessionLink && l.Run == g.CurrentRun {
			sessions[l.Target+" "+l.Session] = l.Source
		}
	}
	if sessions["primary thr_primary"] != rungraph.SourceConfigured || sessions["claude-other thr_created_1"] != rungraph.SourceCreated || len(sessions) != 2 {
		t.Fatalf("session links: %v", sessions)
	}
	j, err := incident.Load(w.dir)
	if err != nil || len(j.Records) < 2 {
		t.Fatalf("%v %d", err, len(j.Records))
	}
	move := j.Records[0]
	if move.Action != "handoff" || !move.NewThread || move.TargetKey == move.TargetKeyAfter || j.Records[1].NewThread {
		t.Fatalf("event log: %+v then %+v", move, j.Records[1])
	}
}

func TestNoThreadIsCreatedWithoutOptIn(t *testing.T) {
	w := newWorld(t, true, true)
	w.probeOK = map[string]bool{"claude-other": true, "codex-main": true}
	w.primary(limited)
	f := &fakeThreads{t: t, titles: map[string][]string{}}
	for i := 0; i < 5; i++ {
		mustThreadTick(t, w, f, t0.Add(time.Duration(i)*time.Minute))
	}
	st, _ := state.Load(w.dir)
	if len(f.spawned) != 0 || f.lists != 0 || len(f.places) != 0 || st.Target() != "claude-other" || len(st.NewThreads) != 0 || st.NewThreadsCreated != 0 || sentTo(w, "claude-other") == 0 {
		t.Fatalf("spawns=%d listings=%d places=%d state=%+v", len(f.spawned), f.lists, len(f.places), st)
	}
}

func TestNewThreadSendAllowanceDryRunAndMissingRecord(t *testing.T) {
	w, _, f := newThreadWorld(t)
	w.cfg.Loop.Limits.MaxSends = 5
	reg := &health.Registry{Candidates: map[string]*health.Entry{}}
	for _, id := range []string{"claude-other", "codex-main"} {
		reg.Record(id, probe.Result{At: t0.Add(-time.Hour), Tier: probe.Scheduled, OK: true})
	}
	reg.Save(w.dir)
	opts := w.opts(t0)
	opts.DryRun, opts.Threads = true, func(string) ThreadCreator { return f }
	res, err := Tick(context.Background(), w.cfg, opts)
	st, _ := state.Load(w.dir)
	if err != nil || res.Action != "handoff" || res.Handoff.To != "claude-other" || !res.Handoff.WouldCreateThread || len(f.spawned) != 0 || len(f.places) != 0 || st.NewThreadIntent != nil {
		t.Fatalf("dry run: %+v handoff=%+v err=%v", res, res.Handoff, err)
	}
	mustThreadTick(t, w, f, t0)
	sendsUsed(t, w, 1)
	w, _, f = newThreadWorld(t)
	w.cfg.Loop.Limits.MaxSends = 1
	if err := spendSends(w.dir, 1); err != nil {
		t.Fatal(err)
	}
	if res := mustThreadTick(t, w, f, t0); res.Action != "await_user" || len(f.spawned) != 0 {
		t.Fatalf("%+v", res)
	}
	w, _, f = newThreadWorld(t)
	state.Save(w.dir, state.File{ActiveTarget: "claude-other"})
	w.primary(decide.Observation{State: decide.Idle})
	res = mustThreadTick(t, w, f, t0)
	if res.Target != state.Primary || !strings.Contains(strings.Join(res.Warnings, ";"), "no created thread on record") {
		t.Fatalf("%+v", res)
	}
}

func TestNewThreadsAreSpacedAnHourApart(t *testing.T) {
	w, _, f := newThreadWorld(t)
	state.Save(w.dir, state.File{NewThreadsCreated: 1, LastNewThreadAt: t0.Add(-59 * time.Minute)})
	res := mustThreadTick(t, w, f, t0)
	if res.Target != "codex-main" || len(f.spawned) != 0 || exactProbes(w, "claude-other") != 0 || strings.Join(res.Handoff.Skipped, ",") != "claude-other: new_thread_spacing" {
		t.Fatalf("%+v handoff=%+v", res, res.Handoff)
	}
	if ctl, _ := control.Load(w.dir); ctl.AwaitingUser {
		t.Fatal("spacing raised a hold")
	}
	w, _, f = newThreadWorld(t)
	state.Save(w.dir, state.File{NewThreadsCreated: 1, LastNewThreadAt: t0.Add(-time.Hour)})
	if res := mustThreadTick(t, w, f, t0); res.Target != "claude-other" || len(f.spawned) != 1 {
		t.Fatalf("an hour later: %+v", res)
	}
	w, p, f := newThreadWorld(t)
	delete(w.probeOK, "codex-main")
	w.cfg.FallbackSet.Redundancy.MinHealthy = 1
	state.Save(w.dir, state.File{NewThreadsCreated: 1, LastNewThreadAt: t0.Add(-time.Minute)})
	if res := mustThreadTick(t, w, f, t0); res.Action != "reprompt" || len(f.spawned) != 0 || len(p.sent) != 1 {
		t.Fatalf("no other fallback: %+v", res)
	}
}

type hungThreads struct {
	*fakeThreads
	o     *outage
	spent map[string]time.Duration
}

func (h hungThreads) hang(ctx context.Context, step string) {
	limit := 10 * time.Minute
	if d, ok := ctx.Deadline(); ok {
		limit = time.Until(d).Round(time.Second)
	}
	h.o.clock = h.o.clock.Add(limit)
	h.spent[step] += limit
}

func (h hungThreads) PlaceOf(ctx context.Context, thread string) (bb.Place, error) {
	h.hang(ctx, "place")
	return h.fakeThreads.PlaceOf(ctx, thread)
}

func (h hungThreads) Spawn(ctx context.Context, r bb.SpawnRequest) (string, error) {
	h.hang(ctx, "spawn")
	return h.fakeThreads.Spawn(ctx, r)
}

func (h hungThreads) FindByTitle(ctx context.Context, p bb.Place, title string) ([]string, error) {
	h.hang(ctx, "find")
	return h.fakeThreads.FindByTitle(ctx, p, title)
}

func TestNewThreadStepsFitTheCheckTimeLimit(t *testing.T) {
	for _, found := range []bool{true, false} {
		t.Run(fmt.Sprintf("found=%t", found), func(t *testing.T) {
			o := newOutage(t, 2)
			o.cfg.Loop.TickTimeout = config.Duration{Duration: config.MinTickTimeout}
			o.cfg.FallbackSet.Probe.Timeout = config.Duration{Duration: 30 * time.Second}
			o.cfg.FallbackSet.Redundancy.MinHealthy = 1
			o.cfg.Loop.Progress.Repositories = []string{"/example/project"}
			o.cfg.Loop.Yield = &config.Yield{BusyCommand: []string{"x"}}
			o.cfg.FallbackSet.Candidates[0].BB = &config.BB{NewThread: true}
			o.cfg.Loop.Limits.MaxNewThreads = config.DefaultMaxNewThreads
			o.probeUp["fallback-1"], o.probeUp["fallback-2"] = true, true
			f := &fakeThreads{t: t, place: bb.Place{Project: "proj_example", Environment: "env_example"}, titles: map[string][]string{},
				spawnErr: bb.ErrSpawnUncertain, createdAnyway: true, unlisted: !found}
			h := hungThreads{f, o, map[string]time.Duration{}}
			o.threads = h
			p := o.primary(decide.Observation{State: decide.Idle})
			limit := config.MinTickTimeout + config.TickTail
			if r, _ := o.next(t, 1); r.Redundancy == nil || !r.Redundancy.Meets {
				t.Fatalf("first check: %+v", r)
			}
			p.obs = decide.Observation{State: decide.Error, ErrorClass: decide.ErrRateLimit}
			o.yieldTime, o.observeTime, o.fingerprintTime = 10*time.Second, observeTimeout-minProbeTime, state.FingerprintTimeout
			r, took := o.next(t, 2)
			if len(f.spawned) != 1 || h.spent["place"] != newThreadPlaceTime || h.spent["spawn"] != newThreadSpawnTime || h.spent["find"] != newThreadFindTime ||
				newThreadPlaceTime+newThreadSpawnTime+newThreadFindTime > reserveSend {
				t.Fatalf("spawns=%d spent=%v result=%+v handoff=%+v took=%s", len(f.spawned), h.spent, r, r.Handoff, took)
			}
			if want := map[bool]string{true: "handoff", false: "await_user"}[found]; r.Action != want || took > limit {
				t.Fatalf("creating: %+v took %s of %s", r, took, limit)
			}
			if found {
				return
			}
			control.Update(o.dir, func(c *control.File) { c.AwaitingUser = false })
			if r, took := o.next(t, 3); r.Action != "await_user" || took > limit || len(f.spawned) != 1 {
				t.Fatalf("held again: %+v took %s", r, took)
			}
			f.titles[f.spawned[0].Title] = []string{"thr_created_1"}
			o.sendTime, o.activateTime, o.observeTime = 30*time.Second, 30*time.Second, observeTimeout-newThreadFindTime
			control.Update(o.dir, func(c *control.File) { c.AwaitingUser = false })
			h.spent["find"] = 0
			r, took = o.next(t, 4)
			if r.Handoff == nil || !r.Handoff.Reconciled || took > limit || h.spent["find"] != newThreadFindTime || o.observeLimit != observeTimeout-newThreadFindTime {
				t.Fatalf("reconciled: %+v took %s of %s (find %s, observation %s)", r, took, limit, h.spent["find"], o.observeLimit)
			}
		})
	}
}

func TestRefusalIsCheckedAgainstTheListingBeforeTheRefund(t *testing.T) {
	w, _, f := newThreadWorld(t)
	f.spawnErr, f.createdAnyway = bb.ErrSpawnRefused, true
	res := mustThreadTick(t, w, f, t0)
	st, _ := state.Load(w.dir)
	if res.Action != "handoff" || res.Target != "claude-other" || res.Handoff.NewThread != "thr_created_1" || st.NewThreadsCreated != 1 || !st.LastNewThreadAt.Equal(t0) || sentTo(w, "codex-main") != 0 {
		t.Fatalf("created despite the refusal: %+v state=%+v", res, st)
	}
	for name, setup := range map[string]func(*fakeThreads){
		"BB cannot be asked": func(f *fakeThreads) { f.listErr = errors.New("listing unavailable") },
		"two threads carry the title": func(f *fakeThreads) {
			f.createdAnyway = true
			f.extra = "thr_unrelated_copy"
		},
	} {
		t.Run(name, func(t *testing.T) {
			w, _, f := newThreadWorld(t)
			f.spawnErr = bb.ErrSpawnRefused
			setup(f)
			res := mustThreadTick(t, w, f, t0)
			st, _ := state.Load(w.dir)
			if res.Action != "await_user" || st.NewThreadsCreated != 1 || st.NewThreadIntent == nil || len(f.spawned) != 1 || sentTo(w, "codex-main") != 0 || st.Target() != state.Primary {
				t.Fatalf("%+v state=%+v", res, st)
			}
		})
	}
}

func TestMissingBBHoldsWithItsOwnMessage(t *testing.T) {
	w, _, f := newThreadWorld(t)
	f.spawnErr, f.listErr = bb.ErrSpawnNotStarted, errors.New("bb could not be started")
	res := mustThreadTick(t, w, f, t0)
	st, _ := state.Load(w.dir)
	ctl, _ := control.Load(w.dir)
	if res.Action != "await_user" || st.NewThreadsCreated != 1 || st.NewThreadIntent == nil || !st.NewThreadIntent.NotStarted || sentTo(w, "codex-main") != 0 {
		t.Fatalf("%+v state=%+v", res, st)
	}
	for _, want := range []string{"could not start the bb CLI", "most likely no thread was created", "bb.cli", "--discard-pending-thread", f.spawned[0].Title} {
		if !strings.Contains(ctl.Note, want) {
			t.Errorf("hold note missing %q: %s", want, ctl.Note)
		}
	}
	if strings.Contains(ctl.Note, "cannot tell whether it exists") {
		t.Errorf("hold note: %s", ctl.Note)
	}
	f.spawnErr, f.listErr = nil, nil
	control.Update(w.dir, func(c *control.File) { c.AwaitingUser = false })
	res = mustThreadTick(t, w, f, t0.Add(2*time.Hour))
	if ctl, _ := control.Load(w.dir); res.Action != "await_user" || len(f.spawned) != 1 || !strings.Contains(ctl.Note, "could not start the bb CLI") {
		t.Fatalf("%+v note=%s", res, ctl.Note)
	}
}

func TestUsefulContinuationTitleSurvivesUncertainCreation(t *testing.T) {
	w, _, f := newThreadWorld(t)
	f.taskTitle, f.crash = "Repair the example index", true
	crashes(t, w, func() { threadTick(t, w, f, t0, nil) })
	st, err := state.Load(w.dir)
	if err != nil || st.NewThreadIntent == nil {
		t.Fatalf("intent missing: %v", err)
	}
	title := st.NewThreadIntent.Title
	if !strings.HasPrefix(title, "Repair the example index · continued ") || title != f.spawned[0].Title {
		t.Fatalf("intent/spawn mismatch %q %+v", title, f.spawned)
	}
	f.crash, f.taskTitle = false, "Renamed source"
	res := mustThreadTick(t, w, f, t0.Add(time.Minute))
	if res.Handoff == nil || !res.Handoff.Reconciled || len(f.spawned) != 1 || len(f.nameCalls) != 1 {
		t.Fatalf("recovery %+v naming %v", res, f.nameCalls)
	}
	st, _ = state.Load(w.dir)
	if st.NewThreads["claude-other"].Title != title {
		t.Fatal("recovery changed the saved title")
	}
	mustThreadTick(t, w, f, t0.Add(2*time.Minute))
	if len(f.nameCalls) != 1 {
		t.Fatal("ordinary check attempted naming")
	}
}

func TestAnIdleUsageLimitWithRunningChildrenWaitsAndCreatesNoThread(t *testing.T) {
	w, p, f := newThreadWorld(t)
	p.obs = decide.Observation{State: decide.Error, ErrorClass: decide.ErrRateLimit, IdleUsageLimit: true, ResetsAt: t0.Add(3 * time.Hour), ActiveChildren: 1}
	res := mustThreadTick(t, w, f, t0)
	if res.Action != string(decide.None) || !strings.Contains(res.Reason, "child work running") || res.Target != state.Primary {
		t.Fatalf("%+v", res)
	}
	st, _ := state.Load(w.dir)
	if len(f.spawned) != 0 || st.NewThreadsCreated != 0 || st.NewThreadIntent != nil || st.Handoffs != 0 || len(p.sent) != 0 {
		t.Fatalf("spawned=%d state=%+v sent=%d", len(f.spawned), st, len(p.sent))
	}
	p.obs.ActiveChildren = 0
	if res := mustThreadTick(t, w, f, t0.Add(time.Minute)); res.Action != string(decide.Handoff) {
		t.Fatalf("once the children finish the limit applies: %+v", res)
	}
}

func TestANewThreadHandoffKeepsTheLoopIDAndNamesNoProvider(t *testing.T) {
	w, _, f := newThreadWorld(t)
	name, dir := w.cfg.Loop.Name, w.cfg.Loop.StateDir
	res := mustThreadTick(t, w, f, t0)
	if res.Action != "handoff" || len(f.spawned) != 1 || f.spawned[0].Provider != "claude-code" {
		t.Fatalf("%+v spawned=%+v", res, f.spawned)
	}
	if w.cfg.Loop.Name != name || w.cfg.Loop.StateDir != dir {
		t.Fatalf("the loop became %q in %q", w.cfg.Loop.Name, w.cfg.Loop.StateDir)
	}
	if st, err := state.Load(w.dir); err != nil || st.Target() != "claude-other" {
		t.Fatalf("the loop's own state folder does not hold the handoff: %v", err)
	}
	title := f.spawned[0].Title
	if !strings.HasPrefix(title, name+" · continued ") || strings.Contains(strings.ToLower(title), "claude") || strings.Contains(title, "example-model") {
		t.Fatalf("title %q", title)
	}
}

func TestAHandoffNamesTheNewThreadAfterTheLoopAndItsNewProvider(t *testing.T) {
	for _, tc := range []struct {
		name, set, source, taskTitle, want string
		reads                              int
	}{
		{"a coordinator's set name", "Example Notes · Coordinator 2 (Codex)", state.DisplayNameSet, "Unrelated title", "Example Notes · Coordinator 2 (Claude Code) · continued ", 0},
		{"an inherited name", "Example Notes · Coordinator (Codex)", state.DisplayNameInherited, "Unrelated title", "Example Notes · Coordinator (Claude Code) · continued ", 0},
		{"a name of older provenance", "Example Notes · index", "legacy_unknown", "Unrelated title", "Example Notes · index · continued ", 0},
		{"another loop's set name", "Example Notes · index (Codex)", state.DisplayNameSet, "", "Example Notes · index · continued ", 0},
		{"a coordinator named by its thread", "", "", "Example Notes · Coordinator (Codex)", "Example Notes · Coordinator (Claude Code) · continued ", 1},
		{"no name anywhere", "", "", "", "example-loop · continued ", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, _, f := newThreadWorld(t)
			f.taskTitle = tc.taskTitle
			if tc.set != "" {
				b, err := json.Marshal(state.DisplayName{Version: 1, Name: tc.set, Source: tc.source, At: t0})
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(w.dir, state.DisplayNameName), b, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			res := mustThreadTick(t, w, f, t0)
			if res.Action != "handoff" || len(f.spawned) != 1 || f.spawned[0].Provider != "claude-code" {
				t.Fatalf("%+v spawned=%+v", res, f.spawned)
			}
			title := f.spawned[0].Title
			if token, ok := strings.CutPrefix(title, tc.want); !ok || len(token) != 8 {
				t.Fatalf("title %q, want %q and a token", title, tc.want)
			}
			if len(f.nameCalls) != tc.reads {
				t.Fatalf("title reads %v", f.nameCalls)
			}
		})
	}
}
