package decide

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestObservedTargetIsNeverWoken(t *testing.T) {
	h := time.Hour
	for _, tc := range []struct {
		name string
		mut  func(*Input)
		want Action
	}{
		{"idle", func(i *Input) { i.Obs.State = Idle }, None},
		{"idle long after the last wake", func(i *Input) { i.Obs.State, i.SinceWake = Idle, 24*h }, None},
		{"active and stalled", func(i *Input) {
			i.Obs.State, i.ProgressTracked, i.UnchangedFor, i.StallAfter = Active, true, 24*h, h
		}, None},
		{"error with re-prompts left", func(i *Input) { i.Obs.State, i.Obs.ErrorClass = Error, ErrUnknown }, None},
		{"a usage limit with a fallback", func(i *Input) {
			i.Obs.State, i.Obs.ErrorClass = Error, ErrRateLimit
			i.Failover = Failover{Eligible: true, Available: true}
		}, None},
		{"switch-back ready", func(i *Input) { i.Obs.State, i.SwitchBackReady = Idle, true }, None},
		{"children errored", func(i *Input) { i.Obs.State, i.Obs.ActiveChildren, i.Obs.ErroredChildren = Idle, 1, []string{"child"} }, None},
		{"waiting on a person", func(i *Input) { i.Obs.State, i.Obs.AwaitingInput = Active, true }, None},
		{"unknown", func(i *Input) { i.Obs.State = Unknown }, None},
		{"stop while active", func(i *Input) { i.Obs.State, i.Control.Stop = Active, true }, None},
		{"gone", func(i *Input) { i.Obs.State, i.Obs.Gone = Idle, true }, None},
		{"paused", func(i *Input) { i.Obs.State, i.Control.Paused = Idle, true }, None},
	} {
		in := base()
		in.ObservedOnly = true
		tc.mut(&in)
		d := Decide(in)
		if d.Action != tc.want {
			t.Errorf("%s: %s (%q), want %s", tc.name, d.Action, d.Reason, tc.want)
		}
		if d.Action == None && !strings.Contains(d.Reason, "observed") && d.Reason != "paused" && d.Reason != ChatClosedReason {
			t.Errorf("%s: the reason %q does not say the session is observed", tc.name, d.Reason)
		}
		if tc.name == "idle" {
			in.ObservedOnly = false
			if d := Decide(in); d.Action != Wake {
				t.Fatalf("control: an ordinary idle target gets %s, want wake", d.Action)
			}
		}
	}
	if got := observedReason(Observation{State: Error}); got != "its last turn ended in error"+ObservedReasonSuffix {
		t.Fatal(got)
	}
	for _, tc := range []struct {
		name string
		obs  Observation
		want string
	}{
		{"idle", Observation{State: Idle}, "between turns"},
		{"background work", Observation{State: Idle, Background: 1}, "between turns, with background work running"},
		{"child work", Observation{State: Idle, ActiveChildren: 2}, "between turns, with child work running"},
		{"child work unverified", Observation{State: Idle, ChildrenUnverified: true}, "between turns, with child work unverified"},
		{"child work running and unverified", Observation{State: Idle, ActiveChildren: 1, ChildrenUnverified: true}, "between turns, with child work running"},
		{"working with child work", Observation{State: Active, ActiveChildren: 1}, "working"},
		{"waiting with child work", Observation{State: Active, AwaitingInput: true, ActiveChildren: 1}, "waiting on a person"},
		{"unknown with child work unverified", Observation{State: Unknown, ChildrenUnverified: true}, "status unknown"},
	} {
		if got := observedReason(tc.obs); got != tc.want+ObservedReasonSuffix {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want+ObservedReasonSuffix)
		}
		in := base()
		in.ObservedOnly, in.Obs = true, tc.obs
		if d := Decide(in); d.Action != None || d.Reason != tc.want+ObservedReasonSuffix {
			t.Errorf("%s: an observed loop gets %s (%q)", tc.name, d.Action, d.Reason)
		}
	}
}

