package supervise

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/bb"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/state"
)

type queuedRetryAdapter struct {
	*fakeAdapter
	own     adapter.OwnRetry
	readErr error
	cancel  func() (bool, error)
	after   decide.ThreadOptions
	cancels int
}

func (q *queuedRetryAdapter) OwnRetry(context.Context) (adapter.OwnRetry, error) {
	return q.own, q.readErr
}

func (q *queuedRetryAdapter) CancelOwnRetry(_ context.Context, read adapter.OwnRetry) (bool, error) {
	if read != q.own {
		return false, errors.New("cancelled another retry than the one read")
	}
	q.cancels++
	return q.cancel()
}

func (q *queuedRetryAdapter) ThreadOptions(context.Context) decide.ThreadOptions { return q.after }

func (w *world) queuedOpts(q *queuedRetryAdapter, at time.Time) Options {
	o := w.opts(at)
	other := o.NewAdapter
	o.NewAdapter = func(a config.Agent, dir, target string) (adapter.Adapter, error) {
		if target == state.Primary {
			return q, nil
		}
		return other(a, dir, target)
	}
	return o
}

func TestALimitHandsOffOnlyAfterBBsOwnRetryIsConfirmedCancelled(t *testing.T) {
	yes := func() (bool, error) { return true, nil }
	empty := decide.ThreadOptions{Read: true, State: decide.Error}
	own, unproven, undelivered, absent := decide.RetryOwn, decide.RetryUnproven, decide.RetryUndelivered, decide.RetryAbsent
	for name, c := range map[string]struct {
		queued         int
		owner          decide.RetryOwner
		readErr        error
		cancel         func() (bool, error)
		after          decide.ThreadOptions
		reset, retryIn time.Duration
		cancels        int
		moves          bool
		reason         string
	}{
		"cancelled":                         {1, own, nil, yes, empty, 3 * time.Hour, 3 * time.Hour, 1, true, ""},
		"cancelled, no reset reported":      {1, own, nil, yes, empty, 0, 3 * time.Hour, 1, true, ""},
		"no reset, and BB retries soon":     {1, own, nil, yes, empty, 0, time.Minute, 0, false, "already queued"},
		"a message never delivered":         {1, undelivered, nil, yes, empty, 3 * time.Hour, 0, 0, false, "already queued"},
		"a retry a person scheduled":        {1, unproven, nil, yes, empty, 3 * time.Hour, 0, 0, false, "already queued"},
		"two things queued":                 {2, own, nil, yes, empty, 3 * time.Hour, 3 * time.Hour, 0, false, "already queued"},
		"a person's message only":           {1, absent, nil, yes, empty, 3 * time.Hour, 0, 0, false, "already queued"},
		"the queue cannot be read":          {1, unproven, errors.New("fictional"), yes, empty, 3 * time.Hour, 0, 0, false, "already queued"},
		"the reset is near":                 {1, own, nil, yes, empty, 20 * time.Minute, 20 * time.Minute, 0, false, "already queued"},
		"the cancel is refused":             {1, own, nil, func() (bool, error) { return false, errors.New("fictional refusal") }, empty, 3 * time.Hour, 3 * time.Hour, 1, false, "not confirmed as cancelled"},
		"no longer the same":                {1, own, nil, func() (bool, error) { return false, nil }, empty, 3 * time.Hour, 3 * time.Hour, 1, false, "nothing was cancelled"},
		"a turn started meanwhile":          {1, own, nil, yes, decide.ThreadOptions{Read: true, State: decide.Active}, 3 * time.Hour, 3 * time.Hour, 1, false, "running a turn"},
		"a person's message came meanwhile": {1, own, nil, yes, decide.ThreadOptions{Read: true, State: decide.Error, Queued: 1}, 3 * time.Hour, 3 * time.Hour, 1, false, "another message"},
		"not readable afterwards":           {1, own, nil, yes, decide.ThreadOptions{}, 3 * time.Hour, 3 * time.Hour, 1, false, "could not be read"},
	} {
		t.Run(name, func(t *testing.T) {
			w, p := declinedWorld(t, decide.ErrRateLimit)
			p.obs.Queued = c.queued
			if c.reset > 0 {
				p.obs.ResetsAt = t0.Add(c.reset)
			}
			q := &queuedRetryAdapter{fakeAdapter: p, readErr: c.readErr, cancel: c.cancel, after: c.after,
				own: adapter.OwnRetry{Owner: c.owner, ID: "qm_example1", SendAt: t0.Add(c.retryIn), Queued: c.queued}}
			tick := func(at time.Time, dry bool) Result {
				o := w.queuedOpts(q, at)
				o.DryRun = dry
				res, err := Tick(context.Background(), w.cfg, o)
				if err != nil {
					t.Fatal(err)
				}
				return res
			}
			tick(t0, true)
			if q.cancels != 0 {
				t.Fatal("a dry run cancelled a retry")
			}
			res := tick(t0, false)
			moved := res.Handoff != nil && res.Handoff.To != ""
			if moved != c.moves || q.cancels != c.cancels || !strings.Contains(res.Reason, c.reason) || len(p.sent) != 0 {
				t.Fatalf("moved %v cancels %d: %s", moved, q.cancels, res.Reason)
			}
			if !c.moves {
				touched(t, w)
			}
		})
	}
}

