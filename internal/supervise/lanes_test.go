package supervise

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/report"
	"github.com/looptender/looptender/internal/rungraph"
	"github.com/looptender/looptender/internal/session"
	"github.com/looptender/looptender/internal/state"
)

type laneAdapter struct {
	*fakeAdapter
	facts     map[string]decide.LaneFacts
	answer    func(id string) (adapter.TurnRetry, error)
	inspected []string
	retried   []string
	onInspect func()
	forgotten int
}

var retryable = decide.LaneFacts{Verified: true, Errored: true, InputKnown: true, ClassKnown: true, Class: decide.ErrNetwork}

func (l *laneAdapter) InspectLane(_ context.Context, id string) decide.LaneFacts {
	l.inspected = append(l.inspected, id)
	if l.onInspect != nil {
		l.onInspect()
	}
	if f, ok := l.facts[id]; ok {
		return f
	}
	return retryable
}

func (l *laneAdapter) ForgetLanes() { l.forgotten++ }

func (l *laneAdapter) RetryLane(_ context.Context, id string) (adapter.TurnRetry, error) {
	l.retried = append(l.retried, id)
	if l.answer != nil {
		return l.answer(id)
	}
	return adapter.TurnRetry{Outcome: adapter.TurnRetried, Attempt: 2}, nil
}

type laneWorld struct {
	*world
	a      *laneAdapter
	online func(context.Context) bool
	clock  func() time.Time
	dryRun bool
}

func laneIDs(n int) []string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = fmt.Sprintf("thr_lane_%02d", i)
	}
	return ids
}

func newLaneWorld(t *testing.T) *laneWorld {
	t.Helper()
	w := newWorld(t, true, false)
	w.cfg.Loop.Errors.MaxReprompts = 3
	w.cfg.Loop.Report = &config.Report{Events: []string{"all"}}
	w.cfg.Loop.Agent.BB.Children = &config.BBChildren{RetryErrored: true}
	w.cfg.Loop.Limits.MaxSends = 1000
	f := w.primary(decide.Observation{State: decide.Active})
	return &laneWorld{world: w, a: &laneAdapter{fakeAdapter: f, facts: map[string]decide.LaneFacts{}}}
}

func (w *laneWorld) tick(t *testing.T, at time.Time) Result {
	t.Helper()
	opts := w.opts(at)
	inner := opts.NewAdapter
	opts.NewAdapter = func(a config.Agent, dir, target string) (adapter.Adapter, error) {
		if target == state.Primary {
			return w.a, nil
		}
		return inner(a, dir, target)
	}
	opts.Online, opts.DryRun = w.online, w.dryRun
	if w.clock != nil {
		opts.Clock = w.clock
	}
	res, err := Tick(context.Background(), w.cfg, opts)
	if err != nil {
		t.Fatalf("tick: %v", err)
	}
	return res
}

func (w *laneWorld) working(t *testing.T, at time.Time, ids ...string) {
	t.Helper()
	w.a.obs.ActiveChildren, w.a.obs.ActiveChildIDs, w.a.obs.ErroredChildren = len(ids), ids, nil
	w.tick(t, at)
}

func (w *laneWorld) failed(ids ...string) {
	w.a.obs.ActiveChildren, w.a.obs.ActiveChildIDs, w.a.obs.ErroredChildren = 0, nil, ids
}

func (w *laneWorld) lanes(t *testing.T) *state.LaneRecovery {
	t.Helper()
	return savedState(t, w.dir).Lanes
}

func (w *laneWorld) laneReports() []report.Event {
	var out []report.Event
	for _, e := range w.reports {
		if e.Type == laneRecoveryEvent {
			out = append(out, e)
		}
	}
	return out
}

func TestLaneRecoveryIsOffUnlessConfigured(t *testing.T) {
	for _, children := range []*config.BBChildren{nil, {}, {MaxPerCheck: 5, MaxPerEpisode: 20}} {
		w := newLaneWorld(t)
		w.cfg.Loop.Agent.BB.Children = children
		ids := laneIDs(3)
		w.working(t, t0, ids...)
		w.failed(ids...)
		res := w.tick(t, t0.Add(time.Minute))
		if len(w.a.inspected)+len(w.a.retried) != 0 || res.Lanes != nil || w.lanes(t) != nil || res.ErroredChildren != 3 {
			t.Fatalf("%+v: %v %v %+v", children, w.a.inspected, w.a.retried, res.Lanes)
		}
		sendsUsed(t, w.world, 0)
		if g, _ := rungraph.Load(w.dir); len(g.Attempts) != 0 || w.a.forgotten != 0 {
			t.Fatalf("%+v: graph attempts %+v, forgotten %d", children, g.Attempts, w.a.forgotten)
		}
		if kept := everythingKept(t, w.world); strings.Contains(kept, "child_retry") {
			t.Fatalf("%+v: lane work was recorded with the option off", children)
		}
	}
	w := newLaneWorld(t)
	ids := laneIDs(2)
	w.working(t, t0, ids...)
	w.failed(ids...)
	if res := w.tick(t, t0.Add(time.Minute)); res.Lanes == nil || res.Lanes.Retried != 2 || w.lanes(t) == nil {
		t.Fatalf("%+v", res.Lanes)
	}
	w.cfg.Loop.Agent.BB.Children.RetryErrored = false
	if res := w.tick(t, t0.Add(20*time.Minute)); res.Lanes != nil || w.lanes(t) != nil || len(w.a.retried) != 2 || w.a.forgotten != 1 {
		t.Fatalf("switched off: %+v %+v forgotten=%d", res.Lanes, w.lanes(t), w.a.forgotten)
	}
	w.tick(t, t0.Add(21*time.Minute))
	if w.a.forgotten != 1 {
		t.Fatal("the adapter was told to forget on every check")
	}
}

func TestLaneMustHaveBeenSeenWorkingFirst(t *testing.T) {
	w := newLaneWorld(t)
	w.cfg.Loop.Agent.BB.Children = nil
	ids := laneIDs(3)
	w.working(t, t0, ids...)
	w.failed(ids...)
	w.tick(t, t0.Add(time.Minute))
	w.cfg.Loop.Agent.BB.Children = &config.BBChildren{RetryErrored: true}
	for i := 2; i < 30; i += 11 {
		if res := w.tick(t, t0.Add(time.Duration(i)*time.Minute)); res.Lanes != nil || len(w.a.inspected) != 0 {
			t.Fatalf("a lane never seen working was touched: %+v %v", res.Lanes, w.a.inspected)
		}
	}
	w.working(t, t0.Add(40*time.Minute), ids[1])
	w.failed(ids...)
	res := w.tick(t, t0.Add(41*time.Minute))
	if res.Lanes == nil || res.Lanes.Retried != 1 || strings.Join(w.a.retried, ",") != ids[1] {
		t.Fatalf("%+v %v", res.Lanes, w.a.retried)
	}
	w.a.obs.ErroredChildren = ids[:1]
	w.tick(t, t0.Add(42*time.Minute))
	if _, kept := w.lanes(t).SeenActive[laneName(t, w.world, ids[1])]; kept {
		t.Fatal("a lane no longer listed is still remembered as seen working")
	}
}