func TestObservedTargetWithWakeOnly(t *testing.T) {
	h := time.Hour
	for _, tc := range []struct {
		name string
		mut  func(*Input)
		want Action
	}{
		{"idle wakes", func(i *Input) { i.Obs.State = Idle }, Wake},
		{"active and stalled is not nudged", func(i *Input) {
			i.Obs.State, i.ProgressTracked, i.UnchangedFor, i.StallAfter = Active, true, 24*h, h
		}, None},
		{"error is not re-prompted", func(i *Input) { i.Obs.State, i.Obs.ErrorClass = Error, ErrUnknown }, None},
		{"a limit with a fallback is not handed off", func(i *Input) {
			i.Obs.State, i.Obs.ErrorClass = Error, ErrRateLimit
			i.Failover = Failover{Eligible: true, Available: true}
		}, None},
		{"waiting on a person", func(i *Input) { i.Obs.State, i.Obs.AwaitingInput = Active, true }, None},
		{"background work", func(i *Input) { i.Obs.State, i.Obs.Background = Idle, 1 }, None},
		{"child work running", func(i *Input) { i.Obs.State, i.Obs.ActiveChildren = Idle, 1 }, None},
		{"child work unverified", func(i *Input) { i.Obs.State, i.Obs.ChildrenUnverified = Idle, true }, None},
		{"child work running and unverified", func(i *Input) { i.Obs.State, i.Obs.ActiveChildren, i.Obs.ChildrenUnverified = Idle, 2, true }, None},
		{"unknown", func(i *Input) { i.Obs.State = Unknown }, None},
		{"stop", func(i *Input) { i.Obs.State, i.Control.Stop = Active, true }, None},
		{"paused", func(i *Input) { i.Obs.State, i.Control.Paused = Idle, true }, None},
		{"send limit holds", func(i *Input) { i.Obs.State, i.SendLimitReached = Idle, true }, AwaitUser},
		{"gone waits", func(i *Input) { i.Obs.State, i.Obs.Gone = Idle, true }, None},
		{"switch-back is never made", func(i *Input) { i.Obs.State, i.SwitchBackReady = Idle, true }, None},
	} {
		in := base()
		in.ObservedOnly, in.ObservedWake = true, true
		tc.mut(&in)
		d := Decide(in)
		if d.Action != tc.want {
			t.Errorf("%s: %s (%q), want %s", tc.name, d.Action, d.Reason, tc.want)
		}
	}
	in := base()
	in.ObservedWake, in.Obs.State, in.ProgressTracked, in.UnchangedFor, in.StallAfter = true, Active, true, 24*h, h
	if d := Decide(in); d.Action != Nudge {
		t.Fatalf("an ordinary target with ObservedWake: %s", d.Action)
	}
}

func TestObservedWakeIsAnAllowList(t *testing.T) {
	if !OrdinaryIdleWake(Decision{Action: Wake, Reason: "idle", IdleWake: true}) {
		t.Fatal("the ordinary idle wake is not allowed")
	}
	if OrdinaryIdleWake(Decision{Action: Wake}) || OrdinaryIdleWake(Decision{Action: Nudge, IdleWake: true}) {
		t.Fatal("a wake that is not the idle rule's, or a nudge, is allowed")
	}
	rt := reflect.TypeOf(Decision{})
	flags := 0
	for i := 0; i < rt.NumField(); i++ {
		f := rt.Field(i)
		if f.Name == "IdleWake" || !strings.HasSuffix(f.Name, "Wake") || f.Type.Kind() != reflect.Bool {
			continue
		}
		flags++
		d := Decision{Action: Wake, Reason: IdleWakeReason, IdleWake: true}
		reflect.ValueOf(&d).Elem().Field(i).SetBool(true)
		if OrdinaryIdleWake(d) {
			t.Errorf("a wake with %s is allowed", f.Name)
		}
	}
	if flags < 4 {
		t.Fatalf("found %d wake kinds; expected at least ChildErrorWake, AssignmentWake, UsageWarningWake and HostOverloadWake", flags)
	}
	for name, mut := range map[string]func(*Input){
		"child errors": func(i *Input) {
			i.Obs.ErroredChildren, i.UnannouncedErroredChildren, i.MaxChildErrorNotices = []string{"c"}, 1, 3
		},
		"usage warning": func(i *Input) { i.UsageWarning = true },
		"host overload": func(i *Input) { i.HostOverload = true },
		"assignment":    func(i *Input) { i.AssignmentReady = 1 },
		"lane slots":    func(i *Input) { i.LaneSlots = freeLaneSlots() },
	} {
		in := base()
		in.Obs.State, in.Obs.ActiveChildren = Idle, 1
		mut(&in)
		ordinary := Decide(in)
		if ordinary.Action != Wake {
			t.Fatalf("%s: the ordinary rules give %s (%q); the case needs a notice wake", name, ordinary.Action, ordinary.Reason)
		}
		in.ObservedOnly, in.ObservedWake = true, true
		if d := Decide(in); d.Action != None {
			t.Errorf("%s: an observed target gets %s (%q)", name, d.Action, d.Reason)
		}
	}
}

