package decide

import (
	"math"
	"strings"
	"testing"
	"time"
)

var spendNow = time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

func policy() MeteredPolicy {
	return MeteredPolicy{LoopDailyCeilingUSD: 10, Routes: map[string]float64{"example-gateway": 4, "example-anthropic-key": 8}}
}

func TestMeteredPolicyProblems(t *testing.T) {
	for _, tc := range []struct {
		name string
		p    MeteredPolicy
		want []string
	}{
		{"nothing allowed needs no ceiling", MeteredPolicy{}, nil},
		{"allowed with both ceilings", policy(), nil},
		{"no loop ceiling", MeteredPolicy{Routes: map[string]float64{"example-gateway": 4}}, []string{"the loop's daily spend ceiling"}},
		{"no route ceiling", MeteredPolicy{LoopDailyCeilingUSD: 10, Routes: map[string]float64{"example-gateway": 0}}, []string{"example-gateway needs a positive daily spend ceiling"}},
		{"negative route ceiling", MeteredPolicy{LoopDailyCeilingUSD: 10, Routes: map[string]float64{"example-gateway": -1}}, []string{"example-gateway needs"}},
		{"infinite loop ceiling", MeteredPolicy{LoopDailyCeilingUSD: math.Inf(1), Routes: map[string]float64{"example-gateway": 4}}, []string{"the loop's daily spend ceiling"}},
		{"NaN route ceiling", MeteredPolicy{LoopDailyCeilingUSD: 10, Routes: map[string]float64{"example-gateway": math.NaN()}}, []string{"example-gateway needs"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.p.Problems()
			if len(got) != len(tc.want) {
				t.Fatalf("%q", got)
			}
			for i, w := range tc.want {
				if !strings.Contains(got[i], w) {
					t.Fatalf("%q lacks %q", got[i], w)
				}
			}
		})
	}
}

func TestMeteredPolicyAdmit(t *testing.T) {
	for _, tc := range []struct {
		name  string
		p     MeteredPolicy
		route string
		ok    bool
		code  string
	}{
		{"allowed", policy(), "example-gateway", true, ""},
		{"not listed", policy(), "never-seen-gateway", false, MeteredNotAllowed},
		{"nothing allowed", MeteredPolicy{}, "example-gateway", false, MeteredNotAllowed},
		{"listed without a route ceiling", MeteredPolicy{LoopDailyCeilingUSD: 10, Routes: map[string]float64{"example-gateway": 0}}, "example-gateway", false, MeteredNoCeiling},
		{"listed without a loop ceiling", MeteredPolicy{Routes: map[string]float64{"example-gateway": 4}}, "example-gateway", false, MeteredNoCeiling},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ok, why := tc.p.Admit(tc.route)
			if ok != tc.ok || !strings.HasPrefix(why, tc.code) || (ok && why != "") {
				t.Fatalf("%t %q", ok, why)
			}
		})
	}
}

