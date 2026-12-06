package timing

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/allowance"
	"github.com/looptender/looptender/internal/config"
)

// recorded is what U1 records from a fixture: its history with its latest
// reading added the way every reading is.
func recorded(in Input) *allowance.History {
	if in.Usage == nil {
		return in.History
	}
	return allowance.Add(in.History, in.Usage)
}

// On the same records, the preview decides as U4 does: for every row of the
// decision table, the reading and history the preview rebuilds from what is
// recorded give Decide's action, step, rule and reason.
func TestPreviewMatchesDecideOnU4Records(t *testing.T) {
	rows := decideRows()
	for _, c := range rows {
		want := Decide(c.in)
		in := c.in
		in.Usage, in.History = recordsAt(recorded(c.in), c.in.Now)
		if (in.Usage == nil) != (c.in.Usage == nil) {
			t.Errorf("%s: rebuilt reading %+v from %+v", c.name, in.Usage, c.in.Usage)
		}
		got := Decide(in)
		if got.Action != want.Action || got.To != want.To || got.Rule != want.Rule || got.Reason != want.Reason {
			t.Errorf("%s: preview records give %s %q by %s/%s, U4 gives %s %q by %s/%s", c.name, got.Action, got.To, got.Rule, got.Reason, want.Action, want.To, want.Rule, want.Reason)
		}
	}
	if len(rows) < 40 {
		t.Fatalf("only %d U4 rows shared", len(rows))
	}
}

// A replay of U4's fixtures moves where Decide does, by the same rule and
// reason, at the first check after the reading that shows it (a reading is
// stamped during the check that takes it), and returns at the reset.
func TestPreviewReplaysU4Fixtures(t *testing.T) {
	type move struct {
		at           time.Time
		action, to   string
		rule, reason string
		until        *time.Time
	}
	at := func(n float64) *time.Time { x := h(n); return &x }
	check := 5.0 / 60 // the replay's check interval, in hours
	nearHistory := recorded(with(nearWeek))
	risingHistory := recorded(with(risingWeek))
	// five_hour's readings start after seven_day's: its earlier windows reset.
	gapHistory := allowance.Add(allowance.Add(nil, reading(3, win{"seven_day", 0.60, 2})), reading(0.5, win{"seven_day", 0.62, 2}, win{"five_hour", 0.10, 4}))
	// Stepped up 11.5 h before a reset, with near_reset 12h; the readings
	// since then project it running out, so back early; and still 26% unused
	// near the reset, but no second step up for the same window instance.
	early := cfg()
	early.NearReset, early.MinOnStep = dur(12), dur(0.05)
	var earlyHistory *allowance.History
	for _, r := range [][2]float64{{0, 0.30}, {8.5, 0.40}, {9, 0.30}, {12, 0.50}, {15.5, 0.74}} {
		u := reading(-r[0], win{"seven_day", r[1], 20})
		earlyHistory = allowance.Add(earlyHistory, u)
	}

	for _, c := range []struct {
		name       string
		timing     config.Timing
		hist       *allowance.History
		since, now float64
		moves      []move
		gaps       []PreviewGap
		unknown    []string
		cantTell   string
		end        string
	}{
		{"projected to run out: down at the next check", cfg(), risingHistory, -30, 1,
			[]move{{h(check), Down, "example-small", RuleStepDown, ProjectedOverDownAt, nil}},
			[]PreviewGap{{Reason: GapBeforeFirst, Until: h(-24)}}, nil, "", "example-small"},
		{"stepped down, back at the reset", cfg(), risingHistory, -24, 73,
			[]move{{h(check), Down, "example-small", RuleStepDown, ProjectedOverDownAt, at(72)}, {h(72), Back, First, RuleReturnAtReset, ResetPassed, nil}},
			nil, nil, "", First},
		{"near the reset with 40% unused: up at the next check, back at the reset", cfg(), nearHistory, -1, 3,
			[]move{{h(-1.0/3 + check), Up, "example-large", RuleStepUp, NearResetUnused, at(2)}, {h(2), Back, First, RuleReturnAtReset, ResetPassed, nil}},
			[]PreviewGap{{Reason: GapBeforeFirst, Until: h(-1.0 / 3)}}, nil, "", First},
		{"still on the step at the end", cfg(), nearHistory, -1.0 / 3, 1,
			[]move{{h(-1.0/3 + check), Up, "example-large", RuleStepUp, NearResetUnused, nil}}, nil, nil, "", "example-large"},
		{"a reading at the end is not acted on yet", cfg(), nearHistory, -1.0 / 3, -1.0 / 3, nil, nil, nil, "", First},
		{"a named window not kept for the move", cfg(), gapHistory, -5, 0,
			[]move{{h(-3 + check), Up, "example-large", RuleStepUp, NearResetUnused, nil}},
			[]PreviewGap{{Reason: GapBeforeFirst, Until: h(-3)}, {Window: "five_hour", Reason: GapNotKept, Until: h(-0.5)}}, []string{"five_hour"}, "", "example-large"},
		{"up, back early, no second step up for the same reset", early, earlyHistory, 0, 17,
			[]move{{h(8.5 + check), Up, "example-large", RuleStepUp, NearResetUnused, at(15.5 + check)}, {h(15.5 + check), Back, First, RuleStepBackEarly, RunsOutSinceStepUp, nil}},
			nil, nil, "", First},
		{"no reading kept", cfg(), nil, -10, 0, nil, nil, nil, PreviewNoReading, First},
		{"only an unnamed window", cfg(), allowance.Add(nil, reading(0.1, win{"example_window", 0.5, 30})), -10, 0, nil, nil, nil, PreviewNoReading, First},
	} {
		p := Preview(PreviewInput{Timing: c.timing, ProbeTTL: 6 * time.Hour, History: c.hist, Since: h(c.since), Now: h(c.now), Every: 5 * time.Minute})
		if p.CantTell != c.cantTell || p.End != c.end || len(p.Moves) != len(c.moves) || !reflect.DeepEqual(p.Gaps, c.gaps) {
			t.Errorf("%s: can't tell %q, end %s, moves %+v, gaps %+v", c.name, p.CantTell, p.End, p.Moves, p.Gaps)
			continue
		}
		for i, w := range c.moves {
			m := p.Moves[i]
			d := m.Decision
			if !m.At.Equal(w.at) || d.Action != w.action || d.To != w.to || d.Rule != w.rule || d.Reason != w.reason ||
				(m.Until == nil) != (w.until == nil) || m.Until != nil && !m.Until.Equal(*w.until) {
				t.Errorf("%s: move %d: %s %s %q by %s/%s until %v", c.name, i, m.At, d.Action, d.To, d.Rule, d.Reason, m.Until)
			}
		}
		if c.unknown != nil && !reflect.DeepEqual(p.Moves[0].Unknown, c.unknown) {
			t.Errorf("%s: unknown %v", c.name, p.Moves[0].Unknown)
		}
	}

	// The moves match U4's own rows for these fixtures.
	for _, r := range decideRows() {
		var p PreviewResult
		switch r.name {
		case "projected to run out":
			p = Preview(PreviewInput{Timing: cfg(), ProbeTTL: 6 * time.Hour, History: risingHistory, Since: h(-30), Now: h(1)})
		case "near the reset with 40% unused":
			p = Preview(PreviewInput{Timing: cfg(), ProbeTTL: 6 * time.Hour, History: nearHistory, Since: h(-1), Now: h(1)})
		default:
			continue
		}
		if d := p.Moves[0].Decision; d.Action != r.action || d.To != r.to || d.Rule != r.rule || d.Reason != r.reason {
			t.Errorf("%s: %+v", r.name, d)
		}
	}
}

