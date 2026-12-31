package supervise

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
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
