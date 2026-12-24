package decide

import (
	"testing"
	"time"
)

func freeLaneSlots() LaneSlots {
	return LaneSlots{Slots: 4, Verified: true, Changed: true, TurnEndKnown: true, SinceTurnEnd: 2 * time.Hour}
}

func TestLaneSlotsWake(t *testing.T) {
	m := time.Minute
	const busy = "child work running"
	cases := []struct {
		name   string
		mut    func(*Input)
		want   Action
		reason string
	}{
		{"one of four working", func(*Input) {}, Wake, LaneSlotsWakeReason},
		{"three of four working", func(i *Input) { i.Obs.ActiveChildren = 3 }, Wake, LaneSlotsWakeReason},
		{"every slot in use", func(i *Input) { i.Obs.ActiveChildren = 4 }, None, busy},
		{"more lanes than slots", func(i *Input) { i.Obs.ActiveChildren = 5 }, None, busy},
		{"no key", func(i *Input) { i.LaneSlots = LaneSlots{} }, None, busy},
		{"no key, everything else free", func(i *Input) { i.LaneSlots.Slots = 0 }, None, busy},
		{"no lanes: the ordinary wake", func(i *Input) { i.Obs.ActiveChildren = 0 }, Wake, IdleWakeReason},
		{"already told for these lanes", func(i *Input) { i.LaneSlots.Changed = false }, None, busy},
		{"lane list not verified", func(i *Input) { i.LaneSlots.Verified = false }, None, busy},
		{"lane discovery unverified", func(i *Input) { i.Obs.ChildrenUnverified = true }, None, busy},
		{"lane cap reached", func(i *Input) { i.LaneSlots.AtCap = true }, None, busy},
		{"device overloaded", func(i *Input) { i.LaneSlots.Overloaded = true }, None, busy},
		{"turn end unknown", func(i *Input) { i.LaneSlots.TurnEndKnown = false }, None, busy},
		{"turn ended just now", func(i *Input) { i.LaneSlots.SinceTurnEnd = 59 * m }, None, busy},
		{"turn ended an interval ago", func(i *Input) { i.LaneSlots.SinceTurnEnd = 60 * m }, Wake, LaneSlotsWakeReason},
		{"turn end ahead of the clock", func(i *Input) { i.LaneSlots.SinceTurnEnd = -m }, None, busy},
		{"sent just now", func(i *Input) { i.SinceWake = 59 * m }, None, busy},
		{"idle spacing", func(i *Input) {
			i.IdleSpacing = IdleSpacing{First: 3 * time.Hour, Max: 6 * time.Hour, Unchanged: 1, SinceIdleWake: 2 * time.Hour}
		}, None, busy},
		{"send allowance nearly spent", func(i *Input) { i.SendsNearCap = true }, None, busy},
		{"messages queued", func(i *Input) { i.Obs.Queued = 1 }, None, busy},
		{"background work", func(i *Input) { i.Obs.Background = 1 }, None, busy},
		{"retry in progress", func(i *Input) { i.Obs.Retrying = true }, None, busy},
		{"retry state unverified", func(i *Input) { i.Obs.RetryUnverified = true }, None, busy},
		{"outside the window", func(i *Input) { i.InWindow = false }, None, busy},
		{"network down", func(i *Input) { i.NetworkDown = true }, None, NetworkDownReason},
		{"a return to a preferred route is due", func(i *Input) { i.SwitchBackReady = true }, None, busy},
		{"a usage switch is due", func(i *Input) {
			i.Failover.Available = true
			i.QuotaSwitch = QuotaSwitch{Threshold: 0.8, ReadingAvailable: true, MaxAge: time.Hour, HighestUsed: 0.9}
		}, None, busy},
		{"a usage hold is due", func(i *Input) {
			i.HoldAt = QuotaHold{Threshold: 0.8, ReadingAvailable: true, MaxAge: time.Hour, Used: 0.9}
		}, None, busy},
		{"a spending hold is due", func(i *Input) { i.MeteredTurn = &SpendGate{Hold: true, Reason: "spend"} }, None, busy},
		{"session active", func(i *Input) { i.Obs.State = Active }, None, busy},
		{"session pending", func(i *Input) { i.Obs.State = Pending }, None, busy},
		{"session state unknown", func(i *Input) { i.Obs.State = Unknown }, None, busy},
		{"stop", func(i *Input) { i.Control.Stop = true }, None, "stop requested; session not running"},
		{"disabled", func(i *Input) { i.Control.Enabled = false }, None, "disabled"},
		{"paused", func(i *Input) { i.Control.Paused = true }, None, "paused"},
		{"awaiting user", func(i *Input) { i.Control.AwaitingUser = true }, None, "awaiting user"},
		{"completed", func(i *Input) { i.Control.Completed = true }, None, "completed"},
		{"person in the session", func(i *Input) { i.PersonClaim = PersonClaimHeld }, None, PersonInSessionReason},
		{"pending interaction", func(i *Input) { i.Obs.AwaitingInput = true }, None, "waiting on a person (pending interaction)"},
		{"lane waiting on a person", func(i *Input) { i.Obs.AwaitingChildren = []string{"thr_example"} }, AwaitUser, ""},
		{"deadline", func(i *Input) { i.DeadlineReached = true }, AwaitUser, ""},
		{"send limit", func(i *Input) { i.SendLimitReached = true }, AwaitUser, SendLimitReason},
		{"token limit", func(i *Input) { i.MaxTokens, i.LedgerTokens = 1, 1 }, AwaitUser, TokenLimitReason},
		{"cost limit", func(i *Input) { i.MaxCostEstimate, i.LedgerCostUSD = 1, 1 }, AwaitUser, CostLimitReason},
		{"no progress", func(i *Input) { i.NoProgressReached = true }, AwaitUser, ""},
		{"provider restricted", func(i *Input) { i.ProviderRestricted = true }, AwaitUser, ProviderRestrictedReason},
		{"session lost", func(i *Input) { i.Obs.SessionLost = true }, AwaitUser, SessionLostReason},
		{"lane error notice comes first", func(i *Input) {
			i.Obs.ErroredChildren, i.UnannouncedErroredChildren, i.MaxChildErrorNotices = []string{"c"}, 1, 3
		}, Wake, ChildErrorWakeReason},
		{"overload notice comes first", func(i *Input) { i.HostOverload = true }, Wake, HostOverloadWakeReason},
		{"declared assignments come first", func(i *Input) { i.AssignmentReady = 1 }, Wake, AssignmentWakeReason},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := base()
			in.Obs.ActiveChildren = 1
			in.LaneSlots = freeLaneSlots()
			tc.mut(&in)
			d := Decide(in)
			if d.Action != tc.want || (tc.reason != "" && d.Reason != tc.reason) || d.LaneSlotsWake != (d.Reason == LaneSlotsWakeReason) {
				t.Fatalf("%+v, want %s (%q)", d, tc.want, tc.reason)
			}
		})
	}
}

