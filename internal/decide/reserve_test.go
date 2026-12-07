package decide

import (
	"math"
	"testing"
	"time"
)

func TestValidPersonalReservePercent(t *testing.T) {
	for _, pct := range []int{0, 5, 10, 15, 20, 25, 30, 35, 40, 45, 50} {
		if !ValidPersonalReservePercent(pct) {
			t.Fatalf("ValidPersonalReservePercent(%d) = false, want true", pct)
		}
	}
	for _, pct := range []int{-5, -1, 1, 3, 7, 51, 55, 100} {
		if ValidPersonalReservePercent(pct) {
			t.Fatalf("ValidPersonalReservePercent(%d) = true, want false", pct)
		}
	}
}

func TestEvaluateReserveWindowsTable(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	readAt := now.Add(-10 * time.Minute)
	shortReset := now.Add(2 * time.Hour)
	weekReset := now.Add(7 * 24 * time.Hour)
	pastReset := now.Add(-time.Minute)

	cases := []struct {
		name       string
		windows    []ReserveWindow
		reserve    float64
		readingAt  time.Time
		maxAge     time.Duration
		wantBreach bool
		wantClear  bool
		wantStale  bool
		wantWin    string
		wantReset  *time.Time
	}{
		{
			name:       "exact 20 percent reserve boundary breaches",
			windows:    []ReserveWindow{{Key: "five_hour", Used: 0.80, ResetsAt: &shortReset}},
			reserve:    0.20,
			readingAt:  readAt,
			maxAge:     6 * time.Hour,
			wantBreach: true,
			wantClear:  false,
			wantWin:    "five_hour",
			wantReset:  &shortReset,
		},
		{
			name:       "exact 30 percent reserve IEEE754 boundary breaches",
			windows:    []ReserveWindow{{Key: "seven_day", Used: 0.70, ResetsAt: &weekReset}},
			reserve:    0.30,
			readingAt:  readAt,
			maxAge:     6 * time.Hour,
			wantBreach: true,
			wantClear:  false,
			wantWin:    "seven_day",
			wantReset:  &weekReset,
		},
		{
			name:       "inside +5 percent hysteresis band does not breach and does not clear",
			windows:    []ReserveWindow{{Key: "five_hour", Used: 0.78, ResetsAt: &shortReset}},
			reserve:    0.20,
			readingAt:  readAt,
			maxAge:     6 * time.Hour,
			wantBreach: false,
			wantClear:  false,
			wantWin:    "five_hour",
		},
		{
			name:       "just inside hysteresis band 75.1 percent does not clear",
			windows:    []ReserveWindow{{Key: "five_hour", Used: 0.751, ResetsAt: &shortReset}},
			reserve:    0.20,
			readingAt:  readAt,
			maxAge:     6 * time.Hour,
			wantBreach: false,
			wantClear:  false,
			wantWin:    "five_hour",
		},
		{
			name:       "exact +5 percent hysteresis clearance clears",
			windows:    []ReserveWindow{{Key: "five_hour", Used: 0.75, ResetsAt: &shortReset}},
			reserve:    0.20,
			readingAt:  readAt,
			maxAge:     6 * time.Hour,
			wantBreach: false,
			wantClear:  true,
			wantWin:    "five_hour",
		},
		{
			name: "multi-window picks most constrained window and latest breached reset",
			windows: []ReserveWindow{
				{Key: "five_hour", Used: 0.90, ResetsAt: &shortReset},
				{Key: "seven_day", Used: 0.82, ResetsAt: &weekReset},
			},
			reserve:    0.20,
			readingAt:  readAt,
			maxAge:     6 * time.Hour,
			wantBreach: true,
			wantClear:  false,
			wantWin:    "five_hour",
			wantReset:  &weekReset,
		},
		{
			name: "multi-window fails hysteresis if any window stays in band",
			windows: []ReserveWindow{
				{Key: "five_hour", Used: 0.10, ResetsAt: &shortReset},
				{Key: "seven_day", Used: 0.78, ResetsAt: &weekReset},
			},
			reserve:    0.20,
			readingAt:  readAt,
			maxAge:     6 * time.Hour,
			wantBreach: false,
			wantClear:  false,
			wantWin:    "seven_day",
		},
		{
			name:       "ended windows mark evaluation stale",
			windows:    []ReserveWindow{{Key: "five_hour", Used: 0.99, ResetsAt: &pastReset}},
			reserve:    0.20,
			readingAt:  readAt,
			maxAge:     6 * time.Hour,
			wantBreach: false,
			wantClear:  false,
			wantStale:  true,
		},
		{
			name:       "stale reading age fails closed",
			windows:    []ReserveWindow{{Key: "five_hour", Used: 0.95, ResetsAt: &shortReset}},
			reserve:    0.20,
			readingAt:  now.Add(-7 * time.Hour),
			maxAge:     6 * time.Hour,
			wantBreach: false,
			wantClear:  false,
			wantStale:  true,
		},
		{
			name:       "future reading timestamp fails closed",
			windows:    []ReserveWindow{{Key: "five_hour", Used: 0.95, ResetsAt: &shortReset}},
			reserve:    0.20,
			readingAt:  now.Add(time.Minute),
			maxAge:     6 * time.Hour,
			wantBreach: false,
			wantClear:  false,
			wantStale:  true,
		},
		{
			name: "malformed windows skipped while valid window evaluated",
			windows: []ReserveWindow{
				{Key: "bad_nan", Used: math.NaN(), ResetsAt: &shortReset},
				{Key: "bad_high", Used: 1.5, ResetsAt: &shortReset},
				{Key: "bad_neg", Used: -0.1, ResetsAt: &shortReset},
				{Key: "good", Used: 0.50, ResetsAt: &shortReset},
			},
			reserve:    0.20,
			readingAt:  readAt,
			maxAge:     6 * time.Hour,
			wantBreach: false,
			wantClear:  true,
			wantWin:    "good",
		},
		{
			name:       "zero reserve is off",
			windows:    []ReserveWindow{{Key: "five_hour", Used: 0.99, ResetsAt: &shortReset}},
			reserve:    0,
			readingAt:  readAt,
			maxAge:     6 * time.Hour,
			wantBreach: false,
			wantClear:  true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := EvaluateReserveWindows(tc.windows, tc.reserve, tc.readingAt, now, tc.maxAge)
			if got.Breached != tc.wantBreach || got.ClearWithHysteresis != tc.wantClear || got.Stale != tc.wantStale || got.MostConstrainedWindow != tc.wantWin {
				t.Fatalf("EvaluateReserveWindows() = %+v, want breach=%v clear=%v stale=%v win=%q",
					got, tc.wantBreach, tc.wantClear, tc.wantStale, tc.wantWin)
			}
			if tc.wantReset == nil && got.LatestReset != nil {
				t.Fatalf("LatestReset = %s, want nil", got.LatestReset)
			}
			if tc.wantReset != nil && (got.LatestReset == nil || !got.LatestReset.Equal(*tc.wantReset)) {
				t.Fatalf("LatestReset = %v, want %s", got.LatestReset, tc.wantReset)
			}
		})
	}
}