func TestSumSpendPerRouteAndLoopPerUTCDay(t *testing.T) {
	east := time.FixedZone("example-east", 9*60*60)
	at := func(h, m int) time.Time { return time.Date(2026, 12, 14, h, m, 0, 0, time.UTC) }
	for _, tc := range []struct {
		name    string
		records []SpendRecord
		routes  map[string]float64
		loop    float64
		unknown []string
	}{
		{"nothing today", nil, map[string]float64{}, 0, nil},
		{"summed per route and for the loop", []SpendRecord{
			{Route: "example-gateway", At: at(1, 0), CostUSD: 1.25, Known: true},
			{Route: "example-gateway", At: at(2, 0), CostUSD: 0.75, Known: true},
			{Route: "example-anthropic-key", At: at(3, 0), CostUSD: 3, Known: true},
		}, map[string]float64{"example-gateway": 2, "example-anthropic-key": 3}, 5, nil},
		{"yesterday in UTC is not today even when it is today in another zone", []SpendRecord{
			{Route: "example-gateway", At: time.Date(2026, 12, 14, 8, 59, 0, 0, east), CostUSD: 9, Known: true},
			{Route: "example-gateway", At: at(0, 0), CostUSD: 1, Known: true},
		}, map[string]float64{"example-gateway": 1}, 1, nil},
		{"a turn with no reading leaves the route unknown", []SpendRecord{
			{Route: "example-gateway", At: at(1, 0), CostUSD: 1, Known: true},
			{ID: "t2", Route: "example-gateway", At: at(2, 0)},
		}, map[string]float64{"example-gateway": 1}, 1, []string{"example-gateway"}},
		{"a negative, NaN or infinite reading is no reading", []SpendRecord{
			{Route: "example-gateway", At: at(1, 0), CostUSD: -1, Known: true},
			{Route: "example-anthropic-key", At: at(1, 0), CostUSD: math.NaN(), Known: true},
			{Route: "example-local", At: at(1, 0), CostUSD: math.Inf(1), Known: true},
		}, map[string]float64{}, 0, []string{"example-anthropic-key", "example-gateway", "example-local"}},
		{"a sum too large to read is unknown, not counted", []SpendRecord{
			{Route: "example-gateway", At: at(1, 0), CostUSD: math.MaxFloat64, Known: true},
			{Route: "example-gateway", At: at(2, 0), CostUSD: math.MaxFloat64, Known: true},
		}, map[string]float64{"example-gateway": math.MaxFloat64}, math.MaxFloat64, []string{"example-gateway"}},
		{"a person clears the unknown turn the clearing names", []SpendRecord{
			{ID: "t2", Route: "example-gateway", At: at(2, 0)},
			{Route: "example-gateway", At: at(3, 0), Clears: "t2"},
		}, map[string]float64{}, 0, nil},
		{"a clearing never answers a later unknown turn", []SpendRecord{
			{ID: "t2", Route: "example-gateway", At: at(2, 0)},
			{Route: "example-gateway", At: at(3, 0), Clears: "t2"},
			{ID: "t4", Route: "example-gateway", At: at(4, 0)},
			{Route: "example-gateway", At: at(5, 0), Clears: "t2"},
		}, map[string]float64{}, 0, []string{"example-gateway"}},
		{"a clearing recorded before the turn it names still answers only that turn", []SpendRecord{
			{Route: "example-gateway", At: at(1, 0), Clears: "t2"},
			{ID: "t2", Route: "example-gateway", At: at(2, 0)},
		}, map[string]float64{}, 0, nil},
		{"a clearing that names another turn leaves this one unknown", []SpendRecord{
			{Route: "example-gateway", At: at(2, 0)},
			{Route: "example-gateway", At: at(3, 0), Clears: "t9"},
		}, map[string]float64{}, 0, []string{"example-gateway"}},
		{"an unknown turn of an earlier day is still unknown", []SpendRecord{
			{ID: "t1", Route: "example-gateway", At: at(0, 0).Add(-2 * time.Minute)},
			{ID: "t2", Route: "example-anthropic-key", At: at(0, 0).AddDate(0, 0, -40), CostUSD: -1, Known: true},
		}, map[string]float64{}, 0, []string{"example-gateway", "example-anthropic-key"}},
		{"an earlier day's unknown turn, cleared", []SpendRecord{
			{ID: "t1", Route: "example-gateway", At: at(0, 0).Add(-2 * time.Minute)},
			{Route: "example-gateway", At: at(1, 0), Clears: "t1"},
		}, map[string]float64{}, 0, nil},
		{"a clearing on one route leaves another unknown", []SpendRecord{
			{ID: "t2", Route: "example-gateway", At: at(2, 0)},
			{ID: "t2", Route: "example-anthropic-key", At: at(2, 0)},
			{Route: "example-gateway", At: at(3, 0), Clears: "t2"},
		}, map[string]float64{}, 0, []string{"example-anthropic-key"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := SumSpend(tc.records, spendNow)
			if d.Day != "2026-12-14" || d.Loop != tc.loop || len(d.Routes) != len(tc.routes) || len(d.Unknown) != len(tc.unknown) {
				t.Fatalf("%+v", d)
			}
			for r, v := range tc.routes {
				if d.Routes[r] != v {
					t.Fatalf("%s: %v", r, d.Routes[r])
				}
			}
			for _, r := range tc.unknown {
				if !d.Unknown[r] {
					t.Fatalf("%s not unknown: %+v", r, d)
				}
			}
		})
	}
}

