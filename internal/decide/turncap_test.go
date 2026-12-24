package decide

import (
	"testing"
	"time"

	"github.com/looptender/looptender/internal/evidence"
)

func TestATurnStoppedByItsCapChangesOnlyTheWording(t *testing.T) {
	const ceiling = SpendCeiling + ": example"
	capped := evidence.Detail{Source: "claude_result", Category: "error_max_budget_usd", Code: "budget_exhausted", ExitCode: evidence.Number(1)}
	for name, tc := range map[string]struct {
		detail         evidence.Detail
		class          ErrorClass
		reprompt, hold string
	}{
		"both values":                   {capped, ErrUnknown, TurnCapReason, TurnCapHoldReason},
		"the subtype alone":             {evidence.Detail{Source: "claude_result", Category: "error_max_budget_usd", Code: "unavailable"}, ErrUnknown, TurnCapReason, TurnCapHoldReason},
		"an ordinary unknown error":     {evidence.Detail{Source: "claude_result", Category: "unavailable", Code: "unavailable"}, ErrUnknown, "error: unknown", "error persisted after re-prompts"},
		"no evidence":                   {evidence.Detail{}, ErrUnknown, "error: unknown", "error persisted after re-prompts"},
		"the same words from elsewhere": {evidence.Detail{Source: "process_json", Category: "error_max_budget_usd", Code: "budget_exhausted"}, ErrUnknown, "error: unknown", "error persisted after re-prompts"},
		"a known class":                 {capped, ErrNetwork, "error: network", "error persisted after re-prompts"},
	} {
		in := base()
		in.Obs = Observation{State: Error, ErrorClass: tc.class}
		in.Backoff, in.SinceLastReprompt = 10*time.Minute, time.Hour
		in.Failover = Failover{Available: true, Eligible: tc.class == ErrUnknown}
		for n := 0; n <= in.MaxReprompts; n++ {
			for _, gate := range []*SpendGate{nil, {RemainingUSD: 1}, {Hold: true, Reason: ceiling}} {
				for _, since := range []time.Duration{time.Minute, time.Hour} {
					in.Reprompts, in.MeteredTurn, in.SinceLastReprompt = n, gate, since
					plain := in
					in.Obs.Evidence = tc.detail
					got, want := Decide(in), Decide(plain)
					held := gate != nil && gate.Hold
					switch {
					case got.Action == Reprompt:
						want.Reason = tc.reprompt
					case got.EpisodeSpent && held && tc.hold == TurnCapHoldReason:
						want.Reason = ceiling
					case got.EpisodeSpent:
						want.Reason = tc.hold
					}
					if got != want {
						t.Errorf("%s, %d re-prompts, gate %+v, since %s: %+v, want %+v", name, n, gate, since, got, want)
					}
				}
			}
		}
	}
}
