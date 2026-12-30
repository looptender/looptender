package decide

import (
	"testing"
	"time"
)

func TestLanesLineDue(t *testing.T) {
	due := func() LaneUse {
		return LaneUse{Slots: 4, Verified: true, NoneFor: 95 * time.Minute, OrdinaryWake: true}
	}
	for _, tc := range []struct {
		name    string
		mut     func(*LaneUse)
		minutes int
	}{
		{"none working for 95 minutes", func(*LaneUse) {}, 95},
		{"30 minutes", func(u *LaneUse) { u.NoneFor = 30 * time.Minute }, 30},
		{"part of a minute is dropped", func(u *LaneUse) { u.NoneFor = 31*time.Minute - time.Nanosecond }, 30},
		{"seven days", func(u *LaneUse) { u.NoneFor = 7 * 24 * time.Hour }, 10080},
		{"more than seven days", func(u *LaneUse) { u.NoneFor = 30 * 24 * time.Hour }, 10080},
		{"29 minutes", func(u *LaneUse) { u.NoneFor = 29 * time.Minute }, 0},
		{"just short of 30 minutes", func(u *LaneUse) { u.NoneFor = 30*time.Minute - time.Nanosecond }, 0},
		{"how long is not known", func(u *LaneUse) { u.NoneFor = 0 }, 0},
		{"no key", func(u *LaneUse) { u.Slots = 0 }, 0},
		{"one lane working", func(u *LaneUse) { u.Working = 1 }, 0},
		{"lanes not verified", func(u *LaneUse) { u.Verified = false }, 0},
		{"not an ordinary wake", func(u *LaneUse) { u.OrdinaryWake = false }, 0},
		{"a notice on its own", func(u *LaneUse) { u.NoticeOnly = true }, 0},
		{"after a refusal", func(u *LaneUse) { u.AfterRefusal = true }, 0},
		{"a person's reply", func(u *LaneUse) { u.PersonReply = true }, 0},
		{"the day's lane cap", func(u *LaneUse) { u.AtDailyCap = true }, 0},
		{"a lane at a usage limit", func(u *LaneUse) { u.LaneLimited = true }, 0},
		{"a usage warning", func(u *LaneUse) { u.UsageWarned = true }, 0},
		{"the device overloaded", func(u *LaneUse) { u.Overloaded = true }, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := due()
			tc.mut(&u)
			line, ok := LanesLineDue(u)
			if ok != (tc.minutes > 0) || line.Minutes != tc.minutes || ok && line.Slots != 4 {
				t.Fatalf("%+v due %t, want %d minutes", line, ok, tc.minutes)
			}
		})
	}
}

func TestOnlyOrdinaryWakesCarryTheLanesLine(t *testing.T) {
	for _, tc := range []struct {
		d    Decision
		want bool
	}{
		{Decision{Action: Wake, Reason: IdleWakeReason, IdleWake: true}, true},
		{Decision{Action: Wake, Reason: LaneSettledWakeReason, LaneSettledWake: true}, true},
		{Decision{Action: Wake, Reason: AssignmentWakeReason, IdleWake: true, AssignmentWake: true}, false},
		{Decision{Action: Wake, Reason: ReplyWakeReason, ReplyWake: true}, false},
		{Decision{Action: Wake, Reason: LaneSlotsWakeReason, LaneSlotsWake: true}, false},
		{Decision{Action: Wake, Reason: ChildErrorWakeReason, ChildErrorWake: true}, false},
		{Decision{Action: Wake, Reason: HostOverloadWakeReason, HostOverloadWake: true}, false},
		{Decision{Action: Wake, Reason: UsageWarningWakeReason, UsageWarningWake: true}, false},
		{Decision{Action: Nudge, Reason: "no progress for 30m"}, false},
		{Decision{Action: Reprompt, Reason: "error: unknown"}, false},
		{Decision{Action: Handoff}, false},
		{Decision{Action: SwitchBack}, false},
		{Decision{Action: AwaitUser}, false},
		{Decision{Action: None}, false},
	} {
		if got := OrdinaryWake(tc.d); got != tc.want {
			t.Errorf("%s %q: %t, want %t", tc.d.Action, tc.d.Reason, got, tc.want)
		}
	}
}
