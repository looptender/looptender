package runner

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/looptender/looptender/internal/adapter"
)

const grokACPUsageName = "acp-grok-usage.json"

type grokUsageRecord struct {
	Version int             `json:"version"`
	Turn    string          `json:"turn"`
	Counts  turnUsageCounts `json:"counts"`
}

func grokPromptUsage(result json.RawMessage) turnUsageCounts {
	payload, err := cursorObject(result)
	if err != nil {
		return turnUsageCounts{}
	}
	meta, err := cursorObject(payload["_meta"])
	if err != nil {
		return turnUsageCounts{}
	}
	usage, err := cursorObject(meta["usage"])
	if err != nil {
		return turnUsageCounts{}
	}
	if raw, ok := usage["usageIsIncomplete"]; ok && string(raw) != "false" {
		return turnUsageCounts{}
	}
	counts := turnUsageCounts{
		Input:           tokenCount(usage["inputTokens"]),
		CachedInput:     tokenCount(usage["cachedReadTokens"]),
		CacheWriteInput: tokenCount(usage["cacheCreationTokens"]),
		Output:          tokenCount(usage["outputTokens"]),
		ReasoningOutput: tokenCount(usage["reasoningTokens"]),
	}
	counts.Input = withoutCountedParts(counts.Input, counts.CachedInput, counts.CacheWriteInput)
	counts.Output = withoutCountedParts(counts.Output, counts.ReasoningOutput)
	return counts
}

func withoutCountedParts(whole *int64, parts ...*int64) *int64 {
	if whole == nil {
		return nil
	}
	rest := *whole
	for _, part := range parts {
		if part != nil {
			rest -= *part
		}
	}
	if rest < 0 {
		return whole
	}
	return &rest
}

func (d Dir) saveGrokUsage(turn string, counts turnUsageCounts) error {
	if !counts.hasAny() {
		return nil
	}
	b, err := json.Marshal(grokUsageRecord{Version: 1, Turn: turn, Counts: counts})
	if err != nil {
		return err
	}
	_, err = d.publishAntigravityOnce(grokACPUsageName, b)
	return err
}

func (d Dir) grokUsage(turn string) (turnUsageCounts, bool) {
	fields, err := d.readAntigravityObject(grokACPUsageName, 3)
	if err != nil || fields == nil || string(fields["version"]) != "1" || !acpStringEquals(fields, "turn", turn) {
		return turnUsageCounts{}, false
	}
	var counts turnUsageCounts
	if json.Unmarshal(fields["counts"], &counts) != nil || !counts.valid() || !counts.hasAny() {
		return turnUsageCounts{}, false
	}
	return counts, true
}

func (a *Antigravity) LatestTurnUsage() (adapter.TurnUsage, bool) {
	if a.cfg.Profile != ACPProfileGrok {
		return adapter.TurnUsage{}, false
	}
	v, err := a.view()
	if err != nil || !v.hasTurn || !v.hasOut || v.st.Phase != Finished {
		return adapter.TurnUsage{}, false
	}
	counts, ok := v.turnDir.grokUsage(v.turn)
	if !ok {
		return adapter.TurnUsage{}, false
	}
	sum := sha256.Sum256([]byte(v.turn))
	return counts.toTurnUsage(hex.EncodeToString(sum[:16])), true
}