func TestAFinishedLaneNeitherWakesNorStarvesAnObservedTarget(t *testing.T) {
	for name, tc := range map[string]struct {
		state    State
		children int
		want     Action
	}{
		"idle, no lane running":   {Idle, 0, Wake},
		"idle, a lane running":    {Idle, 1, None},
		"working, no lane":        {Active, 0, None},
		"errored, a lane settled": {Error, 0, None},
	} {
		in := base()
		in.Obs.State, in.Obs.ActiveChildren = tc.state, tc.children
		if tc.state == Error {
			in.Obs.ErrorClass = ErrUnknown
		}
		in.UnannouncedLanes, in.MaxLaneNotices = 2, 3
		in.ObservedOnly, in.ObservedWake = true, true
		d := Decide(in)
		if d.Action != tc.want || d.LaneSettledWake {
			t.Errorf("%s: %s (%q), lane wake %v; want %s and never the finished-lane wake", name, d.Action, d.Reason, d.LaneSettledWake, tc.want)
		}
		if tc.want == Wake && !OrdinaryIdleWake(d) {
			t.Errorf("%s: the wake is not the ordinary idle wake: %+v", name, d)
		}
		in.ObservedWake = false
		if d := Decide(in); d.Action != None {
			t.Errorf("%s: a target that is never woken gets %s (%q)", name, d.Action, d.Reason)
		}
	}
	in := base()
	in.Obs.State = Idle
	in.UnannouncedLanes, in.MaxLaneNotices = 2, 3
	if d := Decide(in); !d.LaneSettledWake {
		t.Fatalf("the ordinary rules no longer choose the finished-lane wake: %+v", d)
	}
}

func TestOrdinaryIdleWakeNeedsTheIdleReason(t *testing.T) {
	if OrdinaryIdleWake(Decision{Action: Wake, Reason: "some future wake", IdleWake: true}) {
		t.Fatal("a wake with IdleWake and another reason is allowed")
	}
	in := base()
	in.Obs.State = Idle
	if d := Decide(in); d.Reason != IdleWakeReason || !OrdinaryIdleWake(d) {
		t.Fatalf("the idle rule's own wake: %+v", d)
	}
}

