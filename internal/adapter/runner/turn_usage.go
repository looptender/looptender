package runner

import (
	"encoding/json"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/snapshot"
)

const (
	turnUsageWatermarkFile    = "codex-turn-usage.json"
	turnUsageWatermarkVersion = 1
)

type turnUsageCounts struct {
	Input           *int64 `json:"input,omitempty"`
	CachedInput     *int64 `json:"cachedInput,omitempty"`
	CacheWriteInput *int64 `json:"cacheWriteInput,omitempty"`
	Output          *int64 `json:"output,omitempty"`
	ReasoningOutput *int64 `json:"reasoningOutput,omitempty"`
}

type turnUsageWatermark struct {
	Version          int             `json:"version"`
	SessionID        string          `json:"sessionId,omitempty"`
	LastTurnID       string          `json:"lastTurnId,omitempty"`
	LastRaw          turnUsageCounts `json:"lastRaw,omitempty"`
	LastDelta        turnUsageCounts `json:"lastDelta,omitempty"`
	HasDelta         bool            `json:"hasDelta,omitempty"`
	PendingSessionID string          `json:"pendingSessionId,omitempty"`
	PendingTurnKey   string          `json:"pendingTurnKey,omitempty"`
}

func countsFromTurnUsage(u adapter.TurnUsage) turnUsageCounts {
	return turnUsageCounts{
		Input:           cloneInt64(u.Input),
		CachedInput:     cloneInt64(u.CachedInput),
		CacheWriteInput: cloneInt64(u.CacheWriteInput),
		Output:          cloneInt64(u.Output),
		ReasoningOutput: cloneInt64(u.ReasoningOutput),
	}
}

func (c turnUsageCounts) toTurnUsage(id string) adapter.TurnUsage {
	return adapter.TurnUsage{
		ID:              id,
		Input:           cloneInt64(c.Input),
		CachedInput:     cloneInt64(c.CachedInput),
		CacheWriteInput: cloneInt64(c.CacheWriteInput),
		Output:          cloneInt64(c.Output),
		ReasoningOutput: cloneInt64(c.ReasoningOutput),
	}
}

func (c turnUsageCounts) hasAny() bool {
	return c.Input != nil || c.CachedInput != nil || c.CacheWriteInput != nil || c.Output != nil || c.ReasoningOutput != nil
}

func (c turnUsageCounts) valid() bool {
	for _, v := range []*int64{c.Input, c.CachedInput, c.CacheWriteInput, c.Output, c.ReasoningOutput} {
		if v != nil && (*v < 0 || *v > MaxTurnTokens) {
			return false
		}
	}
	return true
}

func cloneInt64(v *int64) *int64 {
	if v == nil {
		return nil
	}
	n := *v
	return &n
}

func diffCount(prev, cur *int64) (delta, nextRaw *int64) {
	if cur == nil {
		return nil, cloneInt64(prev)
	}
	if prev == nil {
		return cloneInt64(cur), cloneInt64(cur)
	}
	if *cur < *prev {
		return nil, cloneInt64(cur)
	}
	d := *cur - *prev
	return &d, cloneInt64(cur)
}

func diffTurnUsageCounts(prev, cur turnUsageCounts) (delta, nextRaw turnUsageCounts) {
	delta.Input, nextRaw.Input = diffCount(prev.Input, cur.Input)
	delta.CachedInput, nextRaw.CachedInput = diffCount(prev.CachedInput, cur.CachedInput)
	delta.CacheWriteInput, nextRaw.CacheWriteInput = diffCount(prev.CacheWriteInput, cur.CacheWriteInput)
	delta.Output, nextRaw.Output = diffCount(prev.Output, cur.Output)
	delta.ReasoningOutput, nextRaw.ReasoningOutput = diffCount(prev.ReasoningOutput, cur.ReasoningOutput)
	return delta, nextRaw
}

func (d Dir) loadTurnUsageWatermark() (turnUsageWatermark, bool) {
	b, err := snapshot.ReadRecord(d.path(turnUsageWatermarkFile))
	if err != nil {
		return turnUsageWatermark{}, false
	}
	var wm turnUsageWatermark
	if json.Unmarshal(b, &wm) != nil || wm.Version != turnUsageWatermarkVersion {
		return turnUsageWatermark{}, false
	}
	if !wm.LastRaw.valid() || !wm.LastDelta.valid() {
		return turnUsageWatermark{}, false
	}
	return wm, true
}

func (d Dir) saveTurnUsageWatermark(wm turnUsageWatermark) {
	wm.Version = turnUsageWatermarkVersion
	if b, err := json.Marshal(wm); err == nil {
		_ = snapshot.WriteFileAtomic(d.path(turnUsageWatermarkFile), append(b, '\n'), 0o600, false)
	}
}

func (d Dir) noteCumulativeResume(session, key string) {
	if session == "" || key == "" {
		return
	}
	wm, ok := d.loadTurnUsageWatermark()
	if ok && wm.SessionID == session && wm.LastTurnID != "" {
		return
	}
	wm.PendingSessionID = session
	wm.PendingTurnKey = key
	d.saveTurnUsageWatermark(wm)
}

func (h *Headless) cumulativeTurnUsageDelta(st Status, r Reading, id string, raw adapter.TurnUsage) (adapter.TurnUsage, bool) {
	sessionID := r.Session
	if sessionID == "" {
		if s, lost := h.session(); !lost {
			sessionID = s
		}
	}
	if sessionID == "" {
		raw.ID = id
		return raw, true
	}
	cur := countsFromTurnUsage(raw)
	wm, ok := h.dir.loadTurnUsageWatermark()
	if ok && wm.SessionID == sessionID && wm.LastTurnID == id {
		if !wm.HasDelta {
			return adapter.TurnUsage{}, false
		}
		return wm.LastDelta.toTurnUsage(id), true
	}
	if ok && wm.SessionID == sessionID && wm.LastTurnID != "" {
		delta, nextRaw := diffTurnUsageCounts(wm.LastRaw, cur)
		hasDelta := delta.hasAny()
		h.dir.saveTurnUsageWatermark(turnUsageWatermark{
			SessionID:  sessionID,
			LastTurnID: id,
			LastRaw:    nextRaw,
			LastDelta:  delta,
			HasDelta:   hasDelta,
		})
		if !hasDelta {
			return adapter.TurnUsage{}, false
		}
		return delta.toTurnUsage(id), true
	}
	if ok && wm.PendingTurnKey != "" && wm.PendingTurnKey == st.Record.StopKey && wm.PendingSessionID == sessionID {
		h.dir.saveTurnUsageWatermark(turnUsageWatermark{
			SessionID:  sessionID,
			LastTurnID: id,
			LastRaw:    cur,
			HasDelta:   false,
		})
		return adapter.TurnUsage{}, false
	}
	h.dir.saveTurnUsageWatermark(turnUsageWatermark{
		SessionID:  sessionID,
		LastTurnID: id,
		LastRaw:    cur,
		LastDelta:  cur,
		HasDelta:   true,
	})
	return cur.toTurnUsage(id), true
}