// Readings dropped from a full window leave every move until its newest
// reading marked: a check then had more readings to project from.
func TestPreviewMarksMovesWhileOldestDropped(t *testing.T) {
	var hist *allowance.History
	for i := 0; i <= allowance.MaxSamples; i++ {
		hist = allowance.Add(hist, reading(float64(30-i), win{"seven_day", 0.30 + float64(i)*0.001, -2}))
	}
	p := Preview(PreviewInput{Timing: cfg(), ProbeTTL: 6 * time.Hour, History: hist, Since: h(-40), Now: h(-1)})
	if len(p.Gaps) != 2 || p.Gaps[1].Reason != GapOldestDropped || p.Gaps[1].Newest == nil || !p.Gaps[1].Newest.Equal(h(-6)) {
		t.Fatalf("gaps %+v", p.Gaps)
	}
	// Up at the check after the reading 8 h ago, before the newest; back at
	// the reset, after it.
	if len(p.Moves) != 2 || !reflect.DeepEqual(p.Moves[0].Unknown, []string{"seven_day"}) || p.Moves[1].Unknown != nil {
		t.Fatalf("moves %+v", p.Moves)
	}
}

// A full window whose kept readings start after the period does is both not
// kept before its first reading and marked until its newest.
func TestPreviewFullWindowStartingLater(t *testing.T) {
	hist := allowance.Add(allowance.Add(nil, reading(40, win{"seven_day", 0.10, 100})), reading(35, win{"seven_day", 0.11, 100}))
	for i := 0; i <= allowance.MaxSamples; i++ {
		hist = allowance.Add(hist, reading(float64(30-i), win{"five_hour", 0.10 + float64(i)*0.001, 4}))
	}
	p := Preview(PreviewInput{Timing: cfg(), ProbeTTL: 6 * time.Hour, History: hist, Since: h(-40), Now: h(1)})
	newest := h(-6)
	want := []PreviewGap{{Window: "five_hour", Reason: GapNotKept, Until: h(-29)}, {Window: "five_hour", Reason: GapOldestDropped, Until: h(-29), Newest: &newest}}
	if !reflect.DeepEqual(p.Gaps, want) {
		t.Fatalf("gaps %+v", p.Gaps)
	}
	if u := p.unknownAt(h(-10)); !reflect.DeepEqual(u, []string{"five_hour"}) {
		t.Fatalf("unknown at a kept reading before the newest: %v", u)
	}
}