func TestDecidePersonalReserveTable(t *testing.T) {
	base := func() Input {
		return Input{
			Control:  Control{Enabled: true},
			InWindow: true,
			Obs:      Observation{State: Idle, ErrorClass: ErrNone},
			Failover: Failover{Available: true},
			PersonalReserve: PersonalReserve{
				Reserve:          0.20,
				ReadingAvailable: true,
				HighestUsed:      0.80,
				ReadingAge:       10 * time.Minute,
				MaxAge:           6 * time.Hour,
				Window:           "five_hour",
			},
		}
	}

	cases := []struct {
		name              string
		edit              func(*Input)
		wantAction        Action
		wantReserveSwitch bool
	}{
		{
			name:              "hands off at exact reserve boundary",
			edit:              func(_ *Input) {},
			wantAction:        Handoff,
			wantReserveSwitch: true,
		},
		{
			name:              "hands off at exact 30 percent IEEE754 boundary",
			edit:              func(in *Input) { in.PersonalReserve.Reserve = 0.30; in.PersonalReserve.HighestUsed = 0.70 },
			wantAction:        Handoff,
			wantReserveSwitch: true,
		},
		{
			name:              "hands off above reserve",
			edit:              func(in *Input) { in.PersonalReserve.HighestUsed = 0.92 },
			wantAction:        Handoff,
			wantReserveSwitch: true,
		},
		{
			name:       "same-account timing step-down defers handoff to wake",
			edit:       func(in *Input) { in.PersonalReserve.TimingStepDownDue = true },
			wantAction: Wake,
		},
		{
			name:       "disabled when reserve is zero",
			edit:       func(in *Input) { in.PersonalReserve.Reserve = 0; in.PersonalReserve.HighestUsed = 0.99 },
			wantAction: Wake,
		},
		{
			name:       "invalid reserve above 50 percent never switches",
			edit:       func(in *Input) { in.PersonalReserve.Reserve = 0.55 },
			wantAction: Wake,
		},
		{
			name:       "below reserve wakes normally",
			edit:       func(in *Input) { in.PersonalReserve.HighestUsed = 0.799 },
			wantAction: Wake,
		},
		{
			name:       "unavailable reading never switches",
			edit:       func(in *Input) { in.PersonalReserve.ReadingAvailable = false },
			wantAction: Wake,
		},
		{
			name:       "stale reading never switches",
			edit:       func(in *Input) { in.PersonalReserve.Stale = true },
			wantAction: Wake,
		},
		{
			name:       "reading past maxAge never switches",
			edit:       func(in *Input) { in.PersonalReserve.ReadingAge = 6*time.Hour + time.Second },
			wantAction: Wake,
		},
		{
			name:       "negative reading age never switches",
			edit:       func(in *Input) { in.PersonalReserve.ReadingAge = -time.Second },
			wantAction: Wake,
		},
		{
			name:       "NaN usage never switches",
			edit:       func(in *Input) { in.PersonalReserve.HighestUsed = math.NaN() },
			wantAction: Wake,
		},
		{
			name:       "no eligible fallback wakes normally",
			edit:       func(in *Input) { in.Failover.Available = false },
			wantAction: Wake,
		},
		{
			name:       "handoff deferred returns none",
			edit:       func(in *Input) { in.HandoffDeferred = true },
			wantAction: None,
		},
		{
			name:       "failing control: active turn never interrupts mid-turn",
			edit:       func(in *Input) { in.Obs.State = Active; in.StallAfter = time.Hour },
			wantAction: None,
		},
		{
			name:       "failing control: active children block reserve handoff",
			edit:       func(in *Input) { in.Obs.ActiveChildren = 1; in.AssignmentReady = 1; in.SinceWake = time.Hour },
			wantAction: Wake,
		},
		{
			name:       "failing control: stop wins over reserve (active)",
			edit:       func(in *Input) { in.Control.Stop = true; in.Obs.State = Active },
			wantAction: Stop,
		},
		{
			name:       "failing control: stop wins over reserve (idle)",
			edit:       func(in *Input) { in.Control.Stop = true },
			wantAction: None,
		},
		{
			name:       "failing control: paused wins over reserve",
			edit:       func(in *Input) { in.Control.Paused = true },
			wantAction: None,
		},
		{
			name:       "failing control: awaiting user wins over reserve",
			edit:       func(in *Input) { in.Control.AwaitingUser = true },
			wantAction: None,
		},
		{
			name:       "failing control: completed wins over reserve",
			edit:       func(in *Input) { in.Control.Completed = true },
			wantAction: None,
		},
		{
			name:       "failing control: disabled wins over reserve",
			edit:       func(in *Input) { in.Control.Enabled = false },
			wantAction: None,
		},
		{
			name:       "failing control: deadline hold wins over reserve",
			edit:       func(in *Input) { in.DeadlineReached = true },
			wantAction: AwaitUser,
		},
		{
			name:       "failing control: refusal streak never routes",
			edit:       func(in *Input) { in.RefusalStreak = 1 },
			wantAction: Wake,
		},
		{
			name:       "failing control: restricted error holds and never routes",
			edit:       func(in *Input) { in.Obs.State = Error; in.Obs.ErrorClass = ErrRestricted },
			wantAction: AwaitUser,
		},
		{
			name: "failing control: refused error continues in place and never routes",
			edit: func(in *Input) {
				in.Obs.State = Error
				in.Obs.ErrorClass = ErrRefused
				in.SinceRefusal = 5 * time.Minute
			},
			wantAction: Reprompt,
		},
		{
			name:       "failing control: observed session never switches",
			edit:       func(in *Input) { in.ObservedOnly = true },
			wantAction: None,
		},
		{
			name:       "failing control: observed wake_only never switches",
			edit:       func(in *Input) { in.ObservedOnly = true; in.ObservedWake = true },
			wantAction: None,
		},
		{
			name:       "outside window never switches",
			edit:       func(in *Input) { in.InWindow = false },
			wantAction: None,
		},
		{
			name:       "network down never switches",
			edit:       func(in *Input) { in.NetworkDown = true },
			wantAction: None,
		},
		{
			name:       "queued messages prevent switch",
			edit:       func(in *Input) { in.Obs.Queued = 1 },
			wantAction: None,
		},
		{
			name:       "background work prevents switch",
			edit:       func(in *Input) { in.Obs.Background = 1 },
			wantAction: None,
		},
		{
			name:       "switch-back ready takes precedence",
			edit:       func(in *Input) { in.SwitchBackReady = true },
			wantAction: SwitchBack,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := base()
			tc.edit(&in)
			got := Decide(in)
			if got.Action != tc.wantAction || got.ReserveSwitch != tc.wantReserveSwitch {
				t.Fatalf("Decide() = %+v, want Action=%s ReserveSwitch=%v", got, tc.wantAction, tc.wantReserveSwitch)
			}
		})
	}
}

