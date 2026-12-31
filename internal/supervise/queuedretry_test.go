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
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

type queuedRetryAdapter struct {
	*fakeAdapter
	retries   int
	retryAt   time.Time
	statusErr error
	cancel    func() (bool, error)
	after     decide.ThreadOptions
	cancels   int
}

func (q *queuedRetryAdapter) PendingProviderRetries(context.Context) (adapter.ProviderRetries, error) {
	return adapter.ProviderRetries{Count: q.retries, NextAt: q.retryAt}, q.statusErr
}

func (q *queuedRetryAdapter) CancelProviderRetry(context.Context) (bool, error) {
	q.cancels++
	return q.cancel()
}

func (q *queuedRetryAdapter) ThreadOptions(context.Context) decide.ThreadOptions { return q.after }

func TestALimitHandsOffOnlyAfterBBsOwnRetryIsConfirmedCancelled(t *testing.T) {
	yes := func() (bool, error) { return true, nil }
	empty := decide.ThreadOptions{Read: true, State: decide.Error}
	for name, c := range map[string]struct {
		queued, retries int
		statusErr       error
		cancel          func() (bool, error)
		after           decide.ThreadOptions
		reset, retryIn  time.Duration
		cancels         int
		moves           bool
		reason          string
	}{
		"cancelled":                         {1, 1, nil, yes, empty, 3 * time.Hour, 0, 1, true, ""},
		"cancelled, no reset reported":      {1, 1, nil, yes, empty, 0, 3 * time.Hour, 1, true, ""},
		"no reset, and BB retries soon":     {1, 1, nil, yes, empty, 0, time.Minute, 0, false, "already queued"},
		"no reset, and no retry time":       {1, 1, nil, yes, empty, 0, 0, 0, false, "already queued"},
		"two retries":                       {2, 2, nil, yes, empty, 3 * time.Hour, 0, 2, true, ""},
		"a person's message only":           {1, 0, nil, yes, empty, 3 * time.Hour, 0, 0, false, "already queued"},
		"a person's message too":            {2, 1, nil, yes, empty, 3 * time.Hour, 0, 0, false, "already queued"},
		"the retries cannot be read":        {1, 0, errors.New("fictional"), yes, empty, 3 * time.Hour, 0, 0, false, "already queued"},
		"the reset is near":                 {1, 1, nil, yes, empty, 20 * time.Minute, 0, 0, false, "already queued"},
		"the cancel is refused":             {1, 1, nil, func() (bool, error) { return false, errors.New("fictional refusal") }, empty, 3 * time.Hour, 0, 1, false, "not confirmed as cancelled"},
		"nothing left to cancel":            {1, 1, nil, func() (bool, error) { return false, nil }, empty, 3 * time.Hour, 0, 1, false, "may have started"},
		"a turn started meanwhile":          {1, 1, nil, yes, decide.ThreadOptions{Read: true, State: decide.Active}, 3 * time.Hour, 0, 1, false, "running a turn"},
		"a person's message came meanwhile": {1, 1, nil, yes, decide.ThreadOptions{Read: true, State: decide.Error, Queued: 1}, 3 * time.Hour, 0, 1, false, "another message"},
		"not readable afterwards":           {1, 1, nil, yes, decide.ThreadOptions{}, 3 * time.Hour, 0, 1, false, "could not be read"},
	} {
		t.Run(name, func(t *testing.T) {
			w, p := declinedWorld(t, decide.ErrRateLimit)
			p.obs.Queued = c.queued
			if c.reset > 0 {
				p.obs.ResetsAt = t0.Add(c.reset)
			}
			q := &queuedRetryAdapter{fakeAdapter: p, retries: c.retries, statusErr: c.statusErr, cancel: c.cancel, after: c.after}
			if c.retryIn > 0 {
				q.retryAt = t0.Add(c.retryIn)
			}
			tick := func(at time.Time, dry bool) Result {
				o := w.opts(at)
				o.DryRun = dry
				other := o.NewAdapter
				o.NewAdapter = func(a config.Agent, dir, target string) (adapter.Adapter, error) {
					if target == state.Primary {
						return q, nil
					}
					return other(a, dir, target)
				}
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

func TestBBsRetryIsKeptWhenNoFallbackPassesItsCheck(t *testing.T) {
	w, p := declinedWorld(t, decide.ErrRateLimit)
	w.probeOK = map[string]bool{}
	p.obs.Queued, p.obs.ResetsAt = 1, t0.Add(3*time.Hour)
	q := &queuedRetryAdapter{fakeAdapter: p, retries: 1, cancel: func() (bool, error) { return true, nil }}
	o := w.opts(t0)
	other := o.NewAdapter
	o.NewAdapter = func(a config.Agent, dir, target string) (adapter.Adapter, error) {
		if target == state.Primary {
			return q, nil
		}
		return other(a, dir, target)
	}
	res, err := Tick(context.Background(), w.cfg, o)
	if err != nil || q.cancels != 0 || res.Handoff == nil || res.Handoff.To != "" {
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
	facts   decide.LaneFacts
	retries adapter.ProviderRetries
	err     error
}

func (p *parkedSuccessors) InspectParkedLane(_ context.Context, id string, released bool) (decide.LaneFacts, adapter.ProviderRetries, error) {
	l, ok := p.parked[id]
	if !ok {
		return p.facts[id], adapter.ProviderRetries{}, nil
	}
	if l.facts.Queued == 0 && !l.facts.Errored && !released {
		return decide.LaneFacts{Verified: true}, l.retries, l.err
	}
	return l.facts, l.retries, l.err
}

func (p *parkedSuccessors) CancelLaneRetry(_ context.Context, id string) (bool, error) {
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
	retry := func(n int, in time.Duration) adapter.ProviderRetries {
		return adapter.ProviderRetries{Count: n, NextAt: t0.Add(in)}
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
		"in error":                       {parkedLane{lane(true, 1, 3*time.Hour), retry(1, 3*time.Hour), nil}, yes, quiet, 1, 1, true},
		"listed as idle":                 {parkedLane{lane(false, 1, 3*time.Hour), retry(1, 3*time.Hour), nil}, yes, quiet, 1, 1, true},
		"no reset, a late retry":         {parkedLane{lane(true, 1, 0), retry(1, 3*time.Hour), nil}, yes, quiet, 1, 1, true},
		"no reset, a retry soon":         {parkedLane{lane(true, 1, 0), retry(1, time.Minute), nil}, yes, quiet, 0, 0, true},
		"the reset is near":              {parkedLane{lane(true, 1, 10*time.Minute), retry(1, 10*time.Minute), nil}, yes, quiet, 0, 0, true},
		"a person's message too":         {parkedLane{lane(true, 2, 3*time.Hour), retry(1, 3*time.Hour), nil}, yes, quiet, 0, 0, true},
		"not a usage limit":              {parkedLane{other, retry(1, 3*time.Hour), nil}, yes, quiet, 0, 0, true},
		"the retries cannot be read":     {parkedLane{lane(true, 1, 3*time.Hour), adapter.ProviderRetries{}, errors.New("fictional")}, yes, quiet, 0, 0, false},
		"the cancel is refused":          {parkedLane{lane(true, 1, 3*time.Hour), retry(1, 3*time.Hour), nil}, func(string) (bool, error) { return false, errors.New("fictional refusal") }, quiet, 1, 0, false},
		"nothing left to cancel":         {parkedLane{lane(true, 1, 3*time.Hour), retry(1, 3*time.Hour), nil}, func(string) (bool, error) { return false, nil }, quiet, 1, 0, false},
		"a turn started meanwhile":       {parkedLane{lane(true, 1, 3*time.Hour), retry(1, 3*time.Hour), nil}, yes, decide.ThreadOptions{Read: true, State: decide.Active}, 1, 0, false},
		"a person's message, meanwhile":  {parkedLane{lane(true, 1, 3*time.Hour), retry(1, 3*time.Hour), nil}, yes, decide.ThreadOptions{Read: true, State: decide.Error, Queued: 1}, 1, 0, false},
		"the lane is unreadable at last": {parkedLane{lane(true, 1, 3*time.Hour), retry(1, 3*time.Hour), nil}, yes, decide.ThreadOptions{}, 1, 0, false},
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
	facts.Errored, facts.Queued, facts.ResetsAt = false, 1, t0.Add(3*time.Hour)
	p := &parkedSuccessors{fakeSuccessors: s, after: decide.ThreadOptions{Read: true, State: decide.Idle}}
	p.parked = map[string]parkedLane{"thr_child_00": {facts, adapter.ProviderRetries{Count: 1, NextAt: t0.Add(3 * time.Hour)}, nil}}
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