func TestGateMeteredTurn(t *testing.T) {
	day := func(gw, key float64, unknown ...string) SpendDay {
		d := SpendDay{Day: "2026-12-14", Routes: map[string]float64{"example-gateway": gw, "example-anthropic-key": key}, Loop: gw + key, Unknown: map[string]bool{}}
		for _, u := range unknown {
			d.Unknown[u] = true
		}
		return d
	}
	for _, tc := range []struct {
		name      string
		route     string
		day       SpendDay
		hold      bool
		reason    []string
		remaining float64
	}{
		{"room on both ceilings", "example-gateway", day(1, 2), false, nil, 3},
		{"the route ceiling is the smaller remainder", "example-anthropic-key", day(1, 7), false, nil, 1},
		{"the loop ceiling is the smaller remainder", "example-anthropic-key", day(3, 6), false, nil, 1},
		{"remaining is rounded down to a cent", "example-gateway", day(1.004, 0), false, nil, 2.99},
		{"less than a cent left on the route holds", "example-gateway", day(3.9999, 0), true, []string{SpendCeiling + ":", "$4.00 of its $4.00", "leaving less than $0.01"}, 0},
		{"less than a cent left on the loop holds", "example-gateway", day(0, 9.995), true, []string{SpendCeiling + ":", "$10.00 of its $10.00", "leaving less than $0.01"}, 0},
		{"a clock behind the latest record holds", "example-gateway", func() SpendDay { d := day(0, 0); d.ClockBehind = true; return d }(), true, []string{SpendClockBehind + ":", "example-gateway"}, 0},
		{"route at its ceiling", "example-gateway", day(4, 0), true, []string{SpendCeiling + ":", "example-gateway", "$4.00 of its $4.00 daily ceiling (UTC 2026-12-14)", "estimated"}, 0},
		{"route over its ceiling", "example-gateway", day(4.5, 0), true, []string{SpendCeiling + ":", "$4.50"}, 0},
		{"loop at its ceiling", "example-gateway", day(2, 8), true, []string{SpendCeiling + ":", "$10.00 of its $10.00", "example-gateway"}, 0},
		{"unknown spend on the route holds", "example-gateway", day(0, 0, "example-gateway"), true, []string{SpendUnknown + ":", "example-gateway"}, 0},
		{"unknown spend on another route of the loop holds", "example-gateway", day(0, 0, "example-anthropic-key"), true, []string{SpendUnknown + ":", "a turn on metered route example-anthropic-key has no spend reading", "no turn starts on metered route example-gateway"}, 0},
		{"a route the loop does not allow", "never-seen-gateway", day(0, 0), true, []string{MeteredNotAllowed + ":"}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := GateMeteredTurn(policy(), tc.route, tc.day)
			if g.Hold != tc.hold || math.Abs(g.RemainingUSD-tc.remaining) > 1e-9 {
				t.Fatalf("%+v", g)
			}
			for _, w := range tc.reason {
				if !strings.Contains(g.Reason, w) {
					t.Fatalf("%q lacks %q", g.Reason, w)
				}
			}
			if strings.Contains(g.Reason, "Inf") || strings.Contains(g.Reason, "NaN") {
				t.Fatalf("unreadable amount: %q", g.Reason)
			}
		})
	}
}

