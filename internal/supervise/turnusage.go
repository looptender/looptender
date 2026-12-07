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
	r, ok := a.(adapter.TurnUsageReader)
	if !ok || !turnUsageReadDue(d, obs, t.st.Target() == target, t.opts.DryRun) {
		return
	}
	u, ok := r.LatestTurnUsage()
	if !ok {
		return
	}
	if t.st.NoteTurnUsage(target, state.TurnUsageReading{Turn: u.ID, At: t.now, Input: u.Input, CachedInput: u.CachedInput,
		CacheWriteInput: u.CacheWriteInput, Output: u.Output, ReasoningOutput: u.ReasoningOutput}) {
		t.relabelWakeCache(u)
	}
}
