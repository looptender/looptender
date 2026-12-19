package supervise

import (
	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

func turnUsageReadDue(d decide.Decision, obs decide.Observation, sameTarget, dryRun bool) bool {
	if dryRun || !sameTarget || d.Action == decide.Stop {
		return false
	}
	return obs.State == decide.Idle || obs.State == decide.Error
}

func (t *tick) readTurnUsage(a adapter.Adapter, target string, d decide.Decision, obs decide.Observation) {
	if !turnUsageReadDue(d, obs, t.st.Target() == target, t.opts.DryRun) {
		return
	}
	var (
		u        adapter.TurnUsage
		hasUsage bool
	)
	if r, ok := a.(adapter.TurnUsageReader); ok {
		u, hasUsage = r.LatestTurnUsage()
		if hasUsage {
			if t.st.NoteTurnUsage(target, state.TurnUsageReading{Turn: u.ID, At: t.now, Input: u.Input, CachedInput: u.CachedInput,
				CacheWriteInput: u.CacheWriteInput, Output: u.Output, ReasoningOutput: u.ReasoningOutput}) {
				t.relabelWakeCache(u)
			}
		}
	}
	t.recordUsageLedger(a, target, obs, u, hasUsage)
}