func TestObservedLimitWaitsAndDeclinedTurnsHold(t *testing.T) {
	h := time.Hour
	for _, tc := range []struct {
		name   string
		mut    func(*Input)
		want   Action
		wait   LimitWait
		reason string
	}{
		{"an errored turn at a limit with a reset waits", func(i *Input) {
			i.Obs.State, i.Obs.ErrorClass, i.Failover.ResetIn = Error, ErrRateLimit, 3*h
		}, None, WaitNoFallback, "resets in 3h0m0s"},
		{"an idle session at a spent window is not woken", func(i *Input) {
			i.Obs.State, i.Obs.ErrorClass, i.Obs.IdleUsageLimit, i.Failover.ResetIn = Error, ErrRateLimit, true, 3*h
		}, None, WaitNoFallback, "resets in 3h0m0s"},
		{"a limit with a fallback configured elsewhere is never handed off", func(i *Input) {
			i.Obs.State, i.Obs.ErrorClass = Error, ErrRateLimit
			i.Failover = Failover{Eligible: true, Available: true, ResetIn: 3 * h}
		}, None, WaitNoFallback, "resets in 3h0m0s"},
		{"a limit with no reset time is not woken", func(i *Input) {
			i.Obs.State, i.Obs.ErrorClass, i.Obs.ResetUnknown = Error, ErrRateLimit, true
		}, None, "", "no reported reset time"},
		{"a restricted turn holds for a person", func(i *Input) {
			i.Obs.State, i.Obs.ErrorClass = Error, ErrRestricted
		}, AwaitUser, "", RestrictedReason},
		{"a restricted turn with a reset time is not a limit", func(i *Input) {
			i.Obs.State, i.Obs.ErrorClass, i.Failover.ResetIn = Error, ErrRestricted, 3*h
			i.Failover.Eligible, i.Failover.Available = true, true
		}, AwaitUser, "", RestrictedReason},
		{"a refused turn holds for a person", func(i *Input) {
			i.Obs.State, i.Obs.ErrorClass = Error, ErrRefused
		}, AwaitUser, "", ObservedDeclinedReason},
		{"a refused turn is never re-prompted after the spacing", func(i *Input) {
			i.Obs.State, i.Obs.ErrorClass, i.SinceRefusal, i.RefusalStreak = Error, ErrRefused, 24*h, 1
		}, AwaitUser, "", ObservedDeclinedReason},
		{"a restricted turn a person resumed is left alone", func(i *Input) {
			i.Obs.State, i.Obs.ErrorClass, i.DeclineAcknowledged = Error, ErrRestricted, true
		}, None, "", ObservedDeclineResumedNote},
		{"an unknown class stays an errored turn", func(i *Input) {
			i.Obs.State, i.Obs.ErrorClass, i.Failover.ResetIn = Error, ErrUnknown, 3*h
		}, None, "", "its last turn ended in error"},
		{"pause wins over a declined turn", func(i *Input) {
			i.Obs.State, i.Obs.ErrorClass, i.Control.Paused = Error, ErrRestricted, true
		}, None, "", "paused"},
		{"stop wins over a declined turn", func(i *Input) {
			i.Obs.State, i.Obs.ErrorClass, i.Control.Stop = Error, ErrRefused, true
		}, None, "", ObservedStopReason},
		{"a hold already in place wins over a limit", func(i *Input) {
			i.Obs.State, i.Obs.ErrorClass, i.Failover.ResetIn, i.Control.AwaitingUser = Error, ErrRateLimit, 3*h, true
		}, None, "", "awaiting user"},
	} {
		for _, wakes := range []bool{false, true} {
			in := base()
			in.ObservedOnly, in.ObservedWake = true, wakes
			tc.mut(&in)
			d := Decide(in)
			name := tc.name
			if wakes {
				name += " (wake_only)"
			}
			if d.Action != tc.want {
				t.Errorf("%s: %s (%q), want %s", name, d.Action, d.Reason, tc.want)
				continue
			}
			if !strings.Contains(d.Reason, tc.reason) {
				t.Errorf("%s: the reason is %q, want it to contain %q", name, d.Reason, tc.reason)
			}
			if d.LimitWait != tc.wait {
				t.Errorf("%s: limit wait %q, want %q", name, d.LimitWait, tc.wait)
			}
		}
	}
	in := base()
	in.Obs.State, in.Obs.ErrorClass = Error, ErrRefused
	if d := Decide(in); d.Action == AwaitUser && d.Reason == ObservedDeclinedReason {
		t.Fatalf("control: an ordinary target takes the observed hold: %+v", d)
	}
}

func TestAClosedChatWaitsAndEveryOtherHoldWins(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*Input)
		action Action
		reason string
	}{
		{"closed", func(*Input) {}, None, ChatClosedReason},
		{"deadline", func(in *Input) { in.DeadlineReached = true }, AwaitUser, "loop deadline reached; revise loop.limits.deadline before resuming"},
		{"no progress", func(in *Input) { in.NoProgressReached = true }, AwaitUser, noProgressDecision(base()).Reason},
		{"closed with a person's reply waiting", func(in *Input) { in.RepliesPending = 1 }, None, ChatClosedReason},
		{"closed with a finished lane", func(in *Input) { in.UnannouncedLanes = 1 }, None, ChatClosedReason},
		{"stopped", func(in *Input) { in.Control.Stop = true }, None, ObservedStopReason},
		{"turned off", func(in *Input) { in.Control.Enabled = false }, None, "disabled"},
		{"paused", func(in *Input) { in.Control.Paused = true }, None, "paused"},
		{"held for a person", func(in *Input) { in.Control.AwaitingUser = true }, None, "awaiting user"},
		{"completed", func(in *Input) { in.Control.Completed = true }, None, "completed"},
		{"send limit", func(in *Input) { in.SendLimitReached = true }, AwaitUser, SendLimitReason},
		{"refused turn", func(in *Input) { in.Obs.State, in.Obs.ErrorClass = Error, ErrRefused }, AwaitUser, ObservedDeclinedReason},
		{"restricted turn", func(in *Input) { in.Obs.State, in.Obs.ErrorClass = Error, ErrRestricted }, AwaitUser, RestrictedReason},
	} {
		for _, wakes := range []bool{false, true} {
			in := base()
			in.ObservedOnly, in.ObservedWake = true, wakes
			in.Obs.State, in.Obs.Gone = Idle, true
			tc.change(&in)
			if d := Decide(in); d.Action != tc.action || d.Reason != tc.reason {
				t.Errorf("%s (wake_only %v): %s (%q), want %s (%q)", tc.name, wakes, d.Action, d.Reason, tc.action, tc.reason)
			}
		}
	}
	in := base()
	in.Obs.State, in.Obs.Gone = Idle, true
	if d := Decide(in); d.Action != AwaitUser || d.Reason != TargetGoneReason {
		t.Errorf("any other target that is gone: %s (%q), want it held for a person", d.Action, d.Reason)
	}
}

