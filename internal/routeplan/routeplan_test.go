package routeplan

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"
)

func TestBadgePrecedenceWorstStateWins(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	resetAt := now.Add(2 * time.Hour)
	nextAt := now.Add(30 * time.Minute)
	budgetOff := NewThreadsBudget{Enabled: false, Max: 3, Used: 0}
	budgetSpent := NewThreadsBudget{Enabled: true, Max: 3, Used: 3}
	budgetSpacing := NewThreadsBudget{Enabled: true, Max: 3, Used: 1, NextAllowedAt: &nextAt}
	budgetOK := NewThreadsBudget{Enabled: true, Max: 3, Used: 1}

	cases := []struct {
		name       string
		rung       RungInput
		sameLogin  string
		hostIsChat bool
		budget     NewThreadsBudget
		wantBadge  string
		wantTone   string
	}{
		{
			name:       "signed_out beats restricted and test_failed",
			rung:       RungInput{ID: "r", Provider: "codex", Health: HealthSignedOut, Probe: ProbeState{Status: ProbeFailed}, Limit: LimitState{Active: true, ResetsAt: &resetAt}, RunningLoops: 2},
			hostIsChat: true,
			budget:     budgetOK,
			wantBadge:  BadgeSignedOut,
			wantTone:   ToneRed,
		},
		{
			name:       "restricted beats model_unavailable and needs_test",
			rung:       RungInput{ID: "r", Provider: "claude-code", Health: HealthRestricted, Probe: ProbeState{Status: ProbeNone}},
			hostIsChat: true,
			budget:     budgetOK,
			wantBadge:  BadgeRestricted,
			wantTone:   ToneRed,
		},
		{
			name:       "model_unavailable beats test_failed",
			rung:       RungInput{ID: "r", Provider: "codex", Health: HealthModelUnavailable, Probe: ProbeState{Status: ProbeFailed}},
			hostIsChat: true,
			budget:     budgetOK,
			wantBadge:  BadgeModelUnavailable,
			wantTone:   ToneRed,
		},
		{
			name:       "test_failed beats threads_off and limit",
			rung:       RungInput{ID: "r", Provider: "codex", Takeover: TakeoverNewThread, Probe: ProbeState{Status: ProbeFailed, Reason: "timeout"}, Limit: LimitState{Active: true}},
			hostIsChat: true,
			budget:     budgetOff,
			wantBadge:  BadgeTestFailed,
			wantTone:   ToneRed,
		},
		{
			name:       "needs_test beats threads_off and same_login",
			rung:       RungInput{ID: "r", Provider: "codex", Takeover: TakeoverNewThread, Probe: ProbeState{Status: ProbeNone}},
			sameLogin:  "r1",
			hostIsChat: true,
			budget:     budgetOff,
			wantBadge:  BadgeNeedsTest,
			wantTone:   ToneAmber,
		},
		{
			name:       "threads_off beats same_login and limit",
			rung:       RungInput{ID: "r", Provider: "codex", Takeover: TakeoverNewThread, Probe: ProbeState{Status: ProbeOK}, Limit: LimitState{Active: true, ResetsAt: &resetAt}},
			sameLogin:  "r1",
			hostIsChat: true,
			budget:     budgetOff,
			wantBadge:  BadgeThreadsOff,
			wantTone:   ToneAmber,
		},
		{
			name:       "threads_spent beats same_login",
			rung:       RungInput{ID: "r", Provider: "codex", Takeover: TakeoverNewThread, Probe: ProbeState{Status: ProbeOK}},
			sameLogin:  "r1",
			hostIsChat: true,
			budget:     budgetSpent,
			wantBadge:  BadgeThreadsSpent,
			wantTone:   ToneAmber,
		},
		{
			name:       "same_login beats testing and limit in chat host",
			rung:       RungInput{ID: "r", Provider: "claude-code", Takeover: TakeoverSameThread, Probe: ProbeState{Status: ProbeRunning}, Limit: LimitState{Active: true}},
			sameLogin:  "r1",
			hostIsChat: true,
			budget:     budgetOK,
			wantBadge:  BadgeSameLogin,
			wantTone:   ToneNeutral,
		},
		{
			name:       "testing beats limit",
			rung:       RungInput{ID: "r", Provider: "codex", Takeover: TakeoverSameThread, Probe: ProbeState{Status: ProbeRunning}, Limit: LimitState{Active: true, ResetsAt: &resetAt}},
			hostIsChat: true,
			budget:     budgetOK,
			wantBadge:  BadgeTesting,
			wantTone:   ToneNeutral,
		},
		{
			name:       "limit with known reset beats spacing and running",
			rung:       RungInput{ID: "r", Provider: "codex", Takeover: TakeoverNewThread, Probe: ProbeState{Status: ProbeOK}, Limit: LimitState{Active: true, ResetsAt: &resetAt}, RunningLoops: 1},
			hostIsChat: true,
			budget:     budgetSpacing,
			wantBadge:  BadgeLimit,
			wantTone:   ToneNeutral,
		},
		{
			name:       "limit_unknown beats spacing",
			rung:       RungInput{ID: "r", Provider: "codex", Takeover: TakeoverNewThread, Probe: ProbeState{Status: ProbeOK}, Limit: LimitState{Active: true}},
			hostIsChat: true,
			budget:     budgetSpacing,
			wantBadge:  BadgeLimitUnknown,
			wantTone:   ToneNeutral,
		},
		{
			name:       "spacing beats running",
			rung:       RungInput{ID: "r", Provider: "codex", Takeover: TakeoverNewThread, Probe: ProbeState{Status: ProbeOK}, RunningLoops: 1},
			hostIsChat: true,
			budget:     budgetSpacing,
			wantBadge:  BadgeSpacing,
			wantTone:   ToneNeutral,
		},
		{
			name:       "running beats ready",
			rung:       RungInput{ID: "r", Provider: "claude-code", Takeover: TakeoverSameThread, Probe: ProbeState{Status: ProbeOK}, RunningLoops: 3},
			hostIsChat: true,
			budget:     budgetOK,
			wantBadge:  BadgeRunning,
			wantTone:   ToneBrand,
		},
		{
			name:       "ready is neutral",
			rung:       RungInput{ID: "r", Provider: "claude-code", Takeover: TakeoverSameThread, Probe: ProbeState{Status: ProbeOK}},
			hostIsChat: true,
			budget:     budgetOK,
			wantBadge:  BadgeReady,
			wantTone:   ToneNeutral,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := resolveRung(tc.rung, 2, tc.sameLogin, 1, tc.hostIsChat, tc.budget, now)
			if got.Badge != tc.wantBadge {
				t.Fatalf("badge = %q, want %q", got.Badge, tc.wantBadge)
			}
			if got.BadgeTone != tc.wantTone {
				t.Fatalf("tone = %q, want %q", got.BadgeTone, tc.wantTone)
			}
		})
	}
}