func queuedOwnRetry(t *testing.T) (*world, *queuedRetryAdapter) {
	w, p := declinedWorld(t, decide.ErrRateLimit)
	p.obs.Queued, p.obs.ResetsAt = 1, t0.Add(5*time.Hour)
	return w, &queuedRetryAdapter{fakeAdapter: p, cancel: func() (bool, error) { return true, nil }, after: decide.ThreadOptions{Read: true, State: decide.Error},
		own: adapter.OwnRetry{Owner: decide.RetryOwn, ID: "qm_example1", SendAt: t0.Add(5 * time.Hour), Queued: 1}}
}

func TestBBsRetryIsKeptWhenNoFallbackPassesItsCheck(t *testing.T) {
	w, q := queuedOwnRetry(t)
	w.probeOK = map[string]bool{}
	res, err := Tick(context.Background(), w.cfg, w.queuedOpts(q, t0))
	if err != nil || q.cancels != 0 || res.Handoff == nil || res.Handoff.To != "" {
		t.Fatalf("%v cancels %d %+v", err, q.cancels, res)
	}
}

func TestNothingIsCancelledOnceAPersonStepsIn(t *testing.T) {
	for name, step := range map[string]func(t *testing.T, w *world){
		"paused": func(t *testing.T, w *world) {
			if _, err := control.Update(w.dir, func(f *control.File) { f.Paused = true }); err != nil {
				t.Fatal(err)
			}
		},
		"stopped": func(t *testing.T, w *world) {
			if _, err := control.Update(w.dir, func(f *control.File) { f.Stop = true }); err != nil {
				t.Fatal(err)
			}
		},
		"claimed": func(t *testing.T, w *world) { setClaim(t, w.dir, t0, t0.Add(time.Hour)) },
	} {
		t.Run(name, func(t *testing.T) {
			w, q := queuedOwnRetry(t)
			o := w.queuedOpts(q, t0)
			inner := o.Probe
			o.Probe = func(ctx context.Context, c config.Candidate, tier probe.Tier, d time.Duration) probe.Result {
				if tier == probe.Exact {
					step(t, w)
				}
				return inner(ctx, c, tier, d)
			}
			res, err := Tick(context.Background(), w.cfg, o)
			if err != nil || q.cancels != 0 || res.Handoff == nil || res.Handoff.To != "" || !strings.Contains(res.Reason, "while this check ran") {
				t.Fatalf("%v cancels %d %+v", err, q.cancels, res)
			}
		})
	}
}

func TestACancelThatKeepsFailingDoesNotCostAModelRequestEveryCheck(t *testing.T) {
	w, q := queuedOwnRetry(t)
	q.cancel = func() (bool, error) { return false, errors.New("fictional refusal") }
	requests := 0
	for i := range 12 {
		o := w.queuedOpts(q, t0.Add(time.Duration(i)*5*time.Minute))
		inner := o.Probe
		o.Probe = func(ctx context.Context, c config.Candidate, tier probe.Tier, d time.Duration) probe.Result {
			if tier == probe.Exact {
				requests++
			}
			return inner(ctx, c, tier, d)
		}
		if _, err := Tick(context.Background(), w.cfg, o); err != nil {
			t.Fatal(err)
		}
	}
	if limit := w.cfg.Loop.Errors.MaxReprompts; requests != limit || q.cancels != limit {
		t.Fatalf("%d model requests and %d cancels in 12 checks, want %d", requests, q.cancels, limit)
	}
	q.own.ID = "qm_example2"
	q.cancel = func() (bool, error) { return true, nil }
	res, err := Tick(context.Background(), w.cfg, w.queuedOpts(q, t0.Add(61*time.Minute)))
	if err != nil || res.Handoff == nil || res.Handoff.To == "" {
		t.Fatalf("a new retry was held back by the earlier one: %v %+v", err, res)
	}
}

