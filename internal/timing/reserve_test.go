package timing

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

// U10: a reserve of each named window that timing leaves for the person. A
// step up only while more than the reserve would remain; a step back or down
// as soon as the projection reaches into it; neither on a stale or missing
// reading; and with no reserve (the default) every rule as before.
func TestDecideReserve(t *testing.T) {
	reserve := func(r float64, f func(*Input)) Input {
		return with(func(in *Input) { f(in); in.Timing.Reserve = r })
	}
	// Near the seven-day reset (2 h) at 60% used, read 6 min ago, rising 3%
	// an hour over 12 h: about 66% at the reset.
	nearRising := func(in *Input) {
		in.Usage = reading(0.1, win{"seven_day", 0.60, 2})
		in.History = history("seven_day", 2, [2]float64{-12.1, 0.24}, [2]float64{-6.1, 0.42}, [2]float64{-0.1, 0.60})
	}
	// Seven-day window resetting in 72 h at 40%, rising 1% every 6 h: about
	// 52% at the reset, far under down_at.
	slowWeek := func(in *Input) {
		in.Usage = reading(0, win{"seven_day", 0.40, 72})
		in.History = history("seven_day", 72, [2]float64{-24, 0.36}, [2]float64{-12, 0.38}, [2]float64{0, 0.40})
	}
	// Stepped up 6.5 h ago for the seven-day reset in 1 h; the readings since
	// rise from 50% to 60%: about 62% at the reset.
	steppedUp := func(in *Input) {
		in.Current = "example-large"
		in.LastMove = &Move{At: h(-6.5), From: First, To: "example-large", Action: Up, Window: "seven_day", ResetsAt: h(1)}
		in.Usage = reading(0.1, win{"seven_day", 0.60, 1})
		in.History = history("seven_day", 1, [2]float64{-6.5, 0.50}, [2]float64{-3, 0.55}, [2]float64{-0.1, 0.60})
	}
	for _, c := range []struct {
		name         string
		in           Input
		action, to   string
		rule, reason string
	}{
		// Step up only while more than the reserve would remain.
		{"reserve 15%, 40% unused: up", reserve(0.15, nearWeek), Up, "example-large", RuleStepUp, NearResetUnused},
		{"reserve 39%, 40% unused: up", reserve(0.39, nearWeek), Up, "example-large", RuleStepUp, NearResetUnused},
		{"reserve 40%, 40% unused: no more than the reserve", reserve(0.40, nearWeek), Stay, "", RuleStepUp, ReserveReached},
		{"reserve 50%, 40% unused", reserve(0.50, nearWeek), Stay, "", RuleStepUp, ReserveReached},
		{"projected 66% at reset, reserve 30%: up", reserve(0.30, nearRising), Up, "example-large", RuleStepUp, NearResetUnused},
		{"projected 66% at reset, reserve 35%: into the reserve", reserve(0.35, nearRising), Stay, "", RuleStepUp, ReserveReached},
		{"another named window in the reserve", reserve(0.15, func(in *Input) {
			in.Usage = reading(0.1, win{"seven_day", 0.60, 2}, win{"five_hour", 0.86, 4})
		}), Stay, "", RuleStepUp, OtherWindowHigh},

		// Step down as soon as the projection reaches into the reserve.
		{"projected 52%, reserve 50%: step down", reserve(0.50, slowWeek), Down, "example-small", RuleStepDown, ProjectedIntoReserve},
		{"projected 52%, reserve 45%: stay", reserve(0.45, slowWeek), Stay, "", RuleNothingDue, ProjectedUnder},
		{"projected over down_at and into the reserve: down_at's reason", reserve(0.50, risingWeek), Down, "example-small", RuleStepDown, ProjectedOverDownAt},
		{"into the reserve at the cheapest step", reserve(0.50, func(in *Input) { slowWeek(in); in.Current = "example-small" }), Stay, "", RuleStepDown, AtFloor},

		// Step back as soon as the readings since a step up reach into it.
		{"stepped up, now into a 40% reserve: back", reserve(0.40, steppedUp), Back, First, RuleStepBackEarly, IntoReserveSinceStepUp},
		{"stepped up, into the reserve, too soon", reserve(0.40, func(in *Input) { steppedUp(in); in.Timing.MinOnStep = dur(8) }), Stay, "", RuleStepBackEarly, TooSoon},
		{"stepped up, clear of a 35% reserve: stays", reserve(0.35, steppedUp), Stay, "", RuleStepUp, AlreadySteppedUp},

		// Neither on a stale or missing reading.
		{"missing reading", reserve(0.50, func(*Input) {}), Stay, "", RuleNothingDue, NoReading},
		{"stale reading near the reset", reserve(0.15, func(in *Input) { in.Usage = reading(1.02, win{"seven_day", 0.60, 2}) }), Stay, "", RuleNothingDue, ReadingTooOld},
		{"stale newest reading, projected into the reserve", reserve(0.50, func(in *Input) {
			in.Usage = reading(7, win{"seven_day", 0.40, 72})
			in.History = history("seven_day", 72, [2]float64{-31, 0.36}, [2]float64{-19, 0.38}, [2]float64{-7, 0.40})
		}), Stay, "", RuleNothingDue, CannotProject},
		{"stale readings since a step up", reserve(0.40, func(in *Input) {
			steppedUp(in)
			in.Usage = reading(7, win{"seven_day", 0.60, 1})
			in.History = history("seven_day", 1, [2]float64{-6.5, 0.50}, [2]float64{-6.4, 0.55}, [2]float64{-7, 0.60})
		}), Stay, "", RuleNothingDue, ReadingTooOld},

		// No reserve, the default: exactly the rules without one.
		{"no reserve, projected 52%", reserve(0, slowWeek), Stay, "", RuleNothingDue, ProjectedUnder},
		{"no reserve, projected 66% near the reset", reserve(0, nearRising), Up, "example-large", RuleStepUp, NearResetUnused},
		{"no reserve, stepped up at 62%", reserve(0, steppedUp), Stay, "", RuleStepUp, AlreadySteppedUp},
		{"no reserve, another window at 86%", reserve(0, func(in *Input) {
			in.Usage = reading(0.1, win{"seven_day", 0.60, 2}, win{"five_hour", 0.86, 4})
		}), Up, "example-large", RuleStepUp, NearResetUnused},
	} {
		d := Decide(c.in)
		if d.Action != c.action || d.To != c.to || d.Rule != c.rule || d.Reason != c.reason {
			t.Errorf("%s: got %s %q by %s/%s, want %s %q by %s/%s", c.name, d.Action, d.To, d.Rule, d.Reason, c.action, c.to, c.rule, c.reason)
		}
		checkMoveReason(t, c.name, d)
		in := c.in
		in.MovedByFailover = true
		if f := Decide(in); f.Action != Stay || f.Rule != RuleGate {
			t.Errorf("%s, on a route the failover rules chose: %s %q by %s/%s", c.name, f.Action, f.To, f.Rule, f.Reason)
		}
	}
}

