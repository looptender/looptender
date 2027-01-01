package runner

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

const grokPromptUsed = `{"jsonrpc":"2.0","id":"keepgoing-prompt","result":{"stopReason":"end_turn","_meta":{"modelId":"grok-example","totalTokens":1234,"usage":{"inputTokens":1200,"outputTokens":34,"totalTokens":1234,"cachedReadTokens":1000,"cacheCreationTokens":0,"reasoningTokens":5,"numTurns":1}}}}`

func TestGrokTurnUsageReadsOnlyTypedCounts(t *testing.T) {
	n := func(v int64) *int64 { return &v }
	full := turnUsageCounts{Input: n(200), CachedInput: n(1000), CacheWriteInput: n(0), Output: n(29), ReasoningOutput: n(5)}
	withoutInput := full
	withoutInput.Input = nil
	written := full
	written.Input, written.CacheWriteInput = n(50), n(150)
	separate := full
	separate.Output, separate.ReasoningOutput = n(34), n(50)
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
		"cache writes":       {strings.Replace(grokPromptUsed, `"cacheCreationTokens":0`, `"cacheCreationTokens":150`, 1), written},
		"reasoning apart":    {strings.Replace(grokPromptUsed, `"reasoningTokens":5`, `"reasoningTokens":50`, 1), separate},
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
			if first.ID == "" || first.Input == nil || *first.Input != 200 || *first.CachedInput != 1000 || *first.Output != 29 {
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

func TestGrokTurnCountsEachTokenOnce(t *testing.T) {
	got, err, _ := grokExchange(t, "", GrokACPSettings{}, grokInit, grokOpened(grokSession, "grok-example"), grokPromptUsed)
	if err != nil {
		t.Fatal(err)
	}
	var ledger state.UsageLedger
	if !ledger.Record(state.UsageLedgerEntry{At: time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC), Target: "primary", TurnID: "turn-a", Input: got.Usage.Input, CachedInput: got.Usage.CachedInput, CacheWriteInput: got.Usage.CacheWriteInput, Output: got.Usage.Output, ReasoningOutput: got.Usage.ReasoningOutput}) {
		t.Fatal("the turn was not recorded")
	}
	if total := ledger.Totals.TotalTokens(); total != 1234 {
		t.Fatalf("the token limit counts %d tokens, the agent reported 1234", total)
	}
}
