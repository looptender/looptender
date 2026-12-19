package decide

import (
	"math"
	"strings"
	"testing"
	"time"
)

func TestDecideQuotaHoldTable(t *testing.T) {
	base := func() Input {
		return Input{
			Control:  Control{Enabled: true},
			InWindow: true,
			Obs:      Observation{State: Idle, ErrorClass: ErrNone},
			Failover: Failover{Available: false},
			HoldAt: QuotaHold{
				Threshold:        0.80,
				Window:           "seven_day",
				ReadingAvailable: true,
				Used:             0.80,
				ReadingAge:       10 * time.Minute,
				MaxAge:           6 * time.Hour,
				MatchedWindow:    "seven_day",
			},
		}
	}

	cases := []struct {
		name           string
		edit           func(*Input)
		wantAction     Action
		wantReasonPart string
	}{
		{
			name:           "holds at exact threshold boundary",
			edit:           func(_ *Input) {},
			wantAction:     AwaitUser,
			wantReasonPart: "quota window seven_day usage 80% reached hold_at 80%",
		},
		{
			name:           "holds above threshold with unnamed window",
			edit:           func(in *Input) { in.HoldAt.Window = ""; in.HoldAt.MatchedWindow = ""; in.HoldAt.Used = 0.92 },
			wantAction:     AwaitUser,
			wantReasonPart: "quota usage 92% reached hold_at 80%",
		},
		{
			name:           "holds and names matched window when config window omitted",
			edit:           func(in *Input) { in.HoldAt.Window = ""; in.HoldAt.MatchedWindow = "five_hour"; in.HoldAt.Used = 0.85 },
			wantAction:     AwaitUser,
			wantReasonPart: "quota window five_hour usage 85% reached hold_at 80%",
		},
		{
			name:       "below threshold wakes normally",
			edit:       func(in *Input) { in.HoldAt.Used = 0.799 },
			wantAction: Wake,
		},
		{
			name:       "disabled when threshold is zero",
			edit:       func(in *Input) { in.HoldAt.Threshold = 0; in.HoldAt.Used = 1.0 },
			wantAction: Wake,
		},
		{
			name:       "invalid NaN threshold never holds",
			edit:       func(in *Input) { in.HoldAt.Threshold = math.NaN() },
			wantAction: Wake,
		},
		{
			name:       "invalid >1 threshold never holds",
			edit:       func(in *Input) { in.HoldAt.Threshold = 1.1 },
			wantAction: Wake,
		},
		{
			name:       "unavailable reading never holds",
			edit:       func(in *Input) { in.HoldAt.ReadingAvailable = false },
			wantAction: Wake,
		},
		{
			name:       "stale reading never holds",
			edit:       func(in *Input) { in.HoldAt.Stale = true },
			wantAction: Wake,
		},
		{
			name:       "expired reading past max_age never holds",
			edit:       func(in *Input) { in.HoldAt.ReadingAge = 6*time.Hour + time.Second },
			wantAction: Wake,
		},
		{
			name:       "negative reading age never holds",
			edit:       func(in *Input) { in.HoldAt.ReadingAge = -time.Second },
			wantAction: Wake,
		},
		{
			name:       "zero max_age never holds",
			edit:       func(in *Input) { in.HoldAt.MaxAge = 0 },
			wantAction: Wake,
		},
		{
			name:       "NaN used never holds",
			edit:       func(in *Input) { in.HoldAt.Used = math.NaN() },
			wantAction: Wake,
		},
		{
			name:       "Inf used never holds",
			edit:       func(in *Input) { in.HoldAt.Used = math.Inf(1) },
			wantAction: Wake,
		},
		{
			name:       "negative used never holds",
			edit:       func(in *Input) { in.HoldAt.Used = -0.1 },
			wantAction: Wake,
		},
		{
			name:       "out-of-range >1 used never holds",
			edit:       func(in *Input) { in.HoldAt.Used = 1.2 },
			wantAction: Wake,
		},
		{
			name:       "fallback available never holds via hold_at",
			edit:       func(in *Input) { in.Failover.Available = true },
			wantAction: Wake,
		},
		{
			name:       "active turn never interrupted",
			edit:       func(in *Input) { in.Obs.State = Active; in.StallAfter = time.Hour },
			wantAction: None,
		},
		{
			name:       "stop wins over hold_at when active",
			edit:       func(in *Input) { in.Control.Stop = true; in.Obs.State = Active },
			wantAction: Stop,
		},
		{
			name:       "stop wins over hold_at when idle",
			edit:       func(in *Input) { in.Control.Stop = true },
			wantAction: None,
		},
		{
			name:       "disabled wins over hold_at",
			edit:       func(in *Input) { in.Control.Enabled = false },
			wantAction: None,
		},
		{
			name:       "paused wins over hold_at",
			edit:       func(in *Input) { in.Control.Paused = true },
			wantAction: None,
		},
		{
			name:       "completed wins over hold_at",
			edit:       func(in *Input) { in.Control.Completed = true },
			wantAction: None,
		},
		{
			name:       "awaiting user wins over hold_at",
			edit:       func(in *Input) { in.Control.AwaitingUser = true },
			wantAction: None,
		},
		{
			name:       "refusal streak suppresses hold_at",
			edit:       func(in *Input) { in.RefusalStreak = 1 },
			wantAction: Wake,
		},
		{
			name:           "restricted error keeps restricted hold reason",
			edit:           func(in *Input) { in.Obs.State = Error; in.Obs.ErrorClass = ErrRestricted },
			wantAction:     AwaitUser,
			wantReasonPart: RestrictedReason,
		},
		{
			name: "refused error continues in place rather than hold_at",
			edit: func(in *Input) {
				in.Obs.State = Error
				in.Obs.ErrorClass = ErrRefused
				in.SinceRefusal = 5 * time.Minute
			},
			wantAction: Reprompt,
		},
		{
			name:       "outside window wins over hold_at",
			edit:       func(in *Input) { in.InWindow = false },
			wantAction: None,
		},
		{
			name:       "network down wins over hold_at",
			edit:       func(in *Input) { in.NetworkDown = true },
			wantAction: None,
		},
		{
			name:       "queued messages prevent hold_at",
			edit:       func(in *Input) { in.Obs.Queued = 1 },
			wantAction: None,
		},
		{
			name:       "background work prevents hold_at",
			edit:       func(in *Input) { in.Obs.Background = 1 },
			wantAction: None,
		},
		{
			name:           "budget limit takes precedence over hold_at",
			edit:           func(in *Input) { in.MaxTokens = 100; in.LedgerTokens = 100 },
			wantAction:     AwaitUser,
			wantReasonPart: TokenLimitReason,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := base()
			tc.edit(&in)
			got := Decide(in)
			if got.Action != tc.wantAction {
				t.Fatalf("Decide() = %+v, want Action=%s", got, tc.wantAction)
			}
			if tc.wantReasonPart != "" && !strings.Contains(got.Reason, tc.wantReasonPart) {
				t.Fatalf("Decide().Reason = %q, want substring %q", got.Reason, tc.wantReasonPart)
			}
		})
	}
}