func TestBBsRetryIsKeptWhileAnotherLoopHoldsTheFallbacksSession(t *testing.T) {
	w, q := queuedOwnRetry(t)
	w.probeOK = map[string]bool{"claude-other": true}
	otherLoopClaims(t, w, "thr_claude-other")
	res, err := Tick(context.Background(), w.cfg, w.queuedOpts(q, t0))
	if err != nil || q.cancels != 0 || res.Handoff == nil || res.Handoff.To != "" || !strings.Contains(strings.Join(res.Handoff.Skipped, ";"), "another loop is acting on its session") {
		t.Fatalf("%v cancels %d %+v", err, q.cancels, res)
	}
}

type parkedSuccessors struct {
	*fakeSuccessors
	parked  map[string]parkedLane
	cancel  func(id string) (bool, error)
	after   decide.ThreadOptions
	cancels []string
}

type parkedLane struct {
	facts decide.LaneFacts
	own   adapter.OwnRetry
	err   error
}

func (p *parkedSuccessors) InspectParkedLane(_ context.Context, id string, released bool) (decide.LaneFacts, adapter.OwnRetry, error) {
	l, ok := p.parked[id]
	if !ok {
		return p.facts[id], adapter.OwnRetry{}, nil
	}
	if l.facts.Queued == 0 && !l.facts.Errored && !released {
		return decide.LaneFacts{Verified: true}, l.own, l.err
	}
	return l.facts, l.own, l.err
}

func (p *parkedSuccessors) CancelLaneOwnRetry(_ context.Context, id string, read adapter.OwnRetry) (bool, error) {
	if read != p.parked[id].own {
		return false, errors.New("cancelled another retry than the one read")
	}
	p.cancels = append(p.cancels, id)
	return p.cancel(id)
}

func (p *parkedSuccessors) LaneOptions(context.Context, string) decide.ThreadOptions { return p.after }

func TestALaneIsReplacedOnlyAfterItsQueuedRetryIsConfirmedCancelled(t *testing.T) {
	yes := func(string) (bool, error) { return true, nil }
	quiet := decide.ThreadOptions{Read: true, State: decide.Idle}
	lane := func(errored bool, queued int, reset time.Duration) decide.LaneFacts {
		f := limitedLane
		f.Errored, f.Queued, f.Retrying = errored, queued, true
		if reset > 0 {
			f.ResetsAt = t0.Add(reset)
		}
		return f
	}
	retry := func(in time.Duration) adapter.OwnRetry {
		return adapter.OwnRetry{Owner: decide.RetryOwn, ID: "qm_example1", SendAt: t0.Add(in), Queued: 1}
	}
	kept := func(owner decide.RetryOwner, queued int) adapter.OwnRetry {
		return adapter.OwnRetry{Owner: owner, ID: "qm_example1", SendAt: t0.Add(3 * time.Hour), Queued: queued}
	}
	other := lane(true, 1, 3*time.Hour)
	other.Class = decide.ErrUnknown
	for name, c := range map[string]struct {
		lane              parkedLane
		cancel            func(string) (bool, error)
		after             decide.ThreadOptions
		cancels, replaced int
		done              bool
	}{
		"in error":                       {parkedLane{lane(true, 1, 3*time.Hour), retry(3 * time.Hour), nil}, yes, quiet, 1, 1, true},
		"a message never delivered":      {parkedLane{lane(true, 1, 3*time.Hour), kept(decide.RetryUndelivered, 1), nil}, yes, quiet, 0, 0, true},
		"a retry a person scheduled":     {parkedLane{lane(true, 1, 3*time.Hour), kept(decide.RetryUnproven, 1), nil}, yes, quiet, 0, 0, true},
		"no reset, a late retry":         {parkedLane{lane(true, 1, 0), retry(3 * time.Hour), nil}, yes, quiet, 1, 1, true},
		"no reset, a retry soon":         {parkedLane{lane(true, 1, 0), retry(time.Minute), nil}, yes, quiet, 0, 0, true},
		"the reset is near":              {parkedLane{lane(true, 1, 10*time.Minute), retry(10 * time.Minute), nil}, yes, quiet, 0, 0, true},
		"a person's message too":         {parkedLane{lane(true, 2, 3*time.Hour), kept(decide.RetryOwn, 2), nil}, yes, quiet, 0, 0, true},
		"not a usage limit":              {parkedLane{other, retry(3 * time.Hour), nil}, yes, quiet, 0, 0, true},
		"the retries cannot be read":     {parkedLane{lane(true, 1, 3*time.Hour), adapter.OwnRetry{}, errors.New("fictional")}, yes, quiet, 0, 0, false},
		"the cancel is refused":          {parkedLane{lane(true, 1, 3*time.Hour), retry(3 * time.Hour), nil}, func(string) (bool, error) { return false, errors.New("fictional refusal") }, quiet, 1, 0, false},
		"nothing left to cancel":         {parkedLane{lane(true, 1, 3*time.Hour), retry(3 * time.Hour), nil}, func(string) (bool, error) { return false, nil }, quiet, 1, 0, false},
		"a turn started meanwhile":       {parkedLane{lane(true, 1, 3*time.Hour), retry(3 * time.Hour), nil}, yes, decide.ThreadOptions{Read: true, State: decide.Active}, 1, 0, false},
		"a person's message, meanwhile":  {parkedLane{lane(true, 1, 3*time.Hour), retry(3 * time.Hour), nil}, yes, decide.ThreadOptions{Read: true, State: decide.Error, Queued: 1}, 1, 0, false},
		"the lane is unreadable at last": {parkedLane{lane(true, 1, 3*time.Hour), retry(3 * time.Hour), nil}, yes, decide.ThreadOptions{}, 1, 0, false},
	} {
		t.Run(name, func(t *testing.T) {
			w, f, s := successorWorld(t, 1, 0)
			p := &parkedSuccessors{fakeSuccessors: s, parked: map[string]parkedLane{"thr_child_00": c.lane}, cancel: c.cancel, after: c.after}
			res := parkedTicks(t, w, f, p, 1)
			st, err := state.Load(w.dir)
			if err != nil {
				t.Fatal(err)
			}
			r := st.ChildSuccessors
			if len(p.cancels) != c.cancels || len(s.successors) != c.replaced || r == nil || r.Done != c.done || r.Created != c.replaced || st.ChildSuccessorsCreated != c.replaced || r.Intent != nil {
				t.Fatalf("cancels %v successors %d record %+v result %+v", p.cancels, len(s.successors), r, res.Successors)
			}
		})
	}
}