func TestTheDailySumCannotBeDodgedByTheClock(t *testing.T) {
	p := MeteredPolicy{LoopDailyCeilingUSD: 10, Routes: map[string]float64{"example-gateway": 5}}
	records := []SpendRecord{
		{ID: "t1", Route: "example-gateway", At: time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC), CostUSD: 4.9, Known: true},
		{ID: "t2", Route: "example-gateway", At: time.Date(2026, 12, 14, 13, 0, 0, 0, time.UTC), CostUSD: 4.9, Known: true},
	}
	for _, tc := range []struct {
		name   string
		now    time.Time
		day    string
		behind bool
		code   string
	}{
		{"after the latest record", time.Date(2026, 12, 14, 14, 0, 0, 0, time.UTC), "2026-12-14", false, SpendCeiling},
		{"between the records", time.Date(2026, 12, 14, 12, 30, 0, 0, time.UTC), "2026-12-14", true, SpendClockBehind},
		{"the day before", time.Date(2026, 12, 13, 23, 0, 0, 0, time.UTC), "2026-12-14", true, SpendClockBehind},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := SumSpend(records, tc.now)
			if d.Day != tc.day || d.ClockBehind != tc.behind || math.Abs(d.Routes["example-gateway"]-9.8) > 1e-9 {
				t.Fatalf("%+v", d)
			}
			g := GateMeteredTurn(p, "example-gateway", d)
			if !g.Hold || !strings.HasPrefix(g.Reason, tc.code+":") || g.RemainingUSD != 0 {
				t.Fatalf("%+v", g)
			}
		})
	}
	next := SumSpend(records, time.Date(2026, 12, 15, 0, 0, 1, 0, time.UTC))
	if next.Day != "2026-12-15" || next.ClockBehind || next.Loop != 0 {
		t.Fatalf("a new UTC day after the latest record starts fresh: %+v", next)
	}
}

func TestSumSpendIsOrderIndependent(t *testing.T) {
	at := time.Date(2026, 12, 14, 2, 0, 0, 0, time.UTC)
	records := []SpendRecord{
		{ID: "a", Route: "example-gateway", At: at},
		{Route: "example-gateway", At: at, Clears: "a"},
		{ID: "b", Route: "example-gateway", At: at},
		{Route: "example-anthropic-key", At: at, CostUSD: 0.1, Known: true},
		{Route: "example-local", At: at, CostUSD: 0.2, Known: true},
		{Route: "example-second-key", At: at, CostUSD: 0.3, Known: true},
	}
	want := SumSpend(records, spendNow)
	if !want.Unknown["example-gateway"] || want.Unknown["example-anthropic-key"] {
		t.Fatalf("%+v", want)
	}
	perm := []int{0, 1, 2, 3, 4, 5}
	var walk func(int)
	walk = func(k int) {
		if k == len(perm) {
			shuffled := make([]SpendRecord, len(perm))
			for i, j := range perm {
				shuffled[i] = records[j]
			}
			got := SumSpend(shuffled, spendNow)
			if got.Loop != want.Loop || len(got.Routes) != 3 || len(got.Unknown) != len(want.Unknown) || !got.Unknown["example-gateway"] {
				t.Fatalf("order %v: %+v, want %+v", perm, got, want)
			}
			return
		}
		for i := k; i < len(perm); i++ {
			perm[k], perm[i] = perm[i], perm[k]
			walk(k + 1)
			perm[k], perm[i] = perm[i], perm[k]
		}
	}
	walk(0)
}

