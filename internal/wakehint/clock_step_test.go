package wakehint

import (
	"testing"
	"time"
)

func TestTriggersFromBeforeABackwardClockStepDoNotBlockHints(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	ahead := now.Add(24 * time.Hour)
	policy := Policy{MinInterval: 15 * time.Second, MaxPerHour: 1}
	prev := MarkTriggered(File{Version: Version}, ahead)
	_, res, err := Evaluate(prev, Hint{Source: SourceCLI}, policy, now)
	if err != nil || res.Verdict != VerdictRun {
		t.Fatalf("verdict %s, retry after %s, err %v", res.Verdict, res.RetryAfter, err)
	}
}