// checkMoveReason: every decision to move names one of MoveReasons, the list
// the incident record keeps (see TestTimingMoveReasonsAreKept there).
func checkMoveReason(t *testing.T, name string, d Decision) {
	t.Helper()
	if d.Action != Stay && !slices.Contains(MoveReasons, d.Reason) {
		t.Errorf("%s: a %s with reason %q, which is not in MoveReasons", name, d.Action, d.Reason)
	}
}

func TestReserveText(t *testing.T) {
	span := func(d time.Duration) string { return fmt.Sprintf("%dm", int(d.Round(time.Minute).Minutes())) }
	for _, c := range []struct {
		in   Input
		want string
	}{
		{with(func(in *Input) { nearWeek(in); in.Timing.Reserve = 0.40 }), "stay: the seven_day allowance resets in 120m with 40% unused, but stepping up would spend the 40% reserve"},
		{with(func(in *Input) {
			in.Timing.Reserve = 0.5
			in.Usage = reading(0, win{"seven_day", 0.40, 72})
			in.History = history("seven_day", 72, [2]float64{-24, 0.36}, [2]float64{-12, 0.38}, [2]float64{0, 0.40})
		}), "step down to example-small: seven_day is projected at 52% at reset (3 readings over 1440m), into the 50% reserve"},
		{with(func(in *Input) {
			in.Timing.Reserve = 0.4
			in.Current = "example-large"
			in.LastMove = &Move{At: h(-6.5), From: First, To: "example-large", Action: Up, Window: "seven_day", ResetsAt: h(1)}
			in.Usage = reading(0.1, win{"seven_day", 0.60, 1})
			in.History = history("seven_day", 1, [2]float64{-6.5, 0.50}, [2]float64{-3, 0.55}, [2]float64{-0.1, 0.60})
		}), "return to primary: the readings since stepping up show seven_day reaching into the 40% reserve before it resets"},
	} {
		if got := Decide(c.in).Text(span); got != c.want {
			t.Errorf("got  %q\nwant %q", got, c.want)
		}
	}
}
