package decide

import "testing"

func TestDecideSendWindow(t *testing.T) {
	open := func() *SendWindowFacts {
		return &SendWindowFacts{Generation: 3, Target: "primary", BaseSeq: 100, Own: []int64{104, 110}, Synced: true}
	}
	base := func() SendWindowInput {
		return SendWindowInput{Max: 200, Used: 150, Window: open(), OwnerKnown: true, Generation: 3, Target: "primary", PersonKnown: true, PersonSeqs: []int64{90, 104, 110}, LogSeq: 120}
	}
	for _, tc := range []struct {
		name string
		edit func(*SendWindowInput)
		want SendWindowDecision
	}{
		{"only looptender's own tells, matched by sequence: no renewal", func(in *SendWindowInput) {}, SendWindowDecision{}},
		{"a person's message in the same check as looptender's own wake renews", func(in *SendWindowInput) { in.PersonSeqs = append(in.PersonSeqs, 111) }, SendWindowDecision{Action: SendWindowRenew, Cause: SendWindowPersonMessage}},
		{"a message from before the window does not renew", func(in *SendWindowInput) { in.PersonSeqs = []int64{99, 100, 104} }, SendWindowDecision{}},
		{"an own tell without a sequence is offset by the count", func(in *SendWindowInput) {
			in.Window.Unmatched = 1
			in.PersonSeqs = append(in.PersonSeqs, 115)
		}, SendWindowDecision{}},
		{"a person's message beyond an unmatched own tell renews", func(in *SendWindowInput) {
			in.Window.Unmatched = 1
			in.PersonSeqs = append(in.PersonSeqs, 115, 116)
		}, SendWindowDecision{Action: SendWindowRenew, Cause: SendWindowPersonMessage}},
		{"no allowance configured: nothing to renew", func(in *SendWindowInput) { in.Max = 0; in.PersonSeqs = []int64{111} }, SendWindowDecision{}},
		{"no window yet: start counting without renewing", func(in *SendWindowInput) { in.Window = nil; in.PersonSeqs = []int64{111} }, SendWindowDecision{Action: SendWindowRebase}},
		{"a new owner generation renews", func(in *SendWindowInput) { in.Generation = 4 }, SendWindowDecision{Action: SendWindowRenew, Cause: SendWindowTransfer}},
		{"looptender's own handoff raising the generation is not a transfer", func(in *SendWindowInput) { in.Generation, in.OwnerFollowed = 4, true }, SendWindowDecision{Action: SendWindowRebase}},
		{"a first known owner is not a transfer", func(in *SendWindowInput) { in.Window.Generation = 0; in.Generation = 1 }, SendWindowDecision{Action: SendWindowRebase}},
		{"a send no window counted: start counting again without renewing", func(in *SendWindowInput) { in.Window.Synced = false; in.PersonSeqs = []int64{111} }, SendWindowDecision{Action: SendWindowRebase}},
		{"a new owner generation renews even when the count is out of step", func(in *SendWindowInput) { in.Window.Synced = false; in.Generation = 4 }, SendWindowDecision{Action: SendWindowRenew, Cause: SendWindowTransfer}},
		{"a new owner generation beats a moved target", func(in *SendWindowInput) { in.Generation = 4; in.Target = "fallback" }, SendWindowDecision{Action: SendWindowRenew, Cause: SendWindowTransfer}},
		{"an older generation does not renew", func(in *SendWindowInput) { in.Generation = 2 }, SendWindowDecision{}},
		{"an unknown owner does not renew", func(in *SendWindowInput) { in.OwnerKnown = false; in.Generation = 9 }, SendWindowDecision{}},
		{"another conversation: start counting again without renewing", func(in *SendWindowInput) { in.Target = "fallback"; in.PersonSeqs = []int64{111} }, SendWindowDecision{Action: SendWindowRebase}},
		{"no structured message record: no renewal", func(in *SendWindowInput) { in.PersonKnown = false; in.PersonSeqs = []int64{111} }, SendWindowDecision{}},
		{"a log that went backwards: start again without renewing", func(in *SendWindowInput) { in.LogSeq = 50; in.PersonSeqs = []int64{111} }, SendWindowDecision{Action: SendWindowRebase}},
		{"nothing spent in this window: move the baseline only", func(in *SendWindowInput) { in.Used = 0; in.PersonSeqs = []int64{111} }, SendWindowDecision{Action: SendWindowRebase}},
		{"a transfer with nothing spent: move the baseline only", func(in *SendWindowInput) { in.Used = 0; in.Generation = 4 }, SendWindowDecision{Action: SendWindowRebase}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := base()
			tc.edit(&in)
			if got := DecideSendWindow(in); got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestSendReserve(t *testing.T) {
	for _, tc := range []struct {
		max, used int64
		reserve   int64
		near      bool
	}{
		{0, 500, 0, false},
		{-1, 0, 0, false},
		{1, 0, 1, true},
		{5, 3, 1, false},
		{5, 4, 1, true},
		{20, 17, 2, false},
		{20, 18, 2, true},
		{200, 179, 20, false},
		{200, 180, 20, true},
		{201, 180, 21, true},
		{200, 200, 20, true},
	} {
		if got := SendReserve(tc.max); got != tc.reserve {
			t.Fatalf("SendReserve(%d) = %d, want %d", tc.max, got, tc.reserve)
		}
		if got := SendsNearCap(tc.max, tc.used); got != tc.near {
			t.Fatalf("SendsNearCap(%d, %d) = %t, want %t", tc.max, tc.used, got, tc.near)
		}
	}
}

func TestNearTheCapIdleWakesThatChangedNothingAreWithheldFirst(t *testing.T) {
	idle := func() Input {
		return Input{Control: Control{Enabled: true}, InWindow: true, Obs: Observation{State: Idle}}
	}
	for _, tc := range []struct {
		name     string
		edit     func(*Input)
		action   Action
		withheld bool
	}{
		{"far from the cap an unchanged idle wake is sent", func(in *Input) { in.IdleUnchanged = true }, Wake, false},
		{"near the cap a changed idle wake is sent", func(in *Input) { in.SendsNearCap = true }, Wake, false},
		{"near the cap an unchanged idle wake is withheld", func(in *Input) { in.SendsNearCap, in.IdleUnchanged = true, true }, None, true},
		{"a lane that settled still wakes", func(in *Input) {
			in.SendsNearCap, in.IdleUnchanged = true, true
			in.UnannouncedLanes, in.MaxLaneNotices = 1, 3
		}, Wake, false},
		{"a lane error notice still goes", func(in *Input) {
			in.SendsNearCap, in.IdleUnchanged = true, true
			in.Obs.ErroredChildren = []string{"thr_example_lane"}
			in.UnannouncedErroredChildren, in.MaxChildErrorNotices = 1, 3
		}, Wake, false},
		{"an error is still re-prompted", func(in *Input) {
			in.SendsNearCap, in.IdleUnchanged = true, true
			in.Obs.State, in.Obs.ErrorClass, in.MaxReprompts = Error, ErrUnknown, 3
		}, Reprompt, false},
		{"a stall is still nudged", func(in *Input) {
			in.SendsNearCap, in.IdleUnchanged = true, true
			in.Obs.State, in.ProgressTracked, in.StallAfter, in.UnchangedFor, in.MaxNudges, in.SinceWake = Active, true, 1, 2, 3, 2
		}, Nudge, false},
		{"pause still wins", func(in *Input) {
			in.SendsNearCap, in.IdleUnchanged = true, true
			in.Control.Paused = true
		}, None, false},
		{"the spent allowance still holds", func(in *Input) {
			in.SendsNearCap, in.IdleUnchanged, in.SendLimitReached = true, true, true
		}, AwaitUser, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := idle()
			tc.edit(&in)
			got := Decide(in)
			if got.Action != tc.action || got.SendReserveWithheld != tc.withheld {
				t.Fatalf("got %+v", got)
			}
			if tc.withheld && got.Reason != SendReserveReason {
				t.Fatalf("reason %q", got.Reason)
			}
		})
	}
}