func TestChooseReturnReserveHysteresisTable(t *testing.T) {
	t0 := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	policy := ReturnPolicy{
		MinAfter:        time.Hour,
		RetryEvery:      30 * time.Minute,
		RetryMax:        4 * time.Hour,
		MinOnRoute:      30 * time.Minute,
		MaxProbesPerDay: 12,
	}

	cases := []struct {
		name   string
		now    time.Time
		routes []ReturnRoute
		wantID string
	}{
		{
			name: "failing control: blocked while still at or past reserve even after reset",
			now:  t0.Add(4 * time.Hour),
			routes: []ReturnRoute{{
				ID:       "primary",
				LeftAt:   t0,
				ResetsAt: t0.Add(3 * time.Hour),
				Reserve: ReturnReserve{
					Reserve:          0.20,
					ReadingAvailable: true,
					HighestUsed:      0.82,
					ReadingAt:        t0.Add(3*time.Hour + 50*time.Minute),
					ReadingAge:       10 * time.Minute,
					MaxAge:           6 * time.Hour,
				},
			}},
			wantID: "",
		},
		{
			name: "failing control: blocked inside +5 percent hysteresis band (78 percent used with 20 percent reserve)",
			now:  t0.Add(4 * time.Hour),
			routes: []ReturnRoute{{
				ID:       "primary",
				LeftAt:   t0,
				ResetsAt: t0.Add(3 * time.Hour),
				Reserve: ReturnReserve{
					Reserve:          0.20,
					ReadingAvailable: true,
					HighestUsed:      0.78,
					ReadingAt:        t0.Add(3*time.Hour + 50*time.Minute),
					ReadingAge:       10 * time.Minute,
					MaxAge:           6 * time.Hour,
				},
			}},
			wantID: "",
		},
		{
			name: "failing control: blocked 0.1 percent inside hysteresis band (75.1 percent used with 20 percent reserve)",
			now:  t0.Add(4 * time.Hour),
			routes: []ReturnRoute{{
				ID:       "primary",
				LeftAt:   t0,
				ResetsAt: t0.Add(3 * time.Hour),
				Reserve: ReturnReserve{
					Reserve:          0.20,
					ReadingAvailable: true,
					HighestUsed:      0.751,
					ReadingAt:        t0.Add(3*time.Hour + 50*time.Minute),
					ReadingAge:       10 * time.Minute,
					MaxAge:           6 * time.Hour,
				},
			}},
			wantID: "",
		},
		{
			name: "returns at exact +5 percent hysteresis clearance (75 percent used with 20 percent reserve)",
			now:  t0.Add(45 * time.Minute),
			routes: []ReturnRoute{{
				ID:       "primary",
				LeftAt:   t0,
				ResetsAt: t0.Add(3 * time.Hour),
				Reserve: ReturnReserve{
					Reserve:          0.20,
					ReadingAvailable: true,
					HighestUsed:      0.75,
					ReadingAt:        t0.Add(40 * time.Minute),
					ReadingAge:       5 * time.Minute,
					MaxAge:           6 * time.Hour,
				},
			}},
			wantID: "primary",
		},
		{
			name: "min_on_route still holds even when hysteresis cleared",
			now:  t0.Add(20 * time.Minute),
			routes: []ReturnRoute{{
				ID:       "primary",
				LeftAt:   t0,
				ResetsAt: t0.Add(3 * time.Hour),
				Reserve: ReturnReserve{
					Reserve:          0.20,
					ReadingAvailable: true,
					HighestUsed:      0.50,
					ReadingAt:        t0.Add(15 * time.Minute),
					ReadingAge:       5 * time.Minute,
					MaxAge:           6 * time.Hour,
				},
			}},
			wantID: "",
		},
		{
			name: "reading older than LeftAt does not bypass ResetsAt",
			now:  t0.Add(45 * time.Minute),
			routes: []ReturnRoute{{
				ID:       "primary",
				LeftAt:   t0,
				ResetsAt: t0.Add(3 * time.Hour),
				Reserve: ReturnReserve{
					Reserve:          0.20,
					ReadingAvailable: true,
					HighestUsed:      0.50,
					ReadingAt:        t0.Add(-5 * time.Minute),
					ReadingAge:       50 * time.Minute,
					MaxAge:           6 * time.Hour,
				},
			}},
			wantID: "",
		},
		{
			name: "stale reading after reset allows return probe",
			now:  t0.Add(4 * time.Hour),
			routes: []ReturnRoute{{
				ID:       "primary",
				LeftAt:   t0,
				ResetsAt: t0.Add(3 * time.Hour),
				Reserve: ReturnReserve{
					Reserve:          0.20,
					ReadingAvailable: true,
					Stale:            true,
					HighestUsed:      0.95,
					ReadingAt:        t0.Add(-4 * time.Hour),
					ReadingAge:       8 * time.Hour,
					MaxAge:           6 * time.Hour,
				},
			}},
			wantID: "primary",
		},
		{
			name: "falls through to second route when primary is blocked by hysteresis",
			now:  t0.Add(4 * time.Hour),
			routes: []ReturnRoute{
				{
					ID:       "primary",
					LeftAt:   t0,
					ResetsAt: t0.Add(3 * time.Hour),
					Reserve: ReturnReserve{
						Reserve:          0.20,
						ReadingAvailable: true,
						HighestUsed:      0.78,
						ReadingAt:        t0.Add(3*time.Hour + 50*time.Minute),
						ReadingAge:       10 * time.Minute,
						MaxAge:           6 * time.Hour,
					},
				},
				{
					ID:       "claude-other",
					LeftAt:   t0,
					ResetsAt: t0.Add(2 * time.Hour),
					Reserve: ReturnReserve{
						Reserve:          0.20,
						ReadingAvailable: true,
						HighestUsed:      0.60,
						ReadingAt:        t0.Add(3*time.Hour + 50*time.Minute),
						ReadingAge:       10 * time.Minute,
						MaxAge:           6 * time.Hour,
					},
				},
			},
			wantID: "claude-other",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ChooseReturn(ReturnInput{
				Now:          tc.now,
				OnRouteSince: t0,
				Routes:       tc.routes,
				Policy:       policy,
			})
			if got.ID != tc.wantID {
				t.Fatalf("ChooseReturn() = %+v, want ID=%q", got, tc.wantID)
			}
		})
	}
}