func TestLaneRetriesAreBoundedPerCheckPerLaneAndReportedOnce(t *testing.T) {
	w := newLaneWorld(t)
	ids := laneIDs(6)
	w.working(t, t0, ids...)
	w.failed(ids...)
	m := time.Minute
	for _, step := range []struct {
		at             time.Duration
		retried, total int
		givenUp        int
	}{
		{1 * m, 5, 5, 0},
		{2 * m, 1, 6, 0},
		{3 * m, 0, 6, 0},
		{10 * m, 0, 6, 0},
		{11 * m, 5, 11, 0},
		{12 * m, 1, 12, 0},
		{21 * m, 5, 17, 0},
		{22 * m, 1, 18, 0},
		{31 * m, 0, 18, 5},
		{32 * m, 0, 18, 1},
		{45 * m, 0, 18, 0},
		{24 * 60 * m, 0, 18, 0},
	} {
		res := w.tick(t, t0.Add(step.at))
		got := state.LaneCheck{}
		if res.Lanes != nil {
			got = *res.Lanes
		}
		if got.Retried != step.retried || got.GivenUp != step.givenUp || len(w.a.retried) != step.total {
			t.Fatalf("at %s: %+v, %d retries in all", step.at, got, len(w.a.retried))
		}
		if res.Action != "none" || res.State != "active" {
			t.Fatalf("at %s: lane work changed the decision: %+v", step.at, res)
		}
	}
	perLane := map[string]int{}
	for _, id := range w.a.retried {
		perLane[id]++
	}
	for _, id := range ids {
		if perLane[id] != 3 {
			t.Fatalf("%s was retried %d times", id, perLane[id])
		}
	}
	reports := w.laneReports()
	if len(reports) != 2 {
		t.Fatal(w.reportTypes())
	}
	e := reports[1]
	if e.Data["givenUp"] != 6 || e.Data["rateLimited"] != 0 || e.Data["authFailed"] != 0 || !strings.Contains(e.Text, "6 direct child thread(s) of the supervised thread were given up (a lane gets at most 3 retries, and one failure at most 20 across all lanes)") || !strings.Contains(e.Text, "has not messaged, stopped or created any child thread") {
		t.Fatalf("%+v", e)
	}
	sendsUsed(t, w.world, 18)
	if len(w.a.sent) != 0 || w.a.stopped != 0 {
		t.Fatalf("sent=%v stopped=%d", w.a.sent, w.a.stopped)
	}
	if ctl, _ := control.Load(w.dir); ctl.AwaitingUser {
		t.Fatal("giving lanes up raised a hold")
	}
	if kept := everythingKept(t, w.world); strings.Contains(kept, "thr_lane_") {
		t.Fatal("a lane ID was kept or reported")
	}
	j, err := incident.Load(w.dir)
	if err != nil {
		t.Fatal(err)
	}
	retried, givenUp := 0, 0
	for _, r := range j.Records {
		retried, givenUp = retried+r.Lanes.Retried, givenUp+r.Lanes.GivenUp
	}
	if retried != 18 || givenUp != 6 {
		t.Fatalf("history: %d retried, %d given up", retried, givenUp)
	}
	l := w.lanes(t)
	if l.EpisodeRetries != 0 || len(l.Retries) != 6 {
		t.Fatalf("%+v", l)
	}
	for h, r := range l.Retries {
		if !r.GivenUp || !r.Reported || r.Attempts != 3 {
			t.Fatalf("%s: %+v", h, r)
		}
	}
	g, availability := rungraph.Load(w.dir)
	laneSends := 0
	for _, a := range g.Attempts {
		if a.Action == "child_retry" && a.Mode == "turn_retry" && a.Target == state.Primary {
			laneSends++
		}
	}
	if availability != rungraph.Available || laneSends != 18 {
		t.Fatalf("graph %s: %d lane sends", availability, laneSends)
	}
}

func TestLaneRetriesAreBoundedPerEpisode(t *testing.T) {
	w := newLaneWorld(t)
	w.cfg.Loop.Agent.BB.Children.MaxPerCheck = 20
	ids := laneIDs(40)
	w.working(t, t0, ids...)
	w.failed(ids...)
	for i := 1; i <= 60; i += 3 {
		w.tick(t, t0.Add(time.Duration(i)*time.Minute))
	}
	if len(w.a.retried) != 20 {
		t.Fatalf("%d retries in one episode", len(w.a.retried))
	}
	reports := w.laneReports()
	if len(reports) == 0 || len(reports) > laneMaxReports || reports[len(reports)-1].Data["givenUp"] != 40 {
		t.Fatalf("%d reports: %+v", len(reports), reports)
	}
	w.working(t, t0.Add(2*time.Hour), ids...)
	w.working(t, t0.Add(3*time.Hour+time.Minute), ids...)
	w.failed(ids[:2]...)
	if res := w.tick(t, t0.Add(3*time.Hour+2*time.Minute)); res.Lanes == nil || res.Lanes.Retried != 2 {
		t.Fatalf("%+v", res.Lanes)
	}
}

func TestLaneThatFailsAgainSpendsTheSameAttempts(t *testing.T) {
	w := newLaneWorld(t)
	id := laneIDs(1)
	w.working(t, t0, id...)
	for i := 0; i < 8; i++ {
		at := t0.Add(time.Duration(i*22+1) * time.Minute)
		w.failed(id...)
		w.tick(t, at)
		w.working(t, at.Add(11*time.Minute), id...)
	}
	if len(w.a.retried) != 3 {
		t.Fatalf("%d retries of a lane that keeps failing", len(w.a.retried))
	}
}