func parkedTicks(t *testing.T, w *world, f *fakeThreads, p *parkedSuccessors, after int) Result {
	t.Helper()
	var res Result
	for i := range after + 1 {
		opts := w.opts(t0.Add(time.Duration(i) * time.Minute))
		opts.Threads = func(string) ThreadCreator { return f }
		opts.Successors = func(string, string) ChildSuccessorMaker { return p }
		var err error
		if res, err = Tick(context.Background(), w.cfg, opts); err != nil {
			t.Fatal(err)
		}
		w.adapters["claude-other"] = &fakeAdapter{obs: decide.Observation{State: decide.Idle}}
	}
	return res
}

func TestALaneWhoseRetryWasCancelledIsStillReplacedAfterARefusedSpawn(t *testing.T) {
	w, f, s := successorWorld(t, 1, 0)
	facts := limitedLane
	facts.Errored, facts.Queued, facts.ResetsAt = true, 1, t0.Add(3*time.Hour)
	p := &parkedSuccessors{fakeSuccessors: s, after: decide.ThreadOptions{Read: true, State: decide.Idle}}
	p.parked = map[string]parkedLane{"thr_child_00": {facts, adapter.OwnRetry{Owner: decide.RetryOwn, ID: "qm_example1", SendAt: t0.Add(3 * time.Hour), Queued: 1}, nil}}
	p.cancel = func(id string) (bool, error) {
		facts.Queued = 0
		p.parked[id] = parkedLane{facts: facts}
		return true, nil
	}
	s.spawnErr = bb.ErrSpawnRefused
	parkedTicks(t, w, f, p, 1)
	st, _ := state.Load(w.dir)
	if len(p.cancels) != 1 || !st.ChildSuccessors.RetryReleased["thr_child_00"] || len(st.ChildSuccessors.Replaced) != 0 || st.ChildSuccessors.Done {
		t.Fatalf("%v %+v", p.cancels, st.ChildSuccessors)
	}
	s.spawnErr = nil
	opts := w.opts(t0.Add(2 * time.Minute))
	opts.Threads = func(string) ThreadCreator { return f }
	opts.Successors = func(string, string) ChildSuccessorMaker { return p }
	if _, err := Tick(context.Background(), w.cfg, opts); err != nil {
		t.Fatal(err)
	}
	st, _ = state.Load(w.dir)
	if len(p.cancels) != 1 || len(st.ChildSuccessors.Replaced) != 1 {
		t.Fatalf("%v %+v", p.cancels, st.ChildSuccessors)
	}
}