func TestPlanFixtureLadders(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	reset1 := now.Add(2 * time.Hour)
	reset2 := now.Add(4 * time.Hour)
	nextSpacing := now.Add(45 * time.Minute)
	pastSpacing := now.Add(-5 * time.Minute)

	okRung := func(id, provider, acctHandle, acctLabel, fp, model, effort, takeover string) RungInput {
		return RungInput{
			ID:               id,
			Provider:         provider,
			AccountHandle:    acctHandle,
			AccountLabel:     acctLabel,
			LoginFingerprint: fp,
			Model:            model,
			Effort:           effort,
			Takeover:         takeover,
			Probe:            ProbeState{Status: ProbeOK, At: &now},
			Health:           HealthOK,
		}
	}

	cases := []struct {
		name           string
		input          PlanInput
		wantArmed      string
		wantOutcome    string
		wantWinnerID   string
		wantSkipReason string // expected reason in first skipped step if non-empty
		wantReturnsAt  *time.Time
	}{
		{
			name: "01 happy armed 3 of 3 ready; #1 limited hands off to #2 new thread and returns at reset",
			input: PlanInput{
				Scope:      ScopeStandard,
				HostIsChat: true,
				NewThreads: NewThreadsBudget{Enabled: true, Max: 3, Used: 1},
				Rungs: []RungInput{
					func() RungInput {
						r := okRung("claude-opus", "claude-code", "h1", "Personal Claude", "fp1", "claude-opus-4", "high", TakeoverSameThread)
						r.RunningLoops = 2
						r.Limit.ResetsAt = &reset1
						return r
					}(),
					okRung("codex-high", "codex", "h2", "Codex Plus", "fp2", "gpt-5-codex", "high", TakeoverNewThread),
					okRung("claude-sonnet-work", "claude-code", "h3", "Work Claude", "fp3", "claude-sonnet-4", "medium", TakeoverHeadless),
				},
				LimitedRanks: []int{1},
				Now:          now,
			},
			wantArmed:     ArmedReady,
			wantOutcome:   OutcomeTakesOver,
			wantWinnerID:  "codex-high",
			wantReturnsAt: &reset1,
		},
		{
			name: "02 partial armed: #2 untested, #3 ready -> partly armed and skips #2",
			input: PlanInput{
				Scope:      ScopeStandard,
				HostIsChat: true,
				NewThreads: NewThreadsBudget{Enabled: true, Max: 3, Used: 0},
				Rungs: []RungInput{
					okRung("r1", "claude-code", "h1", "Personal", "fp1", "opus", "high", TakeoverSameThread),
					{ID: "r2", Provider: "codex", AccountHandle: "h2", AccountLabel: "Codex", LoginFingerprint: "fp2", Model: "codex", Takeover: TakeoverNewThread, Probe: ProbeState{Status: ProbeNone}},
					okRung("r3", "claude-code", "h3", "Work", "fp3", "sonnet", "medium", TakeoverHeadless),
				},
				LimitedRanks: []int{1},
				Now:          now,
			},
			wantArmed:      ArmedPartial,
			wantOutcome:    OutcomeTakesOver,
			wantWinnerID:   "r3",
			wantSkipReason: ReasonSkippedNeedsTest,
		},
		{
			name: "03 single rung is not armed and pauses on limit",
			input: PlanInput{
				Scope:        ScopeStandard,
				HostIsChat:   true,
				Rungs:        []RungInput{okRung("r1", "claude-code", "h1", "Personal", "fp1", "opus", "high", TakeoverSameThread)},
				LimitedRanks: []int{1},
				Now:          now,
			},
			wantArmed:   ArmedNotArmed,
			wantOutcome: OutcomePauses,
		},
		{
			name: "04 empty ladder is not armed and pauses",
			input: PlanInput{
				Scope:        ScopeStandard,
				HostIsChat:   true,
				LimitedRanks: []int{1},
				Now:          now,
			},
			wantArmed:   ArmedNotArmed,
			wantOutcome: OutcomePauses,
		},
		{
			name: "05 all backups untested -> not armed and pauses with needs_test skip",
			input: PlanInput{
				Scope:      ScopeStandard,
				HostIsChat: true,
				NewThreads: NewThreadsBudget{Enabled: true, Max: 3, Used: 0},
				Rungs: []RungInput{
					okRung("r1", "claude-code", "h1", "Personal", "fp1", "opus", "high", TakeoverSameThread),
					{ID: "r2", Provider: "codex", AccountHandle: "h2", AccountLabel: "Codex", LoginFingerprint: "fp2", Takeover: TakeoverNewThread, Probe: ProbeState{Status: ProbeNone}},
					{ID: "r3", Provider: "claude-code", AccountHandle: "h3", AccountLabel: "Work", LoginFingerprint: "fp3", Takeover: TakeoverHeadless, Probe: ProbeState{Status: ProbeNone}},
				},
				LimitedRanks: []int{1},
				Now:          now,
			},
			wantArmed:      ArmedNotArmed,
			wantOutcome:    OutcomePauses,
			wantSkipReason: ReasonSkippedNeedsTest,
		},
		{
			name: "06 primary restricted/refusal stops instead of stepping down to healthy backup",
			input: PlanInput{
				Scope:      ScopeLoop,
				HostIsChat: true,
				NewThreads: NewThreadsBudget{Enabled: true, Max: 3, Used: 0},
				Rungs: []RungInput{
					{ID: "primary", Provider: "claude-code", AccountHandle: "h1", AccountLabel: "Personal", LoginFingerprint: "fp1", Model: "opus", Takeover: TakeoverSameThread, Probe: ProbeState{Status: ProbeOK}, Health: HealthRestricted},
					okRung("codex-backup", "codex", "h2", "Codex Plus", "fp2", "codex", "high", TakeoverNewThread),
				},
				LimitedRanks: []int{1},
				Now:          now,
			},
			wantArmed:   ArmedNotArmed,
			wantOutcome: OutcomeStopsRefusal,
		},
		{
			name: "07 restricted #2 simulated failing stops instead of stepping down to #3",
			input: PlanInput{
				Scope:      ScopeLoop,
				HostIsChat: true,
				NewThreads: NewThreadsBudget{Enabled: true, Max: 3, Used: 0},
				Rungs: []RungInput{
					okRung("r1", "claude-code", "h1", "Personal", "fp1", "opus", "high", TakeoverSameThread),
					{ID: "r2", Provider: "codex", AccountHandle: "h2", AccountLabel: "Codex", LoginFingerprint: "fp2", Takeover: TakeoverNewThread, Probe: ProbeState{Status: ProbeOK}, Health: HealthRestricted},
					okRung("r3", "claude-code", "h3", "Work", "fp3", "sonnet", "medium", TakeoverHeadless),
				},
				LimitedRanks: []int{1, 2},
				Now:          now,
			},
			wantArmed:   ArmedPartial,
			wantOutcome: OutcomeStopsRefusal,
		},
		{
			name: "08 restricted #2 not active is skipped when #1 hits usage limit and #3 takes over",
			input: PlanInput{
				Scope:      ScopeStandard,
				HostIsChat: true,
				NewThreads: NewThreadsBudget{Enabled: true, Max: 3, Used: 0},
				Rungs: []RungInput{
					okRung("r1", "claude-code", "h1", "Personal", "fp1", "opus", "high", TakeoverSameThread),
					{ID: "r2", Provider: "codex", AccountHandle: "h2", AccountLabel: "Codex", LoginFingerprint: "fp2", Takeover: TakeoverNewThread, Probe: ProbeState{Status: ProbeOK}, Health: HealthRestricted},
					okRung("r3", "claude-code", "h3", "Work", "fp3", "sonnet", "medium", TakeoverHeadless),
				},
				LimitedRanks: []int{1},
				Now:          now,
			},
			wantArmed:      ArmedPartial,
			wantOutcome:    OutcomeTakesOver,
			wantWinnerID:   "r3",
			wantSkipReason: ReasonSkippedRestricted,
		},
		{
			name: "09 same login skipped in chat host for non-headless rung",
			input: PlanInput{
				Scope:      ScopeStandard,
				HostIsChat: true,
				Rungs: []RungInput{
					okRung("r1", "claude-code", "h1", "Personal", "fp-shared", "opus", "high", TakeoverSameThread),
					okRung("r2", "claude-code", "h2", "Alias", "fp-shared", "sonnet", "high", TakeoverSameThread),
				},
				LimitedRanks: []int{1},
				Now:          now,
			},
			wantArmed:      ArmedNotArmed,
			wantOutcome:    OutcomePauses,
			wantSkipReason: ReasonSkippedSameLogin,
		},
		{
			name: "10 same login allowed when backup runs headless",
			input: PlanInput{
				Scope:      ScopeStandard,
				HostIsChat: true,
				Rungs: []RungInput{
					okRung("r1", "claude-code", "h1", "Personal", "fp-shared", "opus", "high", TakeoverSameThread),
					okRung("r2", "claude-code", "h2", "Headless Personal", "fp-shared", "sonnet", "medium", TakeoverHeadless),
				},
				LimitedRanks: []int{1},
				Now:          now,
			},
			wantArmed:    ArmedReady,
			wantOutcome:  OutcomeTakesOver,
			wantWinnerID: "r2",
		},
		{
			name: "11 same login allowed when host is not chat",
			input: PlanInput{
				Scope:      ScopeLoop,
				HostIsChat: false,
				Rungs: []RungInput{
					okRung("r1", "claude-code", "h1", "Personal", "fp-shared", "opus", "high", TakeoverSameThread),
					okRung("r2", "claude-code", "h2", "Alias", "fp-shared", "sonnet", "medium", TakeoverSameThread),
				},
				LimitedRanks: []int{1},
				Now:          now,
			},
			wantArmed:    ArmedReady,
			wantOutcome:  OutcomeTakesOver,
			wantWinnerID: "r2",
		},
		{
			name: "12 new-thread opt-in off skips cross-provider backup",
			input: PlanInput{
				Scope:      ScopeLoop,
				HostIsChat: true,
				NewThreads: NewThreadsBudget{Enabled: false, Max: 3, Used: 0},
				Rungs: []RungInput{
					okRung("r1", "claude-code", "h1", "Personal", "fp1", "opus", "high", TakeoverSameThread),
					okRung("r2", "codex", "h2", "Codex", "fp2", "codex", "high", TakeoverNewThread),
				},
				LimitedRanks: []int{1},
				Now:          now,
			},
			wantArmed:      ArmedNotArmed,
			wantOutcome:    OutcomePauses,
			wantSkipReason: ReasonSkippedThreadsOff,
		},
		{
			name: "13 new-thread budget 3/3 spent skips new_thread backup",
			input: PlanInput{
				Scope:      ScopeLoop,
				HostIsChat: true,
				NewThreads: NewThreadsBudget{Enabled: true, Max: 3, Used: 3},
				Rungs: []RungInput{
					okRung("r1", "claude-code", "h1", "Personal", "fp1", "opus", "high", TakeoverSameThread),
					okRung("r2", "codex", "h2", "Codex", "fp2", "codex", "high", TakeoverNewThread),
				},
				LimitedRanks: []int{1},
				Now:          now,
			},
			wantArmed:      ArmedNotArmed,
			wantOutcome:    OutcomePauses,
			wantSkipReason: ReasonSkippedThreadsSpent,
		},
		{
			name: "14 1h spacing wait skips new_thread backup until NextAllowedAt",
			input: PlanInput{
				Scope:      ScopeLoop,
				HostIsChat: true,
				NewThreads: NewThreadsBudget{Enabled: true, Max: 3, Used: 1, NextAllowedAt: &nextSpacing},
				Rungs: []RungInput{
					okRung("r1", "claude-code", "h1", "Personal", "fp1", "opus", "high", TakeoverSameThread),
					okRung("r2", "codex", "h2", "Codex", "fp2", "codex", "high", TakeoverNewThread),
				},
				LimitedRanks: []int{1},
				Now:          now,
			},
			wantArmed:      ArmedNotArmed,
			wantOutcome:    OutcomePauses,
			wantSkipReason: ReasonSkippedSpacing,
		},
		{
			name: "15 spacing already passed allows new_thread backup",
			input: PlanInput{
				Scope:      ScopeLoop,
				HostIsChat: true,
				NewThreads: NewThreadsBudget{Enabled: true, Max: 3, Used: 1, NextAllowedAt: &pastSpacing},
				Rungs: []RungInput{
					okRung("r1", "claude-code", "h1", "Personal", "fp1", "opus", "high", TakeoverSameThread),
					okRung("r2", "codex", "h2", "Codex", "fp2", "codex", "high", TakeoverNewThread),
				},
				LimitedRanks: []int{1},
				Now:          now,
			},
			wantArmed:    ArmedReady,
			wantOutcome:  OutcomeTakesOver,
			wantWinnerID: "r2",
		},
		{
			name: "16 all reachable rungs at live usage limit -> paused with earliest reset",
			input: PlanInput{
				Scope:      ScopeStandard,
				HostIsChat: true,
				NewThreads: NewThreadsBudget{Enabled: true, Max: 3, Used: 0},
				Rungs: []RungInput{
					func() RungInput {
						r := okRung("r1", "claude-code", "h1", "Personal", "fp1", "opus", "high", TakeoverSameThread)
						r.Limit = LimitState{Active: true, ResetsAt: &reset2, Source: LimitSourceHeader}
						return r
					}(),
					func() RungInput {
						r := okRung("r2", "codex", "h2", "Codex", "fp2", "codex", "high", TakeoverNewThread)
						r.Limit = LimitState{Active: true, ResetsAt: &reset1, Source: LimitSourceHeader}
						return r
					}(),
				},
				LimitedRanks: []int{1},
				Now:          now,
			},
			wantArmed:      ArmedPaused,
			wantOutcome:    OutcomePauses,
			wantSkipReason: ReasonLimited,
			wantReturnsAt:  &reset1,
		},
		{
			name: "17 #1 + #2 limited -> #3 headless takes over",
			input: PlanInput{
				Scope:      ScopeStandard,
				HostIsChat: true,
				NewThreads: NewThreadsBudget{Enabled: true, Max: 3, Used: 0},
				Rungs: []RungInput{
					okRung("r1", "claude-code", "h1", "Personal", "fp1", "opus", "high", TakeoverSameThread),
					okRung("r2", "codex", "h2", "Codex", "fp2", "codex", "high", TakeoverNewThread),
					okRung("r3", "claude-code", "h3", "Work", "fp3", "sonnet", "medium", TakeoverHeadless),
				},
				LimitedRanks: []int{1, 2},
				Now:          now,
			},
			wantArmed:      ArmedReady,
			wantOutcome:    OutcomeTakesOver,
			wantWinnerID:   "r3",
			wantSkipReason: ReasonLimited,
		},
		{
			name: "18 signed_out backup skipped",
			input: PlanInput{
				Scope:      ScopeStandard,
				HostIsChat: true,
				Rungs: []RungInput{
					okRung("r1", "claude-code", "h1", "Personal", "fp1", "opus", "high", TakeoverSameThread),
					{ID: "r2", Provider: "codex", AccountHandle: "h2", AccountLabel: "Codex", Takeover: TakeoverHeadless, Probe: ProbeState{Status: ProbeOK}, Health: HealthSignedOut},
					okRung("r3", "claude-code", "h3", "Work", "fp3", "sonnet", "medium", TakeoverHeadless),
				},
				LimitedRanks: []int{1},
				Now:          now,
			},
			wantArmed:      ArmedPartial,
			wantOutcome:    OutcomeTakesOver,
			wantWinnerID:   "r3",
			wantSkipReason: ReasonSkippedSignedOut,
		},
		{
			name: "19 test_failed backup skipped",
			input: PlanInput{
				Scope:      ScopeStandard,
				HostIsChat: true,
				Rungs: []RungInput{
					okRung("r1", "claude-code", "h1", "Personal", "fp1", "opus", "high", TakeoverSameThread),
					{ID: "r2", Provider: "codex", AccountHandle: "h2", AccountLabel: "Codex", Takeover: TakeoverHeadless, Probe: ProbeState{Status: ProbeFailed, Reason: "network"}},
				},
				LimitedRanks: []int{1},
				Now:          now,
			},
			wantArmed:      ArmedNotArmed,
			wantOutcome:    OutcomePauses,
			wantSkipReason: ReasonSkippedTestFailed,
		},
		{
			name: "20 model_unavailable backup skipped",
			input: PlanInput{
				Scope:      ScopeStandard,
				HostIsChat: true,
				Rungs: []RungInput{
					okRung("r1", "claude-code", "h1", "Personal", "fp1", "opus", "high", TakeoverSameThread),
					{ID: "r2", Provider: "codex", AccountHandle: "h2", AccountLabel: "Codex", Takeover: TakeoverHeadless, Probe: ProbeState{Status: ProbeOK}, Health: HealthModelUnavailable},
				},
				LimitedRanks: []int{1},
				Now:          now,
			},
			wantArmed:      ArmedNotArmed,
			wantOutcome:    OutcomePauses,
			wantSkipReason: ReasonSkippedModelUnavailable,
		},
		{
			name: "21 disabled backup skipped",
			input: PlanInput{
				Scope:      ScopeStandard,
				HostIsChat: true,
				Rungs: []RungInput{
					okRung("r1", "claude-code", "h1", "Personal", "fp1", "opus", "high", TakeoverSameThread),
					func() RungInput {
						r := okRung("r2", "codex", "h2", "Codex", "fp2", "codex", "high", TakeoverHeadless)
						r.Disabled = true
						return r
					}(),
				},
				LimitedRanks: []int{1},
				Now:          now,
			},
			wantArmed:      ArmedNotArmed,
			wantOutcome:    OutcomePauses,
			wantSkipReason: ReasonSkippedDisabled,
		},
		{
			name: "22 probe running is not relied on for failover",
			input: PlanInput{
				Scope:      ScopeStandard,
				HostIsChat: true,
				Rungs: []RungInput{
					okRung("r1", "claude-code", "h1", "Personal", "fp1", "opus", "high", TakeoverSameThread),
					{ID: "r2", Provider: "codex", AccountHandle: "h2", AccountLabel: "Codex", Takeover: TakeoverHeadless, Probe: ProbeState{Status: ProbeRunning}},
				},
				LimitedRanks: []int{1},
				Now:          now,
			},
			wantArmed:      ArmedNotArmed,
			wantOutcome:    OutcomePauses,
			wantSkipReason: ReasonSkippedNeedsTest,
		},
		{
			name: "23 #1 not limited stays active",
			input: PlanInput{
				Scope:      ScopeStandard,
				HostIsChat: true,
				Rungs: []RungInput{
					okRung("r1", "claude-code", "h1", "Personal", "fp1", "opus", "high", TakeoverSameThread),
					okRung("r2", "codex", "h2", "Codex", "fp2", "codex", "high", TakeoverHeadless),
				},
				LimitedRanks: []int{2},
				Now:          now,
			},
			wantArmed:    ArmedReady,
			wantOutcome:  OutcomeTakesOver,
			wantWinnerID: "r1",
		},
		{
			name: "24 same login detected via shared ConfigDirKey in chat host",
			input: PlanInput{
				Scope:      ScopeStandard,
				HostIsChat: true,
				Rungs: []RungInput{
					{ID: "r1", Provider: "claude-code", ConfigDirKey: "dirhash-a", Takeover: TakeoverSameThread, Probe: ProbeState{Status: ProbeOK}},
					{ID: "r2", Provider: "claude-code", ConfigDirKey: "dirhash-a", Takeover: TakeoverSameThread, Probe: ProbeState{Status: ProbeOK}},
				},
				LimitedIDs: []string{"r1"},
				Now:        now,
			},
			wantArmed:      ArmedNotArmed,
			wantOutcome:    OutcomePauses,
			wantSkipReason: ReasonSkippedSameLogin,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := Plan(tc.input)
			if res.SchemaVersion != SchemaVersion {
				t.Fatalf("schemaVersion = %d, want %d", res.SchemaVersion, SchemaVersion)
			}
			if res.Triggers != TriggersOnlyUsageLimits {
				t.Fatalf("triggers = %q, want %q", res.Triggers, TriggersOnlyUsageLimits)
			}
			if res.Armed.State != tc.wantArmed {
				t.Fatalf("armed = %q (%s), want %q", res.Armed.State, res.Armed.Reason, tc.wantArmed)
			}
			if res.Simulation == nil {
				t.Fatalf("expected non-nil simulation")
			}
			if res.Simulation.Outcome != tc.wantOutcome {
				t.Fatalf("outcome = %q (verdict: %s), want %q", res.Simulation.Outcome, res.Simulation.Verdict, tc.wantOutcome)
			}
			if res.Simulation.WinnerID != tc.wantWinnerID {
				t.Fatalf("winner = %q, want %q", res.Simulation.WinnerID, tc.wantWinnerID)
			}
			if tc.wantSkipReason != "" {
				found := false
				for _, s := range res.Simulation.Steps {
					if s.Reason == tc.wantSkipReason {
						found = true
						break
					}
				}
				if !found {
					t.Fatalf("expected skip reason %q in steps %+v", tc.wantSkipReason, res.Simulation.Steps)
				}
			}
			if tc.wantReturnsAt != nil {
				if res.Simulation.ReturnsAt == nil || !res.Simulation.ReturnsAt.Equal(*tc.wantReturnsAt) {
					t.Fatalf("returnsAt = %v, want %v", res.Simulation.ReturnsAt, tc.wantReturnsAt)
				}
			}
		})
	}
}