func TestGateMoveOnlyGatesMeteredDestinations(t *testing.T) {
	full := SpendDay{Day: "2026-12-14", Routes: map[string]float64{"example-gateway": 4}, Loop: 4}
	unknown := SpendDay{Day: "2026-12-14", Unknown: map[string]bool{"example-anthropic-key": true}}
	for _, tc := range []struct {
		name    string
		route   string
		metered bool
		hold    bool
		code    string
	}{
		{"a subscription destination is never gated", "example-subscription", false, false, ""},
		{"a metered destination the loop does not allow", "never-seen-gateway", true, true, MeteredNotAllowed},
		{"a metered destination at its ceiling", "example-gateway", true, true, SpendCeiling},
		{"a metered destination with unknown spend", "example-anthropic-key", true, true, SpendUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			day := full
			if tc.code == SpendUnknown {
				day = unknown
			}
			g := GateMove(policy(), tc.route, tc.metered, day)
			if g.Hold != tc.hold || !strings.HasPrefix(g.Reason, tc.code) {
				t.Fatalf("%+v", g)
			}
		})
	}
	if g := GateMove(policy(), "example-gateway", true, SpendDay{Day: "2026-12-14", Routes: map[string]float64{}, Unknown: map[string]bool{}}); g.Hold || g.RemainingUSD != 4 {
		t.Fatalf("room: %+v", g)
	}
}

func TestTheSpendGateCoversEveryPathThatSendsOrMoves(t *testing.T) {
	hold := &SpendGate{Hold: true, Reason: SpendCeiling + ": example"}
	room := &SpendGate{RemainingUSD: 1}
	idle := func(i *Input) {}
	observedWake := func(i *Input) { i.ObservedOnly, i.ObservedWake = true, true }
	reply := func(i *Input) { i.RepliesPending = 1 }
	lanes := func(i *Input) { i.Obs.ActiveChildren, i.AssignmentReady = 1, 1 }
	nudge := func(i *Input) {
		i.Obs.State, i.SinceWake, i.UnchangedFor, i.StallAfter = Active, 2*time.Hour, 2*time.Hour, 30*time.Minute
		i.ProgressTracked, i.MaxNudges = true, 3
	}
	reprompt := func(i *Input) { i.Obs.State, i.Obs.ErrorClass = Error, ErrOverloaded }
	handoff := func(i *Input) {
		i.Obs.State, i.Obs.ErrorClass = Error, ErrRateLimit
		i.Failover = Failover{Eligible: true, Available: true}
	}
	quotaSwitch := func(i *Input) {
		i.Failover = Failover{Available: true}
		i.QuotaSwitch = QuotaSwitch{Threshold: 0.85, ReadingAvailable: true, HighestUsed: 0.9, ReadingAge: 10 * time.Minute, MaxAge: 6 * time.Hour, Window: "seven_day"}
	}
	switchBack := func(i *Input) { i.SwitchBackReady = true }
	stop := func(i *Input) { i.Obs.State, i.Control.Stop = Active, true }
	pause := func(i *Input) { i.Control.Paused = true }
	for _, tc := range []struct {
		name    string
		mut     func(*Input)
		ungated Action
		turn    *SpendGate
		move    *SpendGate
		want    Action
		reason  string
	}{
		{"idle wake", idle, Wake, hold, nil, AwaitUser, hold.Reason},
		{"idle wake with room", idle, Wake, room, nil, Wake, ""},
		{"observed wake", observedWake, Wake, hold, nil, AwaitUser, hold.Reason},
		{"reply wake", reply, Wake, hold, nil, AwaitUser, hold.Reason},
		{"assignment wake", lanes, Wake, hold, nil, AwaitUser, hold.Reason},
		{"nudge", nudge, Nudge, hold, nil, AwaitUser, hold.Reason},
		{"re-prompt", reprompt, Reprompt, hold, nil, AwaitUser, hold.Reason},
		{"handoff onto a held metered route", handoff, Handoff, nil, hold, AwaitUser, hold.Reason + MoveHeldSuffix},
		{"handoff onto a metered route with room", handoff, Handoff, nil, room, Handoff, ""},
		{"handoff away from a held route is not a turn on it", handoff, Handoff, hold, nil, Handoff, ""},
		{"quota switch onto a held metered route", quotaSwitch, Handoff, nil, hold, AwaitUser, hold.Reason + MoveHeldSuffix},
		{"switch back onto a held metered route", switchBack, SwitchBack, nil, hold, None, hold.Reason + SwitchBackHeldSuffix},
		{"switch back away from a held route is not a turn on it", switchBack, SwitchBack, hold, nil, SwitchBack, ""},
		{"stop wins", stop, Stop, hold, hold, Stop, ""},
		{"pause wins", pause, None, hold, hold, None, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := base()
			tc.mut(&in)
			if d := Decide(in); d.Action != tc.ungated {
				t.Fatalf("setup: ungated %+v, want %s", d, tc.ungated)
			}
			in.MeteredTurn, in.MeteredMove = tc.turn, tc.move
			d := Decide(in)
			if d.Action != tc.want || (tc.reason != "" && d.Reason != tc.reason) {
				t.Fatalf("%+v", d)
			}
		})
	}
}