func TestAClosedChatPreservesWakeOnlyHolds(t *testing.T) {
	for _, tc := range []struct {
		reason string
		set    func(*Input)
	}{
		{ProviderRestrictedReason, func(in *Input) { in.ProviderRestricted = true }},
		{ProviderRestrictionUnreadableReason, func(in *Input) { in.ProviderRestrictionUnreadable = true }},
		{AccountHeldReason, func(in *Input) { in.AccountHeld = true }},
		{AccountHoldsUnreadableReason, func(in *Input) { in.AccountHoldsUnreadable = true }},
		{TokenLimitReason, func(in *Input) { in.MaxTokens, in.LedgerTokens = 5, 5 }},
		{CostLimitReason, func(in *Input) { in.MaxCostEstimate, in.LedgerCostUSD = 1, 1 }},
	} {
		in := base()
		in.ObservedOnly, in.ObservedWake = true, true
		tc.set(&in)
		open := Decide(in)
		in.Obs.Gone = true
		if d := Decide(in); d.Action != AwaitUser || d.Reason != tc.reason || d.ProviderRestricted != open.ProviderRestricted || d.BudgetLimitHold != open.BudgetLimitHold {
			t.Errorf("closed: %+v, want %q with flags from %+v", d, tc.reason, open)
		}
		in.ObservedWake = false
		if d := Decide(in); d.Action != None || d.Reason != ChatClosedReason {
			t.Errorf("observation alone picked up %q: %+v", tc.reason, d)
		}
	}
}

func TestAChatClosedLongerThanItsBoundHoldsForAPerson(t *testing.T) {
	day := 24 * time.Hour
	for _, tc := range []struct {
		name   string
		change func(*Input)
		action Action
		reason string
	}{
		{"under the bound", func(in *Input) { in.ChatClosedFor = day - time.Minute }, None, ChatClosedReason},
		{"at the bound", func(*Input) {}, AwaitUser, ChatClosedHoldReason},
		{"no bound given", func(in *Input) { in.ChatClosedLimit = 0 }, None, ChatClosedReason},
		{"open again", func(in *Input) { in.Obs.Gone, in.Control.Paused = false, true }, None, "paused"},
		{"stopped", func(in *Input) { in.Control.Stop = true }, None, ObservedStopReason},
		{"paused", func(in *Input) { in.Control.Paused = true }, None, "paused"},
		{"already held", func(in *Input) { in.Control.AwaitingUser = true }, None, "awaiting user"},
		{"deadline", func(in *Input) { in.DeadlineReached = true }, AwaitUser, "loop deadline reached; revise loop.limits.deadline before resuming"},
		{"restricted turn", func(in *Input) { in.Obs.State, in.Obs.ErrorClass = Error, ErrRestricted }, AwaitUser, RestrictedReason},
	} {
		for _, wakes := range []bool{false, true} {
			in := base()
			in.ObservedOnly, in.ObservedWake = true, wakes
			in.Obs.State, in.Obs.Gone = Idle, true
			in.ChatClosedFor, in.ChatClosedLimit = day, day
			tc.change(&in)
			d := Decide(in)
			if d.Action != tc.action || d.Reason != tc.reason {
				t.Errorf("%s (wake_only %v): %s (%q), want %s (%q)", tc.name, wakes, d.Action, d.Reason, tc.action, tc.reason)
			}
			if d.ChatClosedHold != (tc.reason == ChatClosedHoldReason) || d.ChatClosed != (tc.reason == ChatClosedReason) {
				t.Errorf("%s (wake_only %v): marked closed %v, closed hold %v", tc.name, wakes, d.ChatClosed, d.ChatClosedHold)
			}
		}
	}
	in := base()
	in.Obs.State, in.Obs.Gone = Idle, true
	in.ChatClosedFor, in.ChatClosedLimit = day, day
	if d := Decide(in); d.Action != AwaitUser || d.Reason != TargetGoneReason || d.ChatClosedHold {
		t.Errorf("control: a target that is not observed: %s (%q)", d.Action, d.Reason)
	}
}