func TestApplyDraftReorderDisableAndRejectInvalid(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	saved := []RungInput{
		{ID: "claude-opus", Provider: "claude-code", AccountHandle: "h1", AccountLabel: "Personal", LoginFingerprint: "secret-fp-1", ConfigDirKey: "secret-dir-1", Takeover: TakeoverSameThread, Probe: ProbeState{Status: ProbeOK}},
		{ID: "codex-high", Provider: "codex", AccountHandle: "h2", AccountLabel: "Codex", LoginFingerprint: "secret-fp-2", ConfigDirKey: "secret-dir-2", Takeover: TakeoverNewThread, Probe: ProbeState{Status: ProbeOK}},
	}
	budget := NewThreadsBudget{Enabled: false, Max: 3, Used: 0}

	// Verify RungInput itself omits internal keys when marshaled (json:"-").
	rawInput, err := json.Marshal(saved[0])
	if err != nil {
		t.Fatalf("marshal RungInput: %v", err)
	}
	if strings.Contains(string(rawInput), "secret-fp-") || strings.Contains(string(rawInput), "secret-dir-") {
		t.Fatalf("RungInput leaked internal keys into JSON: %s", string(rawInput))
	}

	// Reorder and enable new threads in draft preview without mutating saved slice.
	enable := true
	reordered, nextBudget, err := ApplyDraft(ScopeStandard, saved, budget, Draft{
		Order:             []string{"codex-high", "claude-opus"},
		NewThreadsEnabled: &enable,
	})
	if err != nil {
		t.Fatalf("ApplyDraft: %v", err)
	}
	if saved[0].ID != "claude-opus" || budget.Enabled {
		t.Fatalf("ApplyDraft mutated saved inputs")
	}
	res := Plan(PlanInput{
		Scope:        ScopeStandard,
		Draft:        true,
		HostIsChat:   true,
		NewThreads:   nextBudget,
		Rungs:        reordered,
		LimitedRanks: []int{1},
		Now:          now,
	})
	if !res.Draft || res.Ladder[0].ID != "codex-high" || res.Ladder[1].ID != "claude-opus" {
		t.Fatalf("unexpected draft ladder: %+v", res.Ladder)
	}
	if res.Armed.State != ArmedReady || res.Simulation == nil || res.Simulation.WinnerID != "claude-opus" {
		t.Fatalf("unexpected draft plan: armed=%+v sim=%+v", res.Armed, res.Simulation)
	}

	// Verify sensitive comparison keys never serialize to JSON.
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(raw), "secret-fp-") || strings.Contains(string(raw), "secret-dir-") {
		t.Fatalf("sensitive keys leaked into JSON: %s", string(raw))
	}

	// Reject partial orders (omitted rungs), unknown, duplicate, and empty draft IDs.
	for _, bad := range []Draft{
		{Order: []string{"claude-opus"}}, // partial order omits codex-high
		{Order: []string{"does-not-exist", "claude-opus"}},
		{Order: []string{"claude-opus", "claude-opus"}},
		{Order: []string{"", "claude-opus"}},
		{Disabled: []string{"unknown-id"}},
		{Disabled: []string{"claude-opus", "claude-opus"}},
	} {
		if _, _, err := ApplyDraft(ScopeStandard, saved, budget, bad); err == nil {
			t.Fatalf("expected error for invalid standard draft %+v", bad)
		}
	}

	// Loop scope: primary is pinned to rank 1 and cannot be disabled.
	loopSaved := []RungInput{
		{ID: "primary", Provider: "claude-code", Takeover: TakeoverSameThread, Probe: ProbeState{Status: ProbeOK}},
		{ID: "codex-high", Provider: "codex", Takeover: TakeoverNewThread, Probe: ProbeState{Status: ProbeOK}},
		{ID: "claude-work", Provider: "claude-code", Takeover: TakeoverHeadless, Probe: ProbeState{Status: ProbeOK}},
	}
	// Reordering lower backups while keeping primary at #1 is allowed.
	if _, _, err := ApplyDraft(ScopeLoop, loopSaved, budget, Draft{
		Order:    []string{"primary", "claude-work", "codex-high"},
		Disabled: []string{"codex-high"},
	}); err != nil {
		t.Fatalf("expected valid loop backup reorder, got %v", err)
	}
	// Moving primary out of #1, omitting a rung, or disabling primary is refused.
	for _, badLoop := range []Draft{
		{Order: []string{"codex-high", "primary", "claude-work"}},
		{Order: []string{"primary", "codex-high"}}, // omitted claude-work
		{Disabled: []string{"primary"}},
	} {
		if _, _, err := ApplyDraft(ScopeLoop, loopSaved, budget, badLoop); err == nil {
			t.Fatalf("expected error for invalid loop draft %+v", badLoop)
		}
	}
}