func TestSpendClassHoldsAndNeverMoves(t *testing.T) {
	in := base()
	in.Obs.State, in.Obs.ErrorClass = Error, ErrSpend
	in.Failover = Failover{Eligible: true, Available: true}
	d := Decide(in)
	if d.Action != AwaitUser || d.Reason != SpendClassReason {
		t.Fatalf("%+v", d)
	}
	in.NetworkDown = true
	if d := Decide(in); d.Action != None || d.Reason != NetworkDownReason {
		t.Fatalf("network down: %+v", d)
	}
}

func TestDeclinedAndUnknownNeverMoveEvenToAnAllowedAPIRoute(t *testing.T) {
	for _, class := range []ErrorClass{ErrRefused, ErrRestricted, ErrUnknown, ErrSpend} {
		t.Run(string(class), func(t *testing.T) {
			in := base()
			in.Obs.State, in.Obs.ErrorClass = Error, class
			in.Failover = Failover{Eligible: true, Available: true}
			in.MeteredTurn = &SpendGate{RemainingUSD: 5}
			if d := Decide(in); d.Action == Handoff || d.Action == SwitchBack || d.QuotaSwitch || d.ReserveSwitch {
				t.Fatalf("%s moved work: %+v", class, d)
			}
		})
	}
}

func TestSpendClass(t *testing.T) {
	for _, tc := range []struct {
		name   string
		class  ErrorClass
		status int
		api    bool
		want   ErrorClass
	}{
		{"402 on a metered or local route", ErrUnknown, 402, true, ErrSpend},
		{"402 on a subscription route stays as read", ErrUnknown, 402, false, ErrUnknown},
		{"429 stays a rate limit", ErrRateLimit, 429, true, ErrRateLimit},
		{"400 stays unknown", ErrUnknown, 400, true, ErrUnknown},
		{"a restriction is never spend", ErrRestricted, 402, true, ErrRestricted},
		{"a refusal is never spend", ErrRefused, 402, true, ErrRefused},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := SpendClass(tc.class, tc.status, tc.api); got != tc.want {
				t.Fatalf("%s", got)
			}
		})
	}
}

func TestAPersonsResumeAfterOutOfMoneyTriesAgainOnlyForSpend(t *testing.T) {
	for _, class := range []ErrorClass{ErrRefused, ErrRestricted, ErrUnknown} {
		in := base()
		in.Obs.State, in.Obs.ErrorClass = Error, class
		want := Decide(in)
		in.SpendAcknowledged = true
		if d := Decide(in); d != want {
			t.Fatalf("%s: %+v, want %+v", class, d, want)
		}
	}
	in := base()
	in.Obs.State, in.Obs.ErrorClass, in.SpendAcknowledged = Error, ErrSpend, true
	if d := Decide(in); d.Action != Reprompt || d.Reason != SpendAcknowledgedReason {
		t.Fatalf("%+v", d)
	}
	in = base()
	in.Obs.State, in.Obs.ErrorClass, in.SpendAcknowledged = Error, ErrSpend, true
	in.MeteredTurn = &SpendGate{Hold: true, Reason: "example hold"}
	if d := Decide(in); d.Action == Reprompt {
		t.Fatalf("sent past the ceiling: %+v", d)
	}
}
