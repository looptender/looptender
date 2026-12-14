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
		{"a record after now is not counted", []SpendRecord{
			{Route: "example-gateway", At: at(13, 0), CostUSD: 9, Known: true},
		}, map[string]float64{}, 0, nil},
		{"a turn with no reading leaves the route unknown", []SpendRecord{
			{Route: "example-gateway", At: at(1, 0), CostUSD: 1, Known: true},
			{Route: "example-gateway", At: at(2, 0)},
		}, map[string]float64{"example-gateway": 1}, 1, []string{"example-gateway"}},
		{"a negative or NaN reading is no reading", []SpendRecord{
			{Route: "example-gateway", At: at(1, 0), CostUSD: -1, Known: true},
			{Route: "example-anthropic-key", At: at(1, 0), CostUSD: math.NaN(), Known: true},
		}, map[string]float64{}, 0, []string{"example-anthropic-key", "example-gateway"}},
		{"a person clears unknown spend", []SpendRecord{
			{Route: "example-gateway", At: at(2, 0)},
			{Route: "example-gateway", At: at(3, 0), PersonCleared: true},
		}, map[string]float64{}, 0, nil},
		{"a later turn with no reading is unknown again", []SpendRecord{
			{Route: "example-gateway", At: at(4, 0)},
			{Route: "example-gateway", At: at(2, 0)},
			{Route: "example-gateway", At: at(3, 0), PersonCleared: true},
		}, map[string]float64{}, 0, []string{"example-gateway"}},
		{"a clearing on one route leaves another unknown", []SpendRecord{
			{Route: "example-gateway", At: at(2, 0)},
			{Route: "example-anthropic-key", At: at(2, 0)},
			{Route: "example-gateway", At: at(3, 0), PersonCleared: true},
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
		{"the loop ceiling is the smaller remainder", "example-anthropic-key", day(1, 7), false, nil, 1},
		{"route at its ceiling", "example-gateway", day(4, 0), true, []string{SpendCeiling + ":", "example-gateway", "$4.00 of its $4.00", "UTC 2026-12-14", "estimated"}, 0},
		{"route over its ceiling", "example-gateway", day(4.5, 0), true, []string{SpendCeiling + ":", "$4.50"}, 0},
		{"loop at its ceiling", "example-gateway", day(2, 8), true, []string{SpendCeiling + ":", "$10.00 of its $10.00", "example-gateway"}, 0},
		{"unknown spend on the route holds", "example-gateway", day(0, 0, "example-gateway"), true, []string{SpendUnknown + ":", "example-gateway"}, 0},
		{"unknown spend on another route does not", "example-gateway", day(0, 0, "example-anthropic-key"), false, nil, 4},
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
		})
	}
}

func TestSpendHoldWithholdsEveryTurnOnTheRoute(t *testing.T) {
	hold := &SpendGate{Hold: true, Reason: SpendCeiling + ": example"}
	room := &SpendGate{RemainingUSD: 1}
	idle := base()
	active := base()
	active.Obs.State, active.SinceWake, active.UnchangedFor, active.StallAfter = Active, 2*time.Hour, 2*time.Hour, 30*time.Minute
	active.ProgressTracked, active.MaxNudges = true, 3
	errored := base()
	errored.Obs.State, errored.Obs.ErrorClass = Error, ErrOverloaded
	stopping := base()
	stopping.Obs.State, stopping.Control.Stop = Active, true
	paused := base()
	paused.Control.Paused = true
	back := base()
	back.SwitchBackReady = true
	for _, tc := range []struct {
		name string
		in   Input
		gate *SpendGate
		want Action
	}{
		{"idle wake held", idle, hold, AwaitUser},
		{"idle wake with room", idle, room, Wake},
		{"no metered target", idle, nil, Wake},
		{"re-prompt held", errored, hold, AwaitUser},
		{"stop wins", stopping, hold, Stop},
		{"pause wins", paused, hold, None},
		{"switch back away from the route is not a turn on it", back, hold, SwitchBack},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := tc.in
			in.MeteredTurn = tc.gate
			d := Decide(in)
			if d.Action != tc.want {
				t.Fatalf("%+v", d)
			}
			if d.Action == AwaitUser && d.Reason != hold.Reason {
				t.Fatalf("reason %q", d.Reason)
			}
		})
	}
	ungated := active
	if d := Decide(ungated); d.Action != Nudge {
		t.Fatalf("setup: an active stalled turn is not nudged: %+v", d)
	}
	ungated.MeteredTurn = hold
	if d := Decide(ungated); d.Action != AwaitUser {
		t.Fatalf("nudge not held: %+v", d)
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