func TestDisabledPrimarySameLoginAndEarliestResetFiltering(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	earliestUnreachable := now.Add(15 * time.Minute)
	earliestReachable := now.Add(2 * time.Hour)
	laterReachable := now.Add(4 * time.Hour)

	// 1. Disabling #1 in a draft does NOT falsely mark enabled #2 (same login) as same_login,
	//    and simulate never says "#1 remains active" when #1 is disabled.
	resDisabledPrimary := Plan(PlanInput{
		Scope:      ScopeStandard,
		Draft:      true,
		HostIsChat: true,
		Rungs: []RungInput{
			{ID: "r1", Provider: "claude-code", LoginFingerprint: "fp-shared", Takeover: TakeoverSameThread, Probe: ProbeState{Status: ProbeOK}, Limit: LimitState{Active: true, ResetsAt: &earliestUnreachable}, Disabled: true},
			{ID: "r2", Provider: "claude-code", LoginFingerprint: "fp-shared", Takeover: TakeoverSameThread, Probe: ProbeState{Status: ProbeOK}},
		},
		LimitedRanks: []int{2}, // even when #1 is not in LimitedRanks, disabled #1 cannot remain active
		Now:          now,
	})
	if resDisabledPrimary.Ladder[1].SameLoginAs != "" || resDisabledPrimary.Ladder[1].Badge == BadgeSameLogin {
		t.Fatalf("disabled #1 must not mark enabled #2 as same_login: %+v", resDisabledPrimary.Ladder[1])
	}
	if resDisabledPrimary.Simulation == nil || resDisabledPrimary.Simulation.Outcome != OutcomePauses {
		t.Fatalf("disabled #1 with limited #2 should pause, got %+v", resDisabledPrimary.Simulation)
	}
	if resDisabledPrimary.Simulation.Steps[0].Reason != ReasonSkippedDisabled {
		t.Fatalf("expected first step skipped_disabled, got %+v", resDisabledPrimary.Simulation.Steps)
	}
	if resDisabledPrimary.Simulation.ReturnsAt != nil {
		t.Fatalf("disabled #1 reset must not leak into ReturnsAt, got %v", resDisabledPrimary.Simulation.ReturnsAt)
	}

	// 1b. Disabled #1 with healthy #2 hands off to #2 (never says #1 remains active) and has nil ReturnsAt.
	resDisabledTakeover := Plan(PlanInput{
		Scope:      ScopeStandard,
		Draft:      true,
		HostIsChat: true,
		Rungs: []RungInput{
			{ID: "r1", Provider: "claude-code", LoginFingerprint: "fp-shared", Takeover: TakeoverSameThread, Probe: ProbeState{Status: ProbeOK}, Limit: LimitState{Active: true, ResetsAt: &earliestUnreachable}, Disabled: true},
			{ID: "r2", Provider: "claude-code", LoginFingerprint: "fp-shared", Takeover: TakeoverSameThread, Probe: ProbeState{Status: ProbeOK}},
		},
		LimitedRanks: []int{1},
		Now:          now,
	})
	if resDisabledTakeover.Simulation == nil || resDisabledTakeover.Simulation.Outcome != OutcomeTakesOver || resDisabledTakeover.Simulation.WinnerID != "r2" {
		t.Fatalf("expected r2 to handle disabled #1, got %+v", resDisabledTakeover.Simulation)
	}
	if resDisabledTakeover.Simulation.ReturnsAt != nil {
		t.Fatalf("disabled #1 must not produce ReturnsAt, got %v", resDisabledTakeover.Simulation.ReturnsAt)
	}

	// 2. earliestReset ignores disabled and unreachable rungs (signed_out, needs_test) so they
	//    cannot corrupt ArmedSummary.ResumesAt or Simulation.ReturnsAt.
	resPaused := Plan(PlanInput{
		Scope:      ScopeStandard,
		HostIsChat: true,
		NewThreads: NewThreadsBudget{Enabled: true, Max: 3, Used: 0},
		Rungs: []RungInput{
			{ID: "r1", Provider: "claude-code", LoginFingerprint: "fp1", Takeover: TakeoverSameThread, Probe: ProbeState{Status: ProbeOK}, Limit: LimitState{Active: true, ResetsAt: &laterReachable}},
			{ID: "r2-disabled", Provider: "codex", LoginFingerprint: "fp2", Takeover: TakeoverHeadless, Probe: ProbeState{Status: ProbeOK}, Limit: LimitState{Active: true, ResetsAt: &earliestUnreachable}, Disabled: true},
			{ID: "r3-untested", Provider: "codex", LoginFingerprint: "fp3", Takeover: TakeoverHeadless, Probe: ProbeState{Status: ProbeNone}, Limit: LimitState{Active: true, ResetsAt: &earliestUnreachable}},
			{ID: "r4-signedout", Provider: "codex", LoginFingerprint: "fp4", Takeover: TakeoverHeadless, Probe: ProbeState{Status: ProbeOK}, Health: HealthSignedOut, Limit: LimitState{Active: true, ResetsAt: &earliestUnreachable}},
			{ID: "r5-reachable", Provider: "codex", LoginFingerprint: "fp5", Takeover: TakeoverHeadless, Probe: ProbeState{Status: ProbeOK}, Limit: LimitState{Active: true, ResetsAt: &earliestReachable}},
		},
		LimitedRanks: []int{1},
		Now:          now,
	})
	if resPaused.Armed.State != ArmedPaused {
		t.Fatalf("expected paused, got %+v", resPaused.Armed)
	}
	if resPaused.Armed.ResumesAt == nil || !resPaused.Armed.ResumesAt.Equal(earliestReachable) {
		t.Fatalf("Armed.ResumesAt = %v, want %v (must ignore unreachable/disabled rungs)", resPaused.Armed.ResumesAt, earliestReachable)
	}
	if resPaused.Simulation == nil || resPaused.Simulation.ReturnsAt == nil || !resPaused.Simulation.ReturnsAt.Equal(earliestReachable) {
		t.Fatalf("Simulation.ReturnsAt = %v, want %v", resPaused.Simulation.ReturnsAt, earliestReachable)
	}
}