func TestLaneSlotsNoticeIsDeferredByAdmission(t *testing.T) {
	in := base()
	in.Obs.ActiveChildren, in.LaneSlots = 1, freeLaneSlots()
	if d := GateAdmission(Admission{Defer: true, Reason: "deferred"}, Decide(in)); d.Action != None {
		t.Fatalf("%+v", d)
	}
}

func TestLaneSlotsDoNotChangeOtherDecisions(t *testing.T) {
	for _, state := range []State{Active, Idle, Error, Stopping, Pending, Unknown} {
		for _, limit := range []bool{false, true} {
			in := base()
			in.Obs.State, in.Obs.IdleUsageLimit, in.Obs.ActiveChildren = state, limit, 1
			if state == Idle && !limit {
				continue
			}
			want := Decide(in)
			in.LaneSlots = freeLaneSlots()
			if got := Decide(in); got != want {
				t.Errorf("%s, usage limit %t: %+v, want %+v", state, limit, got, want)
			}
		}
	}
}

func TestLanesSettledOrWorking(t *testing.T) {
	of := func(complete bool, states ...string) *DirectChildren {
		c := &DirectChildren{Complete: complete, States: map[string]ChildState{}}
		for i, s := range states {
			c.States[string(rune('a'+i))] = ChildState{Execution: s}
		}
		return c
	}
	waiting := of(true, "idle")
	waiting.States["a"] = ChildState{Execution: "idle", PendingInteraction: true}
	for name, tc := range map[string]struct {
		c    *DirectChildren
		want bool
	}{
		"no direct list":     {nil, true},
		"working and done":   {of(true, "active", "idle", "error"), true},
		"incomplete list":    {of(false, "active", "idle"), false},
		"starting":           {of(true, "active", "starting"), false},
		"stopping":           {of(true, "active", "stopping"), false},
		"pending":            {of(true, "active", "pending"), false},
		"unknown":            {of(true, "active", "something new"), false},
		"waiting on a reply": {waiting, false},
	} {
		if got := LanesSettledOrWorking(tc.c); got != tc.want {
			t.Errorf("%s: %t", name, got)
		}
	}
}
