package supervise

import (
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/state"
)

func (t *tick) runProbe(c config.Candidate, tier probe.Tier, timeout time.Duration) probe.Result {
	r := t.opts.Probe(t.ctx, c, tier, timeout)
	t.recordProbeHistory(c, tier, r)
	return r
}

func (t *tick) recordProbeHistory(c config.Candidate, tier probe.Tier, r probe.Result) {
	if t.opts.DryRun {
		return
	}
	at := r.At
	if at.IsZero() {
		at = t.now
	}
	recTier := string(r.Tier)
	if recTier == "" {
		recTier = string(tier)
	}
	kind := r.Kind
	if kind == "" {
		kind = c.Probe.Kind
	}
	model := r.Model
	if model == "" {
		model = c.ProbeModel(tier == probe.Exact)
	}
	rec := state.ProbeHistoryRecord{
		At:         at,
		Candidate:  c.ID,
		Tier:       recTier,
		Kind:       kind,
		Model:      model,
		OK:         r.OK,
		LatencyMs:  r.LatencyMs,
		ErrorClass: r.ErrorClass,
		CostUSD:    r.CostUSD,
	}
	if r.Tokens != nil {
		rec.Input = r.Tokens.Input
		rec.Output = r.Tokens.Output
		rec.CacheRead = r.Tokens.CachedInput
		rec.CacheWrite = r.Tokens.CacheWriteInput
		rec.Reasoning = r.Tokens.ReasoningOutput
	}
	if err := state.RecordProbeHistory(t.loop.StateDir, rec); err != nil {
		t.warn("probe history could not be recorded: %v", err)
	}
}