func TestLanesAreDeferredWhenTheCheckIsShortOfTime(t *testing.T) {
	w := newLaneWorld(t)
	ids := laneIDs(12)
	w.working(t, t0, ids...)
	w.failed(ids...)
	wall := t0
	w.clock = func() time.Time { return wall }
	w.a.onInspect = func() { wall = wall.Add(40 * time.Second) }
	res := w.tick(t, t0.Add(time.Minute))
	if res.Lanes == nil || res.Lanes.Retried == 0 || res.Lanes.Deferred == 0 || res.Lanes.Retried+res.Lanes.Deferred != 5 {
		t.Fatalf("%+v", res.Lanes)
	}
	first := append([]string{}, w.a.retried...)
	deferred := w.lanes(t).Deferred
	if len(deferred) != res.Lanes.Deferred {
		t.Fatalf("%v", deferred)
	}
	if j, _ := incident.Load(w.dir); j.Records[len(j.Records)-1].Lanes.Deferred != res.Lanes.Deferred {
		t.Fatalf("%+v", j.Records[len(j.Records)-1].Lanes)
	}
	wall = t0.Add(time.Hour)
	w.a.onInspect = nil
	res = w.tick(t, t0.Add(2*time.Minute))
	next := w.a.retried[len(first):]
	if res.Lanes.Retried != 5 || res.Lanes.Deferred != 0 || len(next) != 5 {
		t.Fatalf("%+v %v", res.Lanes, next)
	}
	name := func(id string) string { return laneName(t, w.world, id) }
	for i, h := range deferred {
		if name(next[i]) != h {
			t.Fatalf("deferred lanes were not taken first: %v then %v", deferred, next)
		}
	}
	w2 := newLaneWorld(t)
	w2.working(t, t0, ids...)
	w2.failed(ids...)
	wall = t0.Add(2 * time.Hour)
	w2.clock = func() time.Time { return wall }
	w2.a.onInspect = func() { wall = wall.Add(10 * time.Minute) }
	if res := w2.tick(t, t0.Add(time.Minute)); len(w2.a.inspected) != 1 || res.Lanes == nil || res.Lanes.Deferred != 4 {
		t.Fatalf("%+v %v", res.Lanes, w2.a.inspected)
	}
}

func TestLanesWaitOutAnOutageOfAnyLength(t *testing.T) {
	for _, outage := range []time.Duration{20 * time.Minute, 4 * time.Hour, 3 * 24 * time.Hour, 21 * 24 * time.Hour} {
		w := newLaneWorld(t)
		ids := laneIDs(3)
		w.working(t, t0, ids...)
		w.failed(ids...)
		online := false
		w.online = func(context.Context) bool { return online }
		step := outage / 12
		for at := time.Minute; at < outage; at += step {
			res := w.tick(t, t0.Add(at))
			if len(w.a.inspected)+len(w.a.retried) != 0 || res.Lanes == nil || res.Lanes.Waiting != "network" || res.Lanes.Retried != 0 {
				t.Fatalf("%s offline, at %s: %+v %v", outage, at, res.Lanes, w.a.inspected)
			}
		}
		sendsUsed(t, w.world, 0)
		if l := w.lanes(t); l.EpisodeRetries != 0 || len(l.Retries) != 0 {
			t.Fatalf("%s: counted while offline: %+v", outage, l)
		}
		online = true
		res := w.tick(t, t0.Add(outage))
		if res.Lanes == nil || res.Lanes.Retried != 3 || res.Lanes.Waiting != "" || strings.Join(w.a.retried, ",") != strings.Join(ids, ",") && len(w.a.retried) != 3 {
			t.Fatalf("%s: first check online: %+v %v", outage, res.Lanes, w.a.retried)
		}
		sendsUsed(t, w.world, 3)
		res = w.tick(t, t0.Add(outage+time.Minute))
		if len(w.a.retried) != 3 || res.Lanes != nil {
			t.Fatalf("%s: retried again a minute later: %v %+v", outage, w.a.retried, res.Lanes)
		}
		if ctl, _ := control.Load(w.dir); ctl.AwaitingUser || len(w.laneReports()) != 0 {
			t.Fatalf("%s: hold=%v reports=%s", outage, ctl.AwaitingUser, w.reportTypes())
		}
	}
}

func TestLaneWithNothingToRetryIsLeftAlone(t *testing.T) {
	w := newLaneWorld(t)
	id := laneIDs(1)
	w.working(t, t0, id...)
	w.failed(id...)
	for i, outcome := range []adapter.TurnRetryOutcome{adapter.TurnRetryNothing, adapter.TurnRetryAlreadyQueued} {
		w.a.answer = func(string) (adapter.TurnRetry, error) { return adapter.TurnRetry{Outcome: outcome}, nil }
		at := t0.Add(time.Duration(i*11+1) * time.Minute)
		res := w.tick(t, at)
		if again := w.tick(t, at.Add(9*time.Minute)); again.Lanes != nil || len(w.a.retried) != i+1 {
			t.Fatalf("%s: asked again inside the spacing: %+v", outcome, again.Lanes)
		}
		if res.Lanes == nil || res.Lanes.Retried != 0 || res.Lanes.NotRetried[string(outcome)] != 1 {
			t.Fatalf("%s: %+v", outcome, res.Lanes)
		}
	}
	sendsUsed(t, w.world, 0)
	if l := w.lanes(t); l.EpisodeRetries != 0 || len(w.a.sent) != 0 || len(w.laneReports()) != 0 {
		t.Fatalf("%+v sent=%v reports=%s", l, w.a.sent, w.reportTypes())
	}
	w.a.answer = func(string) (adapter.TurnRetry, error) { return adapter.TurnRetry{}, fmt.Errorf("exit status 1") }
	res := w.tick(t, t0.Add(30*time.Minute))
	if res.Lanes.NotRetried[turnRetryRefused] != 1 || w.lanes(t).EpisodeRetries != 1 {
		t.Fatalf("%+v", res.Lanes)
	}
	sendsUsed(t, w.world, 1)
	w2 := newLaneWorld(t)
	ids := laneIDs(4)
	w2.working(t, t0, ids...)
	w2.failed(ids...)
	w2.a.answer = func(string) (adapter.TurnRetry, error) {
		return adapter.TurnRetry{}, adapter.ErrUnsupported{Op: "retry"}
	}
	if res := w2.tick(t, t0.Add(time.Minute)); len(w2.a.retried) != 1 || res.Lanes.NotRetried[turnRetryUnsupported] != 1 {
		t.Fatalf("%+v %v", res.Lanes, w2.a.retried)
	}
	sendsUsed(t, w2.world, 0)
}

