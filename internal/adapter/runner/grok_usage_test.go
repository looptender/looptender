package runner

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
)

const grokPromptUsed = `{"jsonrpc":"2.0","id":"keepgoing-prompt","result":{"stopReason":"end_turn","_meta":{"modelId":"grok-example","totalTokens":1234,"usage":{"inputTokens":1200,"outputTokens":34,"totalTokens":1234,"cachedReadTokens":1000,"cacheCreationTokens":0,"reasoningTokens":5,"numTurns":1}}}}`

func TestGrokTurnUsageReadsOnlyTypedCounts(t *testing.T) {
	n := func(v int64) *int64 { return &v }
	full := turnUsageCounts{Input: n(1200), CachedInput: n(1000), CacheWriteInput: n(0), Output: n(34), ReasoningOutput: n(5)}
	withoutInput := full
	withoutInput.Input = nil
	for name, tc := range map[string]struct {
		frame string
		want  turnUsageCounts
	}{
		"all counts":         {grokPromptUsed, full},
		"marked complete":    {strings.Replace(grokPromptUsed, `"numTurns":1`, `"usageIsIncomplete":false`, 1), full},
		"marked incomplete":  {strings.Replace(grokPromptUsed, `"numTurns":1`, `"usageIsIncomplete":true`, 1), turnUsageCounts{}},
		"a count as text":    {strings.Replace(grokPromptUsed, `"inputTokens":1200`, `"inputTokens":"1200"`, 1), withoutInput},
		"a negative count":   {strings.Replace(grokPromptUsed, `"inputTokens":1200`, `"inputTokens":-1`, 1), withoutInput},
		"usage is not typed": {strings.Replace(grokPromptUsed, `"usage":{`, `"other":{`, 1), turnUsageCounts{}},
		"no usage":           {grokPromptOK, turnUsageCounts{}},
	} {
		got, err, _ := grokExchange(t, "", GrokACPSettings{}, grokInit, grokOpened(grokSession, "grok-example"), tc.frame)
		if err != nil || !got.TurnReturned || !reflect.DeepEqual(got.Usage, tc.want) {
			t.Errorf("%s: usage %+v, returned %v, err %v", name, got.Usage, got.TurnReturned, err)
		}
	}
}

func TestGrokRunnerReportsATurnsTokenCounts(t *testing.T) {
	for _, tc := range []struct {
		mode string
		want bool
	}{{"used", true}, {"", false}, {"limited_retry_state", false}} {
		t.Run("mode "+tc.mode, func(t *testing.T) {
			a := newGrokRunner(t, tc.mode, true)
			if _, ok := a.LatestTurnUsage(); ok {
				t.Fatal("counts before any turn")
			}
			if err := a.Send(context.Background(), "fictional task", adapter.ModeAuto); err != nil {
				t.Fatal(err)
			}
			if obs := settle(t, a); tc.want && obs.State != decide.Idle {
				t.Fatalf("observation %+v", obs)
			}
			first, ok := a.LatestTurnUsage()
			if ok != tc.want {
				t.Fatalf("usage %+v %v", first, ok)
			}
			if !ok {
				return
			}
			if first.ID == "" || first.Input == nil || *first.Input != 1200 || *first.CachedInput != 1000 || *first.Output != 34 {
				t.Fatalf("usage %+v", first)
			}
			if again, _ := a.LatestTurnUsage(); again.ID != first.ID {
				t.Fatal("a repeated read named another turn")
			}
			if err := a.Send(context.Background(), "fictional task", adapter.ModeAuto); err != nil {
				t.Fatal(err)
			}
			settle(t, a)
			if next, ok := a.LatestTurnUsage(); !ok || next.ID == first.ID {
				t.Fatalf("the next turn was not named apart: %+v %v", next, ok)
			}
			other := *a
			other.cfg.Profile = ACPProfileGeneric
			if _, ok := other.LatestTurnUsage(); ok {
				t.Fatal("another profile reported Grok Build counts")
			}
		})
	}
}