func TestSwitchAtAndUsedPercentInPlanAndDraft(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	used88 := 88.0
	used92 := 92.0
	used40 := 40.0

	saved := []RungInput{
		{ID: "r1", Provider: "claude-code", AccountHandle: "a1", Model: "claude-opus", Takeover: TakeoverSameThread, Probe: ProbeState{Status: ProbeOK}, SwitchAt: 0.85, UsedPercent: &used88},
		{ID: "r2", Provider: "codex", AccountHandle: "a2", Model: "gpt-5.4", Takeover: TakeoverNewThread, Probe: ProbeState{Status: ProbeOK}, SwitchAt: 0.90, UsedPercent: &used92},
		{ID: "r3", Provider: "claude-code", AccountHandle: "a3", Model: "claude-sonnet", Takeover: TakeoverHeadless, Probe: ProbeState{Status: ProbeOK}, UsedPercent: &used40},
	}

	// 1. JSON serialization omits zero SwitchAt / nil UsedPercent and preserves set values.
	plan := Plan(PlanInput{
		Scope:      ScopeStandard,
		HostIsChat: true,
		NewThreads: NewThreadsBudget{Enabled: true, Max: 3, Used: 0},
		Rungs:      saved,
		Now:        now,
	})
	if plan.Ladder[0].SwitchAt != 0.85 || plan.Ladder[0].UsedPercent == nil || *plan.Ladder[0].UsedPercent != 88.0 {
		t.Fatalf("r1 switchAt/usedPercent = %+v", plan.Ladder[0])
	}
	if plan.Ladder[2].SwitchAt != 0 || plan.Ladder[2].UsedPercent == nil || *plan.Ladder[2].UsedPercent != 40.0 {
		t.Fatalf("r3 switchAt/usedPercent = %+v", plan.Ladder[2])
	}
	// Existing 14-badge precedence stays unchanged (ready, not a new badge).
	if plan.Ladder[0].Badge != BadgeReady || plan.Ladder[1].Badge != BadgeReady {
		t.Fatalf("switch_at must not alter 14-badge precedence: %q, %q", plan.Ladder[0].Badge, plan.Ladder[1].Badge)
	}
	rawJSON, err := json.Marshal(plan.Ladder[2])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawJSON), `"switchAt"`) {
		t.Fatalf("expected zero switchAt to be omitted in JSON, got %s", rawJSON)
	}

	// 2. Simulation triggers on #1 reaching switch_at (even when #1 is not in LimitedRanks),
	//    skips #2 whose live usage >= its switch_at, and selects #3.
	simPlan := Plan(PlanInput{
		Scope:        ScopeStandard,
		HostIsChat:   true,
		NewThreads:   NewThreadsBudget{Enabled: true, Max: 3, Used: 0},
		Rungs:        saved,
		LimitedRanks: []int{3}, // #1 is NOT in LimitedRanks, yet #1 is at 88% >= 85%
		Now:          now,
	})
	if simPlan.Simulation == nil || simPlan.Simulation.Outcome != OutcomePauses {
		t.Fatalf("expected pause when #1 at switch_at, #2 at switch_at, #3 limited; got %+v", simPlan.Simulation)
	}
	if len(simPlan.Simulation.Steps) < 1 || simPlan.Simulation.Steps[0].Reason != ReasonSwitchAt {
		t.Fatalf("expected #2 skipped with ReasonSwitchAt, got %+v", simPlan.Simulation.Steps)
	}

	// With #1 at 88% >= 85%, #2 at 92% >= 90%, #3 at 40% (no limit) -> #3 wins!
	simWin := Plan(PlanInput{
		Scope:        ScopeStandard,
		HostIsChat:   true,
		NewThreads:   NewThreadsBudget{Enabled: true, Max: 3, Used: 0},
		Rungs:        saved,
		LimitedRanks: []int{1},
		Now:          now,
	})
	if simWin.Simulation == nil || simWin.Simulation.Outcome != OutcomeTakesOver || simWin.Simulation.WinnerID != "r3" {
		t.Fatalf("expected r3 to take over after skipping r2 at switch_at, got %+v", simWin.Simulation)
	}
	if !strings.Contains(simWin.Simulation.Verdict, "88% usage (switch_at 85%)") {
		t.Fatalf("expected threshold-aware verdict, got %q", simWin.Simulation.Verdict)
	}

	// 3. Refusal/restriction invariant STILL wins over switch_at.
	restricted := append([]RungInput{}, saved...)
	restricted[0].Health = HealthRestricted
	simRef := Plan(PlanInput{
		Scope:        ScopeStandard,
		HostIsChat:   true,
		NewThreads:   NewThreadsBudget{Enabled: true, Max: 3, Used: 0},
		Rungs:        restricted,
		LimitedRanks: []int{1},
		Now:          now,
	})
	if simRef.Simulation == nil || simRef.Simulation.Outcome != OutcomeStopsRefusal {
		t.Fatalf("restricted primary must still stop refusal even when UsedPercent >= SwitchAt, got %+v", simRef.Simulation)
	}

	// 4. ApplyDraft updates SwitchAt cleanly and rejects invalid values / unknown IDs.
	updated, _, err := ApplyDraft(ScopeStandard, saved, NewThreadsBudget{Enabled: true, Max: 3}, Draft{
		SwitchAt: map[string]float64{"r1": 0.95, "r2": 0},
	})
	if err != nil {
		t.Fatalf("ApplyDraft valid switchAt failed: %v", err)
	}
	if updated[0].SwitchAt != 0.95 || updated[1].SwitchAt != 0 {
		t.Fatalf("unexpected draft switchAt values: r1=%v r2=%v", updated[0].SwitchAt, updated[1].SwitchAt)
	}
	// Raising #1's switch_at to 0.95 (above 88%) and clearing #2's switch_at lets #2 win when #1 is simulated limited!
	draftSim := Plan(PlanInput{
		Scope:        ScopeStandard,
		Draft:        true,
		HostIsChat:   true,
		NewThreads:   NewThreadsBudget{Enabled: true, Max: 3},
		Rungs:        updated,
		LimitedRanks: []int{1},
		Now:          now,
	})
	if draftSim.Simulation == nil || draftSim.Simulation.WinnerID != "r2" || !strings.Contains(draftSim.Simulation.Verdict, "reaches 95% (switch_at)") {
		t.Fatalf("unexpected draft simulation: %+v", draftSim.Simulation)
	}

	badDrafts := []Draft{
		{SwitchAt: map[string]float64{"unknown": 0.85}},
		{SwitchAt: map[string]float64{"": 0.85}},
		{SwitchAt: map[string]float64{"r1": -0.01}},
		{SwitchAt: map[string]float64{"r1": 1.01}},
		{SwitchAt: map[string]float64{"r1": math.NaN()}},
		{SwitchAt: map[string]float64{"r1": math.Inf(1)}},
		{SwitchAt: map[string]float64{"r1": math.Inf(-1)}},
	}
	for _, d := range badDrafts {
		if _, _, err := ApplyDraft(ScopeStandard, saved, NewThreadsBudget{}, d); err == nil {
			t.Fatalf("expected ApplyDraft to reject %+v", d)
		}
	}

	// 5. Draft switchAt == 1.0 normalizes to 0 (limit-only, matching saved behavior).
	normRungs, _, err := ApplyDraft(ScopeStandard, saved, NewThreadsBudget{}, Draft{
		SwitchAt: map[string]float64{"r1": 1.0},
	})
	if err != nil {
		t.Fatalf("ApplyDraft switchAt=1.0 failed: %v", err)
	}
	if normRungs[0].SwitchAt != 0 {
		t.Fatalf("expected switchAt=1.0 to normalize to 0, got %v", normRungs[0].SwitchAt)
	}

	// 6. Loop scope rejects changing primary's switchAt while allowing unchanged primary and backup edits.
	loopSaved := []RungInput{
		{ID: "primary", Provider: "claude-code", Model: "claude-opus", SwitchAt: 0.85, Probe: ProbeState{Status: ProbeOK}},
		{ID: "backup-a", Provider: "codex", Model: "gpt-5.4", Probe: ProbeState{Status: ProbeOK}},
	}
	for _, badLoop := range []Draft{
		{SwitchAt: map[string]float64{"primary": 0.75}},
		{SwitchAt: map[string]float64{"primary": 0}},
		{SwitchAt: map[string]float64{"primary": 1.0}},
	} {
		if _, _, err := ApplyDraft(ScopeLoop, loopSaved, NewThreadsBudget{}, badLoop); err == nil {
			t.Fatalf("expected ScopeLoop ApplyDraft to reject changing primary switchAt %+v", badLoop)
		}
	}
	okLoop, _, err := ApplyDraft(ScopeLoop, loopSaved, NewThreadsBudget{}, Draft{
		SwitchAt: map[string]float64{"primary": 0.85, "backup-a": 0.80},
	})
	if err != nil {
		t.Fatalf("expected ScopeLoop ApplyDraft with unchanged primary to succeed, got %v", err)
	}
	if okLoop[0].SwitchAt != 0.85 || okLoop[1].SwitchAt != 0.80 {
		t.Fatalf("unexpected loop draft switchAt: %+v", okLoop)
	}
}