func TestOnlyALaneWithEveryFactEstablishedIsRetried(t *testing.T) {
	w := newLaneWorld(t)
	ids := laneIDs(10)
	w.working(t, t0, ids...)
	w.failed(ids...)
	w.cfg.Loop.Agent.BB.Children.MaxPerCheck = 20
	f := retryable
	set := func(i int, change func(f *decide.LaneFacts)) {
		c := f
		change(&c)
		w.a.facts[ids[i]] = c
	}
	set(1, func(f *decide.LaneFacts) { f.InputKnown = false })
	set(2, func(f *decide.LaneFacts) { f.Class = decide.ErrRateLimit })
	set(3, func(f *decide.LaneFacts) { f.Class = decide.ErrAuth })
	set(4, func(f *decide.LaneFacts) { f.Queued = 1 })
	set(5, func(f *decide.LaneFacts) { f.Retrying = true })
	set(6, func(f *decide.LaneFacts) { f.ClassKnown = false })
	set(7, func(f *decide.LaneFacts) { f.Verified = false })
	set(8, func(f *decide.LaneFacts) { f.Class = decide.ErrRestricted })
	set(9, func(f *decide.LaneFacts) { f.Class = decide.ErrRestricted })
	res := w.tick(t, t0.Add(time.Minute))
	if strings.Join(w.a.retried, ",") != ids[0] || res.Lanes.Retried != 1 {
		t.Fatalf("retried %v: %+v", w.a.retried, res.Lanes)
	}
	want := map[string]int{"waiting_on_person": 1, "rate_limit": 1, "auth": 1, "declined": 2, "queued": 1, "provider_retrying": 1, "unknown": 1, "unverified": 1}
	for k, n := range want {
		if res.Lanes.NotRetried[k] != n {
			t.Fatalf("%s: %+v", k, res.Lanes.NotRetried)
		}
	}
	if len(w.laneReports()) != 1 {
		t.Fatal(w.reportTypes())
	}
	e := w.laneReports()[0]
	if e.Data["rateLimited"] != 1 || e.Data["authFailed"] != 1 || e.Data["declined"] != 2 || e.Data["givenUp"] != 0 || e.Data["retried"] != 1 || !strings.Contains(e.Text, "1 were not retried because they are rate limited, 1 because they need a login and 2 because the provider restricted them") {
		t.Fatalf("%+v", e)
	}
	for i := 2; i < 200; i += 11 {
		w.tick(t, t0.Add(time.Duration(i)*time.Minute))
	}
	for _, id := range w.a.retried {
		if id != ids[0] {
			t.Fatalf("%s was retried", id)
		}
	}
	if len(w.laneReports()) != 2 {
		t.Fatal(w.reportTypes())
	}
	if kept := everythingKept(t, w.world); strings.Contains(kept, "thr_lane_") {
		t.Fatal("a lane ID was kept or reported")
	}
}

func TestStopPauseHoldsAndDryRunWinOverLaneRecovery(t *testing.T) {
	for name, block := range map[string]func(w *laneWorld){
		"stop":     func(w *laneWorld) { control.Update(w.dir, func(f *control.File) { f.Stop = true }) },
		"pause":    func(w *laneWorld) { control.Update(w.dir, func(f *control.File) { f.Paused = true }) },
		"hold":     func(w *laneWorld) { control.Update(w.dir, func(f *control.File) { f.AwaitingUser = true }) },
		"disabled": func(w *laneWorld) { control.Update(w.dir, func(f *control.File) { f.Enabled = false }) },
		"complete": func(w *laneWorld) { control.Update(w.dir, func(f *control.File) { f.Completed = true }) },
		"dry run":  func(w *laneWorld) { w.dryRun = true },
		"outside the window": func(w *laneWorld) {
			w.cfg.Loop.Window = &config.Window{TZ: "UTC", Days: map[string][]string{"Sat": {"01:00", "02:00"}}}
		},
		"a hold raised on this check": func(w *laneWorld) {
			w.a.obs.State, w.a.obs.ErrorClass = decide.Error, decide.ErrAuth
		},
		"the session is waiting on a person": func(w *laneWorld) { w.a.obs.AwaitingInput = true },
		"a lane is waiting on a person": func(w *laneWorld) {
			w.a.obs.AwaitingChildren = []string{"thr_lane_00"}
		},
		"the session is gone":            func(w *laneWorld) { w.a.obs.Gone = true },
		"the session is stopping":        func(w *laneWorld) { w.a.obs.State = decide.Stopping },
		"the session's state is unknown": func(w *laneWorld) { w.a.obs.State = decide.Unknown },
	} {
		w := newLaneWorld(t)
		ids := laneIDs(3)
		w.working(t, t0, ids...)
		w.failed(ids...)
		block(w)
		for i := 1; i < 40; i += 12 {
			w.tick(t, t0.Add(time.Duration(i)*time.Minute))
		}
		if len(w.a.inspected)+len(w.a.retried) != 0 {
			t.Errorf("%s: inspected %v, retried %v", name, w.a.inspected, w.a.retried)
		}
		used, _ := state.LoadSends(w.dir)
		if name != "a lane is waiting on a person" && name != "a hold raised on this check" && used != 0 {
			t.Errorf("%s: %d sends used", name, used)
		}
	}
}

func TestNoLaneOfTheOldConversationIsRetriedAfterAMove(t *testing.T) {
	w := newLaneWorld(t)
	fb := newWorld(t, true, true)
	w.cfg.FallbackSet = fb.cfg.FallbackSet
	for i := range w.cfg.FallbackSet.Candidates {
		w.cfg.FallbackSet.Candidates[i].Agent.BB.Children = &config.BBChildren{RetryErrored: true}
		w.probeOK[w.cfg.FallbackSet.Candidates[i].ID] = true
	}
	ids := laneIDs(3)
	w.working(t, t0, ids...)
	w.failed(ids...)
	w.a.obs.State, w.a.obs.ErrorClass = decide.Error, decide.ErrRateLimit
	res := w.tick(t, t0.Add(time.Minute))
	if res.Action != "handoff" || res.Handoff == nil || res.Handoff.To == "" {
		t.Fatalf("%+v", res)
	}
	if len(w.a.inspected)+len(w.a.retried) != 0 || w.lanes(t) != nil {
		t.Fatalf("the moving check touched lanes: %v %v %+v", w.a.inspected, w.a.retried, w.lanes(t))
	}
	for i := 2; i < 60; i += 11 {
		res := w.tick(t, t0.Add(time.Duration(i)*time.Minute))
		if res.Target == state.Primary || res.Lanes != nil {
			t.Fatalf("%+v", res)
		}
	}
	if len(w.a.inspected)+len(w.a.retried) != 0 {
		t.Fatalf("a lane of the old conversation was touched: %v %v", w.a.inspected, w.a.retried)
	}
}

