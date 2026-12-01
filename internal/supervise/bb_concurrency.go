package supervise

import (
	"context"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/bb"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

const (
	bbConcurrencyRefreshNormal     = 15 * time.Minute
	bbConcurrencyRefreshOverloaded = 2 * time.Minute
	bbConcurrencyReadTimeout       = 2 * time.Second
	bbConcurrencyMinBudget         = 200 * time.Millisecond
)

// refreshBBConcurrency best-effort refreshes bb-concurrency.json during an
// active, non-dry-run BB check that already observed BB. It is rate-limited
// and fail-open: errors never warn, fail the tick, or alter decisions.
func (t *tick) refreshBBConcurrency(a adapter.Adapter) {
	if t.opts.DryRun {
		return
	}
	ba, ok := a.(*bb.Adapter)
	if !ok {
		return
	}
	interval := bbConcurrencyRefreshNormal
	if t.admission.Defer || (t.res != nil && t.res.Admission != nil && (t.res.Admission.Level == decide.LoadHigh || t.res.Admission.Level == decide.LoadOverloaded)) {
		interval = bbConcurrencyRefreshOverloaded
	}
	if prev, err := state.LoadBBConcurrency(t.loop.StateDir); err == nil && prev != nil {
		if age := t.now.Sub(prev.CheckedAt); age >= 0 && age < interval {
			return
		}
	}
	limit := min(bbConcurrencyReadTimeout, t.left()-minReportTime)
	if limit < bbConcurrencyMinBudget {
		return
	}
	ctx, cancel := context.WithTimeout(t.ctx, limit)
	defer cancel()
	lim, err := ba.ReadConcurrencyLimit(ctx, ba.ObservedHostID())
	if err != nil {
		return
	}
	_ = state.SaveBBConcurrency(t.loop.StateDir, &state.BBConcurrency{
		CheckedAt:            t.now.UTC(),
		HostID:               lim.HostID,
		HostStatus:           lim.HostStatus,
		EffectiveLimit:       lim.EffectiveLimit,
		AutomaticLimit:       lim.AutomaticLimit,
		AvailableParallelism: lim.AvailableParallelism,
		Override:             lim.Override,
		GlobalLimit:          lim.GlobalLimit,
	})
}