// A check interval under a minute is replayed every minute.
func TestPreviewEveryHasAFloor(t *testing.T) {
	p := Preview(PreviewInput{Timing: cfg(), ProbeTTL: 6 * time.Hour, History: recorded(with(nearWeek)), Since: h(-1), Now: h(1), Every: time.Second})
	if len(p.Moves) != 1 || !p.Moves[0].At.Equal(h(-1.0/3).Add(MinPreviewEvery)) {
		t.Fatalf("moves %+v", p.Moves)
	}
}

// Settings the preview cannot replay say why, before any reading is read.
func TestPreviewCantTellSettings(t *testing.T) {
	hist := recorded(with(nearWeek))
	for _, c := range []struct {
		name string
		edit func(*PreviewInput)
		want string
	}{
		{"no steps", func(in *PreviewInput) { in.Timing.Steps = nil }, PreviewNoSteps},
		{"ceiling not a step", func(in *PreviewInput) { in.Timing.Ceiling = "example-other" }, PreviewCeilingNotAStep},
		{"no windows named", func(in *PreviewInput) { in.Timing.Windows = nil }, PreviewNoWindows},
	} {
		in := PreviewInput{Timing: cfg(), ProbeTTL: 6 * time.Hour, History: hist, Since: h(-10), Now: now}
		c.edit(&in)
		p := Preview(in)
		if p.CantTell != c.want || len(p.Moves) != 0 {
			t.Errorf("%s: %+v", c.name, p)
		}
		if l := p.Lines(nil, nil); len(l) != 1 || !strings.HasPrefix(l[0], "timing preview: can't tell: ") {
			t.Errorf("%s: %q", c.name, l)
		}
	}
}

// The preview in words, word for word.
func TestPreviewLines(t *testing.T) {
	when := func(x time.Time) string { return fmt.Sprintf("%+gh", x.Sub(now).Hours()) }
	span := func(d time.Duration) string { return fmt.Sprintf("%dm", int(d.Round(time.Minute).Minutes())) }
	gapHistory := allowance.Add(allowance.Add(nil, reading(3, win{"seven_day", 0.60, 2})), reading(0.5, win{"seven_day", 0.62, 2}, win{"five_hour", 0.10, 4}))
	for _, c := range []struct {
		hist      *allowance.History
		since, to float64
		want      []string
	}{
		{recorded(with(nearWeek)), -1, 3, []string{
			"timing preview, from the recorded readings only, as if timing had been on from -0.3333333333333333h to +3h on the first route:",
			"  can't tell before -0.3333333333333333h: no earlier reading is kept; a window's readings are dropped when it resets, so only each window's current instance can be replayed",
			"  -0.25h: step up to example-large: the seven_day allowance resets in 135m with 40% unused (reading 5m old); for 135m",
			"  +2h: return to primary: the seven_day window the step was for has reset",
		}},
		{gapHistory, -5, 0, []string{
			"timing preview, from the recorded readings only, as if timing had been on from -3h to +0h on the first route:",
			"  can't tell before -3h: no earlier reading is kept; a window's readings are dropped when it resets, so only each window's current instance can be replayed",
			"  can't tell for five_hour before -0.5h: no earlier reading of it is kept",
			"  -2.9166666666666665h: step up to example-large: the seven_day allowance resets in 295m with 40% unused (reading 5m old); still on it now (can't tell whether five_hour would have changed this: not all its readings from then are kept)",
		}},
		{recorded(with(func(in *Input) {
			in.Usage = reading(0, win{"seven_day", 0.40, 72})
			in.History = history("seven_day", 72, [2]float64{-24, 0.36}, [2]float64{-12, 0.38}, [2]float64{0, 0.40})
		})), -24, 1, []string{
			"timing preview, from the recorded readings only, as if timing had been on from -24h to +1h on the first route:",
			"  it would not have moved; now: stay: seven_day is projected at 52% at reset (3 readings over 1440m)",
		}},
	} {
		p := Preview(PreviewInput{Timing: cfg(), ProbeTTL: 6 * time.Hour, History: c.hist, Since: h(c.since), Now: h(c.to)})
		if got := p.Lines(when, span); !reflect.DeepEqual(got, c.want) {
			t.Errorf("got  %q\nwant %q", got, c.want)
		}
	}
}

// The preview reads only its input: the history it was given is unchanged.
func TestPreviewLeavesItsInputAlone(t *testing.T) {
	hist := recorded(with(risingWeek))
	before := fmt.Sprintf("%+v", *hist)
	Preview(PreviewInput{Timing: cfg(), ProbeTTL: 6 * time.Hour, History: hist, Since: h(-30), Now: now})
	if after := fmt.Sprintf("%+v", *hist); after != before {
		t.Fatalf("history changed:\n%s\n%s", before, after)
	}
}