func TestLanesWaitingTheirTurnAreNotHandedToTheSession(t *testing.T) {
	w := newLaneWorld(t)
	ids := laneIDs(10)
	w.working(t, t0, ids...)
	w.failed(ids...)
	w.a.obs.State = decide.Idle
	for i, total := range []int{5, 10} {
		res := w.tick(t, t0.Add(time.Duration(i+1)*time.Minute))
		if res.Action != "wake" || res.ChildErrorNote || len(w.a.retried) != total || w.a.sent[i] != "keep going" {
			t.Fatalf("check %d: %+v retried=%d sent=%q", i, res, len(w.a.retried), w.a.sent[i])
		}
	}
	w = newLaneWorld(t)
	w.working(t, t0, ids[:2]...)
	w.failed(ids[:2]...)
	w.a.obs.State = decide.Idle
	unread := retryable
	unread.ClassKnown = false
	w.a.facts[ids[0]] = unread
	if res := w.tick(t, t0.Add(time.Minute)); res.ChildErrorNote || len(w.a.retried) != 1 || res.Lanes.NotRetried["unknown"] != 1 {
		t.Fatalf("%+v %+v", res, res.Lanes)
	}
}

func TestNoticeSaysHowManyLanesAreBeingRecovered(t *testing.T) {
	w := newLaneWorld(t)
	w.cfg.Loop.Agent.BB.Children.MaxPerCheck = 20
	ids := laneIDs(7)
	w.working(t, t0, ids...)
	w.failed(ids...)
	w.a.obs.State = decide.Idle
	limited, login := retryable, retryable
	limited.Class, login.Class = decide.ErrRateLimit, decide.ErrAuth
	w.a.facts[ids[2]], w.a.facts[ids[5]] = limited, login
	res := w.tick(t, t0.Add(time.Minute))
	if res.Action != "wake" || !res.ChildErrorNote || res.Lanes.Retried != 5 || len(w.a.sent) != 1 {
		t.Fatalf("%+v", res)
	}
	text := w.a.sent[0]
	for _, want := range []string{"[keepgoing:child-errors count=7 recovering=5]", "keepgoing is recovering 5 of them itself: it asks BB to retry their failed turn, by reference and without sending a message", "The other 2 are yours", "check its current state"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in:\n%s", want, text)
		}
	}
	if strings.Contains(text, "thr_lane_") {
		t.Fatalf("the notice names a lane:\n%s", text)
	}
	sendsUsed(t, w.world, 6)
	if res := w.tick(t, t0.Add(12*time.Minute)); res.ChildErrorNote || len(w.a.retried) != 10 {
		t.Fatalf("%+v", res)
	}
}

func TestLaneRetriesLeaveTheSessionItsSends(t *testing.T) {
	w := newLaneWorld(t)
	w.cfg.Loop.Limits.MaxSends = 6
	ids := laneIDs(4)
	w.working(t, t0, ids...)
	w.failed(ids...)
	res := w.tick(t, t0.Add(time.Minute))
	if len(w.a.retried) != 2 || res.Lanes.Retried != 2 || res.Lanes.NotRetried["send_allowance"] != 1 || len(w.a.inspected) != 2 {
		t.Fatalf("%+v retried=%v inspected=%v", res.Lanes, w.a.retried, w.a.inspected)
	}
	sendsUsed(t, w.world, 2)
	w = newLaneWorld(t)
	w.cfg.Loop.Limits.MaxSends = 10
	w.working(t, t0, ids...)
	for i := 0; i < 8; i++ {
		if _, err := state.Reserve(w.dir, 10, 0, state.SendIntent{At: t0, Action: "wake", Target: state.Primary}); err != nil {
			t.Fatal(err)
		}
	}
	w.failed(ids...)
	w.a.obs.State, w.a.obs.ErrorClass = decide.Error, decide.ErrNetwork
	res = w.tick(t, t0.Add(time.Minute))
	if res.Action != "reprompt" || len(w.a.retried) != 0 || len(w.a.sent) == 0 || !strings.Contains(w.a.sent[0], "keep going") {
		t.Fatalf("%+v retried=%v sent=%q", res, w.a.retried, w.a.sent)
	}
	if ctl, _ := control.Load(w.dir); ctl.AwaitingUser {
		t.Fatal("the loop was held")
	}
	if !strings.Contains(w.a.sent[0], "[keepgoing:child-errors count=4]") {
		t.Fatalf("%q", w.a.sent[0])
	}
}