func TestRunningShortOfTimeIsNotAFailedInspection(t *testing.T) {
	own := adapter.OwnRetry{Owner: decide.RetryOwn, ID: "qm_example1", SendAt: t0.Add(3 * time.Hour), Queued: 1}
	facts := limitedLane
	facts.Queued, facts.ResetsAt = 1, t0.Add(3*time.Hour)
	enough := newThreadPlaceTime + successorSpawnTime + successorFindTime
	for name, c := range map[string]struct {
		left     time.Duration
		held     bool
		err      error
		failures int
	}{
		"no time left to cancel":           {enough, false, nil, 0},
		"held just before the cancel":      {time.Hour, true, nil, 0},
		"control: the lane cannot be read": {time.Hour, false, errors.New("fictional"), 1},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, s := successorWorld(t, 1, 0)
			childrenOf(s.fakeThreads, "thr_created_1", 1, 0)
			p := &parkedSuccessors{fakeSuccessors: s, cancel: func(string) (bool, error) { return true, nil }, after: decide.ThreadOptions{Read: true, State: decide.Error}}
			p.parked = map[string]parkedLane{"thr_child_00": {facts, own, c.err}}
			var rec *state.ChildSuccessors
			life, reserved := 0, false
			env := ChildMoveEnv{Left: func() time.Duration { return c.left }, Held: func() bool { return c.held && reserved }, Save: func() {}, Warn: func(string) {}}
			plan := ReplacePlan{Loop: "example-loop", Coordinator: "thr_created_1", Provider: "codex", Lifetime: 5, Now: t0, PastQueuedRetry: true, WaitIfResetWithin: 30 * time.Minute,
				Reserve: func() error { reserved = true; return nil }}
			for range state.MaxSuccessorInspectFailures + 1 {
				reserved = false
				res, err := ReplaceChildren(context.Background(), p, &rec, &life, plan, env)
				if err != nil || res.Complete != (c.failures > 0 && res.Uninspectable > 0) || !res.Listed {
					t.Fatalf("%+v %v", res, err)
				}
			}
			if got := rec.InspectFailures["thr_child_00"]; (got > 0) != (c.failures > 0) || len(p.cancels) != 0 || life != 0 || rec.Intent != nil {
				t.Fatalf("failures %d cancels %v created %d %+v", got, p.cancels, life, rec)
			}
		})
	}
}

func TestAMessageNeverDeliveredEndsInAHoldWithoutAReset(t *testing.T) {
	patience := decide.SilentRetryPatience(30*time.Minute, time.Hour, 0)
	for name, c := range map[string]struct {
		owner    decide.RetryOwner
		queued   int
		fallback bool
		unread   time.Duration
		held     time.Duration
	}{
		"never delivered":               {decide.RetryUndelivered, 1, true, -1, patience},
		"overtaken by a newer turn":     {decide.RetrySuperseded, 1, true, -1, patience},
		"never delivered, no fallback":  {decide.RetryUndelivered, 1, false, -1, patience},
		"never delivered, and another":  {decide.RetryUndelivered, 2, true, -1, patience},
		"one check could not read it":   {decide.RetryUndelivered, 1, true, 30 * time.Minute, patience + 10*time.Minute},
		"a retry that cannot be proven": {decide.RetryUnproven, 1, true, -1, patience},
		"cannot be proven, no fallback": {decide.RetryUnproven, 1, false, -1, patience},
		"a person's message":            {decide.RetryAbsent, 1, true, -1, 0},
	} {
		t.Run(name, func(t *testing.T) {
			w, q := queuedOwnRetry(t)
			if !c.fallback {
				w.probeOK = map[string]bool{}
			}
			q.obs.ResetsAt, q.obs.Queued = time.Time{}, c.queued
			q.own = adapter.OwnRetry{Owner: c.owner, Queued: c.queued}
			var held time.Duration
			for d := time.Duration(0); d <= 7*24*time.Hour && held == 0; d += 10 * time.Minute {
				q.readErr = nil
				if d == c.unread {
					q.readErr = errors.New("fictional")
				}
				res, err := Tick(context.Background(), w.cfg, w.queuedOpts(q, t0.Add(d)))
				if err != nil {
					t.Fatal(err)
				}
				if res.Action == "await_user" {
					held = d
					advice := decide.UndeliveredHoldAdvice
					if c.owner == decide.RetryUnproven {
						advice = decide.UnidentifiedHoldAdvice
					}
					if !strings.Contains(res.Reason, advice) {
						t.Fatal(res.Reason)
					}
				}
			}
			if held != c.held || q.cancels != 0 || len(q.sent) != 0 {
				t.Fatalf("held after %s, want %s; cancels %d, sent %d", held, c.held, q.cancels, len(q.sent))
			}
		})
	}
}
