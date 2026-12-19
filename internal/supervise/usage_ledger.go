package supervise

import (
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

func (t *tick) recordUsageLedger(a adapter.Adapter, target string, obs decide.Observation, u adapter.TurnUsage, hasUsage bool) {
	if !hasUsage {
		if r, ok := a.(adapter.UsageLedgerReader); ok {
			u, hasUsage = r.LatestLedgerTurnUsage()
		}
	}
	entry := state.UsageLedgerEntry{
		At:     t.now,
		Target: target,
	}
	if hasUsage && u.ID != "" {
		entry.TurnID = u.ID
		entry.Input = u.Input
		entry.CachedInput = u.CachedInput
		entry.CacheWriteInput = u.CacheWriteInput
		entry.Output = u.Output
		entry.ReasoningOutput = u.ReasoningOutput
		entry.CostUSD = u.CostUSD
	} else {
		switch {
		case settledTurnID(a) != "":
			entry.TurnID = "turn:" + settledTurnID(a)
		case !obs.TurnCompletedAt.IsZero():
			entry.TurnID = "completed:" + obs.TurnCompletedAt.UTC().Format(time.RFC3339Nano)
		case t.st.LastState == string(decide.Active):
			entry.TurnID = "settled:" + t.now.UTC().Format(time.RFC3339Nano)
		default:
			return
		}
	}
	if err := state.RecordUsageLedger(t.loop.StateDir, entry); err != nil {
		t.warn("usage ledger could not be recorded: %v", err)
	}
}

func settledTurnID(a adapter.Adapter) string {
	r, ok := a.(adapter.TurnRecorder)
	if !ok {
		return ""
	}
	id, ok := r.LastTurn()
	if !ok {
		return ""
	}
	return id
}