func TestLaneRecordPersistsAndLegacyStateLoads(t *testing.T) {
	w := newLaneWorld(t)
	legacy := `{"activeTarget":"primary","lastState":"active","reprompts":1}`
	if err := os.WriteFile(filepath.Join(w.dir, "state.json"), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	ids := laneIDs(2)
	w.working(t, t0, ids...)
	st := savedState(t, w.dir)
	if st.Reprompts != 1 || st.Lanes == nil || len(st.Lanes.SeenActive) != 2 {
		t.Fatalf("%+v %+v", st, st.Lanes)
	}
	w.failed(ids...)
	w.tick(t, t0.Add(time.Minute))
	b, err := os.ReadFile(filepath.Join(w.dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var raw struct {
		Lanes struct {
			Retries        map[string]struct{ Attempts int }
			EpisodeRetries int
		}
	}
	if err := json.Unmarshal(b, &raw); err != nil || raw.Lanes.EpisodeRetries != 2 || len(raw.Lanes.Retries) != 2 {
		t.Fatalf("%v %s", err, b)
	}
	for h, r := range raw.Lanes.Retries {
		if len(h) != 24 || r.Attempts != 1 {
			t.Fatalf("%s %+v", h, r)
		}
	}
}

func TestLaneBeingRecoveredIsAnnouncedOnlyWhenGivenUp(t *testing.T) {
	w := newLaneWorld(t)
	ids := laneIDs(2)
	w.working(t, t0, ids...)
	w.failed(ids...)
	w.a.obs.State = decide.Idle
	var noted []int
	for i := 1; i <= 45; i += 11 {
		res := w.tick(t, t0.Add(time.Duration(i)*time.Minute))
		if res.Action != "wake" {
			t.Fatalf("minute %d: %+v", i, res)
		}
		if res.ChildErrorNote {
			noted = append(noted, i)
		}
	}
	if len(w.a.retried) != 6 || len(noted) != 1 || noted[0] != 34 {
		t.Fatalf("retries %d, notices at %v", len(w.a.retried), noted)
	}
	for i, text := range w.a.sent {
		if has := strings.Contains(text, "[keepgoing:child-errors count=2]"); has != (i == 3) {
			t.Fatalf("send %d: %q", i, text)
		}
	}
}

func TestRestrictedLaneIsAnnouncedAtOnceAndNeverRetried(t *testing.T) {
	for _, class := range []decide.ErrorClass{decide.ErrRestricted} {
		w := newLaneWorld(t)
		ids := laneIDs(1)
		w.working(t, t0, ids...)
		w.failed(ids...)
		c := retryable
		c.Class = class
		w.a.facts[ids[0]] = c
		w.a.obs.State = decide.Idle
		res := w.tick(t, t0.Add(time.Minute))
		if !res.ChildErrorNote || res.Lanes.NotRetried["declined"] != 1 {
			t.Fatalf("%s: not announced at once: %+v %+v", class, res, res.Lanes)
		}
		if len(w.a.sent) != 1 || !strings.Contains(w.a.sent[0], "[keepgoing:child-errors count=1]") || strings.Contains(w.a.sent[0], "recovering=") {
			t.Fatalf("%s: %q", class, w.a.sent)
		}
		for minute := 12; minute <= 24*60; minute += 11 {
			w.tick(t, t0.Add(time.Duration(minute)*time.Minute))
		}
		if len(w.a.retried) != 0 {
			t.Fatalf("%s: retried %v", class, w.a.retried)
		}
		reports := w.laneReports()
		if len(reports) != 1 || reports[0].Data["declined"] != 1 {
			t.Fatalf("%s: %+v", class, reports)
		}
	}
}

func TestRefusedLaneIsRetriedWithinItsCaps(t *testing.T) {
	w := newLaneWorld(t)
	ids := laneIDs(1)
	w.working(t, t0, ids...)
	w.failed(ids...)
	c := retryable
	c.Class = decide.ErrRefused
	w.a.facts[ids[0]] = c
	w.a.obs.State = decide.Idle
	for minute := 1; minute <= 24*60; minute += 11 {
		w.tick(t, t0.Add(time.Duration(minute)*time.Minute))
	}
	if len(w.a.retried) != w.cfg.Loop.Errors.MaxReprompts {
		t.Fatalf("retried %d times, want the lane cap %d", len(w.a.retried), w.cfg.Loop.Errors.MaxReprompts)
	}
	for _, id := range w.a.retried {
		if id != ids[0] {
			t.Fatalf("retried %s", id)
		}
	}
}

func TestLaneNoOpAnswersAreBoundedAndNotRecordedAsSends(t *testing.T) {
	for _, outcome := range []adapter.TurnRetryOutcome{adapter.TurnRetryNothing, adapter.TurnRetryAlreadyQueued} {
		w := newLaneWorld(t)
		id := laneIDs(1)
		w.working(t, t0, id...)
		w.failed(id...)
		w.a.answer = func(string) (adapter.TurnRetry, error) { return adapter.TurnRetry{Outcome: outcome}, nil }
		for minute := 1; minute <= 24*60; minute += 11 {
			w.tick(t, t0.Add(time.Duration(minute)*time.Minute))
		}
		if len(w.a.retried) != 3 {
			t.Fatalf("%s: BB was asked %d times in a day", outcome, len(w.a.retried))
		}
		reports := w.laneReports()
		if len(reports) != 1 || reports[0].Data["givenUp"] != 1 {
			t.Fatalf("%s: %+v", outcome, reports)
		}
		sendsUsed(t, w.world, 0)
		if g, _ := rungraph.Load(w.dir); len(g.Attempts) != 0 {
			t.Fatalf("%s: a no-op was recorded as a send: %+v", outcome, g.Attempts)
		}
	}
}

func TestGivenUpLaneDoesNotKeepTheEpisodeOpen(t *testing.T) {
	w := newLaneWorld(t)
	abandoned := "thr_lane_abandoned"
	w.working(t, t0, abandoned)
	w.failed(abandoned)
	for minute := 1; minute <= 34; minute += 11 {
		w.tick(t, t0.Add(time.Duration(minute)*time.Minute))
	}
	if len(w.a.retried) != 3 || !strings.Contains(w.reportTypes(), "child_recovery") {
		t.Fatalf("%v %s", w.a.retried, w.reportTypes())
	}
	for day := 1; day <= 11; day++ {
		at := t0.Add(time.Duration(day) * 24 * time.Hour)
		lane := fmt.Sprintf("thr_lane_day%02d", day)
		w.a.obs.ActiveChildren, w.a.obs.ActiveChildIDs, w.a.obs.ErroredChildren = 1, []string{lane}, []string{abandoned}
		w.tick(t, at)
		w.failed(abandoned, lane)
		before := len(w.a.retried)
		for minute := 1; minute <= 34; minute += 11 {
			w.tick(t, at.Add(time.Duration(minute)*time.Minute))
		}
		if got := len(w.a.retried) - before; got != 3 {
			t.Fatalf("day %d: %d retries of that day's lane (episode count %d)", day, got, w.lanes(t).EpisodeRetries)
		}
		if n := w.lanes(t).EpisodeRetries; n != 0 {
			t.Fatalf("day %d: the episode was left open at %d", day, n)
		}
	}
	for _, id := range w.a.retried[3:] {
		if id == abandoned {
			t.Fatal("the given-up lane was retried again")
		}
	}
	if len(w.a.retried) != 36 {
		t.Fatalf("%d retries", len(w.a.retried))
	}
}

func TestLaneThatKeepsFailingAgainIsBoundedPerDay(t *testing.T) {
	w := newLaneWorld(t)
	id := laneIDs(1)
	w.working(t, t0, id...)
	at := t0
	for at.Sub(t0) < 24*time.Hour {
		w.failed(id...)
		at = at.Add(time.Minute)
		w.tick(t, at)
		at = at.Add(time.Minute)
		w.working(t, at, id...)
		at = at.Add(61 * time.Minute)
		w.working(t, at, id...)
	}
	if len(w.a.retried) != 6 {
		t.Fatalf("%d retries in 24 hours", len(w.a.retried))
	}
	if reports := w.laneReports(); len(reports) != 1 || reports[0].Data["givenUp"] != 1 {
		t.Fatalf("%+v", reports)
	}
	at = at.Add(24 * time.Hour)
	w.working(t, at, id...)
	w.failed(id...)
	if res := w.tick(t, at.Add(time.Minute)); res.Lanes == nil || res.Lanes.Retried != 1 {
		t.Fatalf("%+v", res.Lanes)
	}
}

func TestStopDuringACheckEndsLaneWorkAtOnce(t *testing.T) {
	for name, ask := range map[string]func(f *control.File){
		"stop":  func(f *control.File) { f.Stop = true },
		"pause": func(f *control.File) { f.Paused = true },
		"hold":  func(f *control.File) { f.AwaitingUser = true },
	} {
		w := newLaneWorld(t)
		ids := laneIDs(5)
		w.working(t, t0, ids...)
		w.failed(ids...)
		w.a.answer = func(string) (adapter.TurnRetry, error) {
			if _, err := control.Update(w.dir, ask); err != nil {
				t.Fatal(err)
			}
			return adapter.TurnRetry{Outcome: adapter.TurnRetried}, nil
		}
		res := w.tick(t, t0.Add(time.Minute))
		if len(w.a.retried) != 1 || len(w.a.inspected) != 1 || res.Lanes == nil || res.Lanes.Waiting != "control" {
			t.Fatalf("%s: retried %v inspected %v %+v", name, w.a.retried, w.a.inspected, res.Lanes)
		}
	}
}

func TestLaneReportPutOffIsSentLater(t *testing.T) {
	w := newLaneWorld(t)
	w.cfg.Loop.Report = &config.Report{Events: []string{"await_user"}}
	id := laneIDs(1)
	w.working(t, t0, id...)
	w.failed(id...)
	for minute := 1; minute <= 45; minute += 11 {
		w.tick(t, t0.Add(time.Duration(minute)*time.Minute))
	}
	if len(w.a.retried) != 3 || len(w.laneReports()) != 0 {
		t.Fatalf("%v %s", w.a.retried, w.reportTypes())
	}
	w.cfg.Loop.Report = &config.Report{Events: []string{"all"}}
	online := false
	w.online = func(context.Context) bool { return online }
	w.tick(t, t0.Add(50*time.Minute))
	if len(w.laneReports()) != 0 {
		t.Fatal("reported into a dead network")
	}
	online = true
	w.tick(t, t0.Add(51*time.Minute))
	w.tick(t, t0.Add(52*time.Minute))
	if reports := w.laneReports(); len(reports) != 1 || reports[0].Data["givenUp"] != 1 {
		t.Fatalf("%+v", reports)
	}
}

func laneName(t *testing.T, w *world, id string) string {
	t.Helper()
	key, err := state.LaneKey(w.dir)
	if err != nil {
		t.Fatal(err)
	}
	return state.LaneHash(key, id)
}

func plantLaneRetry(t *testing.T, w *laneWorld, id string, at time.Time) {
	t.Helper()
	if _, err := state.Reserve(w.dir, w.cfg.Loop.Limits.MaxSends, 0, state.SendIntent{At: at, Action: laneRetryAction, Target: state.Primary, Key: laneName(t, w.world, id)}); err != nil {
		t.Fatal(err)
	}
}

func TestRecordedLaneRetryIsCountedOnceAfterAKilledCheck(t *testing.T) {
	w := newLaneWorld(t)
	ids := laneIDs(2)
	w.working(t, t0, ids...)
	w.failed(ids...)
	killedAt := t0.Add(time.Minute)
	plantLaneRetry(t, w, ids[0], killedAt)
	res := w.tick(t, killedAt.Add(time.Minute))
	if strings.Join(w.a.retried, ",") != ids[1] || res.Lanes == nil || res.Lanes.Retried != 1 {
		t.Fatalf("retried %v, %+v", w.a.retried, res.Lanes)
	}
	l := w.lanes(t)
	r := l.Retries[laneName(t, w.world, ids[0])]
	if r.Attempts != 1 || r.DayRetries != 1 || !r.LastAt.Equal(killedAt) || !r.DayStart.Equal(killedAt) || l.EpisodeRetries != 2 {
		t.Fatalf("%+v, episode %d", r, l.EpisodeRetries)
	}
	if !strings.Contains(strings.Join(res.Warnings, "\n"), "a lane retry was recorded at") {
		t.Fatalf("%v", res.Warnings)
	}
	w.tick(t, killedAt.Add(5*time.Minute))
	if len(w.a.retried) != 1 || w.lanes(t).Retries[laneName(t, w.world, ids[0])].Attempts != 1 || w.lanes(t).EpisodeRetries != 2 {
		t.Fatalf("retried %v, %+v", w.a.retried, w.lanes(t))
	}
	w.tick(t, killedAt.Add(11*time.Minute))
	first := 0
	for _, id := range w.a.retried {
		if id == ids[0] {
			first++
		}
	}
	if first != 1 || len(w.a.retried) != 3 || w.lanes(t).Retries[laneName(t, w.world, ids[0])].Attempts != 2 {
		t.Fatalf("retried %v, %+v", w.a.retried, w.lanes(t))
	}
}

func TestRecordedLaneRetryCountsForNothingOnceSwitchedOff(t *testing.T) {
	w := newLaneWorld(t)
	ids := laneIDs(1)
	w.working(t, t0, ids...)
	w.failed(ids...)
	killedAt := t0.Add(time.Minute)
	plantLaneRetry(t, w, ids[0], killedAt)
	before := savedState(t, w.dir).LastSendAttemptAt
	w.cfg.Loop.Agent.BB.Children = nil
	res := w.tick(t, killedAt.Add(time.Minute))
	st := savedState(t, w.dir)
	if st.Lanes != nil || len(w.a.retried) != 0 || !st.LastSendAttemptAt.Equal(before) {
		t.Fatalf("%+v retried %v wake %v", st.Lanes, w.a.retried, st.LastSendAttemptAt)
	}
	if strings.Contains(strings.Join(res.Warnings, "\n"), "a lane retry was recorded at") {
		t.Fatalf("%v", res.Warnings)
	}
}

func TestAnotherLoopsLaneIsNeverRetried(t *testing.T) {
	for name, plant := range map[string]func(t *testing.T, w *laneWorld, id string) func(){
		"recorded for another loop": func(t *testing.T, w *laneWorld, id string) func() {
			other := t.TempDir()
			if err := session.Note(w.sessions, session.Identity{Kind: "bb", ID: id}, session.Supervisor{Loop: "other-loop", Config: filepath.Join(other, "keepgoing.yaml"), StateDir: filepath.Join(other, "state"), SeenAt: t0}, time.Second); err != nil {
				t.Fatal(err)
			}
			return func() {}
		},
		"claimed by another loop's live check": func(t *testing.T, w *laneWorld, id string) func() {
			c, err := session.Take(w.sessions, session.Identity{Kind: "bb", ID: id}, session.Holder{Loop: "other-loop", PID: os.Getppid(), Since: t0, Until: t0.Add(time.Hour)})
			if err != nil {
				t.Fatal(err)
			}
			return c.Release
		},
	} {
		w := newLaneWorld(t)
		ids := laneIDs(2)
		w.working(t, t0, ids...)
		w.failed(ids...)
		release := plant(t, w, ids[0])
		res := w.tick(t, t0.Add(time.Minute))
		release()
		if strings.Join(w.a.retried, ",") != ids[1] || res.Lanes.NotRetried["other_loop"] != 1 {
			t.Fatalf("%s: retried %v, %+v", name, w.a.retried, res.Lanes)
		}
		for _, id := range w.a.inspected {
			if id == ids[0] {
				t.Fatalf("%s: another loop's lane was inspected", name)
			}
		}
	}
}

func TestStopWithLanesThenResumeDoesNotRestartALane(t *testing.T) {
	w := newLaneWorld(t)
	id := laneIDs(1)
	w.working(t, t0, id...)
	w.failed(id...)
	w.tick(t, t0.Add(time.Minute))
	if len(w.a.retried) != 1 {
		t.Fatalf("%v", w.a.retried)
	}
	at := t0.Add(2 * time.Minute)
	if _, err := control.Update(w.dir, func(f *control.File) { f.Stop, f.StopLanesAt = true, &at }); err != nil {
		t.Fatal(err)
	}
	w.tick(t, t0.Add(3*time.Minute))
	if w.lanes(t) != nil {
		t.Fatalf("lane records kept through a stop of the lanes: %+v", w.lanes(t))
	}
	if _, err := control.Update(w.dir, func(f *control.File) { f.Stop, f.StopLanesAt = false, nil }); err != nil {
		t.Fatal(err)
	}
	for _, m := range []int{20, 40, 60} {
		w.tick(t, t0.Add(time.Duration(m)*time.Minute))
	}
	if len(w.a.retried) != 1 {
		t.Fatalf("a lane was restarted after the stop: %v", w.a.retried)
	}
	w.working(t, t0.Add(70*time.Minute), id...)
	w.failed(id...)
	w.tick(t, t0.Add(71*time.Minute))
	if len(w.a.retried) != 2 {
		t.Fatalf("%v", w.a.retried)
	}
}

func TestStopSavedDuringInspectionStopsThatRetry(t *testing.T) {
	w := newLaneWorld(t)
	id := laneIDs(1)
	w.working(t, t0, id...)
	w.failed(id...)
	w.a.onInspect = func() {
		if _, err := control.Update(w.dir, func(f *control.File) { f.Stop = true }); err != nil {
			t.Fatal(err)
		}
	}
	res := w.tick(t, t0.Add(time.Minute))
	if len(w.a.retried) != 0 || len(w.a.inspected) != 1 || res.Lanes == nil || res.Lanes.Waiting != "control" {
		t.Fatalf("retried %v, %+v", w.a.retried, res.Lanes)
	}
	sendsUsed(t, w.world, 0)
}

func TestLaneInspectionUpdatesParentDecision(t *testing.T) {
	for _, tc := range []struct {
		name        string
		facts       decide.LaneFacts
		stop, pause bool
	}{
		{"pending", decide.LaneFacts{Verified: true, Errored: true, InputKnown: true, WaitingOnPerson: true}, false, false},
		{"mixed", decide.LaneFacts{Verified: true, Errored: true, WaitingOnPerson: true}, false, false},
		{"unknown input", decide.LaneFacts{Verified: true, Errored: true}, false, false},
		{"unverified", decide.LaneFacts{}, false, false},
		{"working again", decide.LaneFacts{Verified: true}, false, false},
		{"queued", decide.LaneFacts{Verified: true, Errored: true, Queued: 1}, false, false},
		{"stop", retryable, true, false},
		{"paused", retryable, false, true},
		{"stop during input", decide.LaneFacts{Verified: true, Errored: true, WaitingOnPerson: true}, true, false},
		{"pause during input", decide.LaneFacts{Verified: true, Errored: true, WaitingOnPerson: true}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newLaneWorld(t)
			w.cfg.Loop.Progress.Lanes = true
			w.cfg.Loop.Limits.NoProgressTimeout.Duration = time.Hour
			ids := laneIDs(2)
			w.working(t, t0, ids...)
			w.failed(ids...)
			w.a.obs.State = decide.Idle
			w.a.obs.DirectChildren = &decide.DirectChildren{Complete: true, States: map[string]decide.ChildState{
				ids[0]: {Execution: "error"}, ids[1]: {Execution: "error"},
			}}
			w.a.onInspect = func() {
				if len(w.a.inspected) == 1 {
					w.a.facts[w.a.inspected[0]] = tc.facts
					if tc.stop || tc.pause {
						if _, err := control.Update(w.dir, func(f *control.File) { f.Stop, f.Paused = tc.stop, tc.pause }); err != nil {
							t.Fatal(err)
						}
					}
				}
			}
			res := w.tick(t, t0.Add(time.Minute))
			ctl, err := control.Load(w.dir)
			wantHold := tc.facts.WaitingOnPerson && !tc.stop && !tc.pause
			if err != nil || ctl.AwaitingUser != wantHold || len(w.a.sent) > 0 || res.Lanes == nil {
				t.Fatalf("load=%v hold=%t sent=%d action=%s lanes=%+v", err, ctl.AwaitingUser, len(w.a.sent), res.Action, res.Lanes)
			}
			if tc.facts != retryable {
				lp, err := state.LoadLaneProgress(w.dir)
				if err != nil || lp == nil || lp.Children != nil || lp.Latest != nil {
					t.Fatalf("progress=%+v err=%v", lp, err)
				}
			}
			if tc.stop || tc.pause || wantHold {
				if len(w.a.inspected) != 1 || len(w.a.retried) != 0 {
					t.Fatalf("inspected=%v retried=%v", w.a.inspected, w.a.retried)
				}
				sendsUsed(t, w.world, 0)
				if wantHold {
					if res.Action != "await_user" || res.Lanes.NotRetried["waiting_on_person"] != 1 || w.reportTypes() != "await_user" || fmt.Sprint(w.reports[0].Data["children"]) != fmt.Sprint(w.a.inspected) || w.reports[0].Data["pendingInteraction"] != true {
						t.Fatalf("action=%s lanes=%+v reports=%v", res.Action, res.Lanes, w.reports)
					}
				} else if res.Action != "none" || res.Lanes.Waiting != "control" {
					t.Fatalf("action=%s lanes=%+v", res.Action, res.Lanes)
				}
			} else if len(w.a.inspected) != 2 || len(w.a.retried) != 1 || w.a.retried[0] != w.a.inspected[1] || res.Reason != "child status unverified" {
				t.Fatalf("inspected=%v retried=%v reason=%s", w.a.inspected, w.a.retried, res.Reason)
			}
		})
	}
}
