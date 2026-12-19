package decide

import (
	"strings"
	"testing"
	"time"
)

func TestBudgetLimitsTable(t *testing.T) {
	base := func() Input {
		return Input{
			Control:         Control{Enabled: true},
			InWindow:        true,
			Obs:             Observation{State: Idle},
			StallAfter:      30 * time.Minute,
			MinWakeInterval: 30 * time.Minute,
			MaxNudges:       3,
			MaxReprompts:    3,
		}
	}

	cases := []struct {
		name       string
		edit       func(*Input)
		wantAction Action
		wantReason string
		wantHold   bool
	}{
		{
			name: "zero disables both limits even with large ledger totals",
			edit: func(in *Input) {
				in.LedgerTokens = 5_000_000
				in.LedgerCostUSD = 999.99
			},
			wantAction: Wake,
			wantReason: IdleWakeReason,
		},
		{
			name: "zero max_tokens disables token limit while cost stays below cap",
			edit: func(in *Input) {
				in.LedgerTokens = 5_000_000
				in.LedgerCostUSD = 1.50
				in.MaxCostEstimate = 2.00
			},
			wantAction: Wake,
			wantReason: IdleWakeReason,
		},
		{
			name: "zero max_cost_estimate disables cost limit while tokens stay below cap",
			edit: func(in *Input) {
				in.LedgerTokens = 99_999
				in.MaxTokens = 100_000
				in.LedgerCostUSD = 500.0
			},
			wantAction: Wake,
			wantReason: IdleWakeReason,
		},
		{
			name: "exact token boundary holds at idle turn end",
			edit: func(in *Input) {
				in.LedgerTokens = 100_000
				in.MaxTokens = 100_000
			},
			wantAction: AwaitUser,
			wantReason: TokenLimitReason,
			wantHold:   true,
		},
		{
			name: "cache-only token total above max_tokens holds at idle turn end",
			edit: func(in *Input) {
				in.LedgerTokens = 120_000
				in.MaxTokens = 100_000
			},
			wantAction: AwaitUser,
			wantReason: TokenLimitReason,
			wantHold:   true,
		},
		{
			name: "token limit holds at error turn end",
			edit: func(in *Input) {
				in.Obs = Observation{State: Error, ErrorClass: ErrUnknown}
				in.LedgerTokens = 100_001
				in.MaxTokens = 100_000
			},
			wantAction: AwaitUser,
			wantReason: TokenLimitReason,
			wantHold:   true,
		},
		{
			name: "exact cost boundary holds at idle turn end",
			edit: func(in *Input) {
				in.LedgerCostUSD = 5.0
				in.MaxCostEstimate = 5.0
			},
			wantAction: AwaitUser,
			wantReason: CostLimitReason,
			wantHold:   true,
		},
		{
			name: "cost above cap holds at error turn end",
			edit: func(in *Input) {
				in.Obs = Observation{State: Error, ErrorClass: ErrUnknown}
				in.LedgerCostUSD = 5.01
				in.MaxCostEstimate = 5.0
			},
			wantAction: AwaitUser,
			wantReason: CostLimitReason,
			wantHold:   true,
		},
		{
			name: "active turn is never cancelled even when over token and cost limits",
			edit: func(in *Input) {
				in.Obs = Observation{State: Active}
				in.LedgerTokens = 999_999
				in.MaxTokens = 100
				in.LedgerCostUSD = 99.0
				in.MaxCostEstimate = 1.0
			},
			wantAction: None,
			wantReason: "active",
		},
		{
			name: "stop wins over crossed budget limits on idle",
			edit: func(in *Input) {
				in.Control.Stop = true
				in.LedgerTokens = 999_999
				in.MaxTokens = 100
				in.LedgerCostUSD = 99.0
				in.MaxCostEstimate = 1.0
			},
			wantAction: None,
			wantReason: "stop requested; session not running",
		},
		{
			name: "stop wins over crossed budget limits on active",
			edit: func(in *Input) {
				in.Control.Stop = true
				in.Obs = Observation{State: Active}
				in.LedgerTokens = 999_999
				in.MaxTokens = 100
				in.LedgerCostUSD = 99.0
				in.MaxCostEstimate = 1.0
			},
			wantAction: Stop,
			wantReason: "stop requested",
		},
		{
			name: "pause wins over crossed budget limits",
			edit: func(in *Input) {
				in.Control.Paused = true
				in.LedgerTokens = 999_999
				in.MaxTokens = 100
				in.LedgerCostUSD = 99.0
				in.MaxCostEstimate = 1.0
			},
			wantAction: None,
			wantReason: "paused",
		},
		{
			name: "disabled wins over crossed budget limits",
			edit: func(in *Input) {
				in.Control.Enabled = false
				in.LedgerTokens = 999_999
				in.MaxTokens = 100
			},
			wantAction: None,
			wantReason: "disabled",
		},
		{
			name: "awaiting_user wins over crossed budget limits",
			edit: func(in *Input) {
				in.Control.AwaitingUser = true
				in.LedgerTokens = 999_999
				in.MaxTokens = 100
			},
			wantAction: None,
			wantReason: "awaiting user",
		},
		{
			name: "completed wins over crossed budget limits",
			edit: func(in *Input) {
				in.Control.Completed = true
				in.LedgerTokens = 999_999
				in.MaxTokens = 100
			},
			wantAction: None,
			wantReason: "completed",
		},
		{
			name: "observed_only wins over crossed budget limits",
			edit: func(in *Input) {
				in.ObservedOnly = true
				in.LedgerTokens = 999_999
				in.MaxTokens = 100
			},
			wantAction: None,
			wantReason: observedReason(Observation{State: Idle}),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := base()
			tc.edit(&in)
			got := Decide(in)
			if got.Action != tc.wantAction || got.Reason != tc.wantReason || got.BudgetLimitHold != tc.wantHold {
				t.Fatalf("Decide() = (%q, %q, hold=%t), want (%q, %q, hold=%t)",
					got.Action, got.Reason, got.BudgetLimitHold, tc.wantAction, tc.wantReason, tc.wantHold)
			}
		})
	}

	if !strings.Contains(TokenLimitReason, "cache") {
		t.Fatalf("TokenLimitReason should mention cache tokens: %q", TokenLimitReason)
	}
	if !strings.Contains(CostLimitReason, "runner-reported") {
		t.Fatalf("CostLimitReason should mention runner-reported cost estimates: %q", CostLimitReason)
	}
}
