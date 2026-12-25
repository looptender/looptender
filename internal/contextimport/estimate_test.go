package contextimport

import (
	"math"
	"strings"
	"testing"
	"time"
)

func TestEstimateCost(t *testing.T) {
	now := time.Date(2030, 1, 4, 12, 0, 0, 0, time.UTC)
	reading := func(change func(*SizeReading)) *SizeReading {
		r := &SizeReading{UsedTokens: 84_321, WindowTokens: 200_000, At: now.Add(-3 * time.Hour)}
		if change != nil {
			change(r)
		}
		return r
	}
	cases := []struct {
		name   string
		facts  EstimateFacts
		state  EstimateState
		reason EstimateReason
		text   string
	}{
		{"reported", EstimateFacts{Reports: true, Reading: reading(nil)}, EstimateKnown, "", "reads about 84,000 tokens of context (reported by BB, read 3 h ago), and the turn writes at most 64 KiB of proposals. This is usage, not money."},
		{"estimated by BB", EstimateFacts{Reports: true, Reading: reading(func(r *SizeReading) { r.Estimated, r.At = true, now })}, EstimateKnown, "", "(estimated by BB, read just now)"},
		{"exactly a day old", EstimateFacts{Reports: true, Reading: reading(func(r *SizeReading) { r.At = now.Add(-MaxReadingAge) })}, EstimateKnown, "", "read 24 h ago"},
		{"no reading", EstimateFacts{Reports: true}, EstimateUnknown, ReasonNoReading, "Estimate: unknown; there is no reading"},
		{"empty", EstimateFacts{Reports: true, Reading: reading(func(r *SizeReading) { r.UsedTokens = 0 })}, EstimateUnknown, ReasonNoReading, "Estimate: unknown"},
		{"no window", EstimateFacts{Reports: true, Reading: reading(func(r *SizeReading) { r.WindowTokens = 0 })}, EstimateUnknown, ReasonNoReading, "Estimate: unknown"},
		{"no time", EstimateFacts{Reports: true, Reading: reading(func(r *SizeReading) { r.At = time.Time{} })}, EstimateUnknown, ReasonNoReading, "Estimate: unknown"},
		{"from the future", EstimateFacts{Reports: true, Reading: reading(func(r *SizeReading) { r.At = now.Add(time.Minute) })}, EstimateUnknown, ReasonNoReading, "Estimate: unknown"},
		{"too old", EstimateFacts{Reports: true, Reading: reading(func(r *SizeReading) { r.At = now.Add(-MaxReadingAge - time.Second) })}, EstimateUnknown, ReasonReadingOld, "Estimate: unknown; the last recorded size of the conversation is over a day old."},
		{"agent reports none", EstimateFacts{Reading: reading(nil)}, EstimateUnknown, ReasonNotReported, "Estimate: unknown; this agent does not report"},
		{"metered", EstimateFacts{Reports: true, Metered: true, Reading: reading(nil)}, EstimateUnknown, ReasonMeteredPrice, "the turn costs money. Estimate: unknown; Looptender has no price for it."},
	}
	for _, c := range cases {
		c.facts.Now = now
		got := EstimateCost(c.facts)
		if got.State != c.state || got.Reason != c.reason || !strings.Contains(got.Text, c.text) || !strings.HasPrefix(got.Text, "about one ordinary turn of this conversation") {
			t.Errorf("%s: %+v", c.name, got)
		}
		if known := got.State == EstimateKnown; known != (got.ContextTokens == 84_321) || known != (got.ReadAt != nil) || known != strings.Contains(got.Text, "tokens") {
			t.Errorf("%s: a figure and the state disagree: %+v", c.name, got)
		}
	}
}

func TestEstimateCostWeeklyUsage(t *testing.T) {
	now := time.Date(2030, 1, 4, 12, 0, 0, 0, time.UTC)
	good := UsageWindow{UsedPercent: 42.7, ReadAt: now.Add(-20 * time.Minute), ResetsAt: now.Add(time.Hour)}
	const said = "The account's weekly usage was last read at 42% (read 20 min ago)."
	if got := EstimateCost(EstimateFacts{Now: now, Reports: true, UsageWindow: &good}); got.State != EstimateUnknown || got.UsageWindow == nil || !strings.Contains(got.Text, said) {
		t.Fatalf("a usage window is shown and is not an estimate: %+v", got)
	}
	for name, change := range map[string]func(*UsageWindow){
		"reset passed": func(w *UsageWindow) { w.ResetsAt = now },
		"never read":   func(w *UsageWindow) { w.ReadAt = time.Time{} },
		"future":       func(w *UsageWindow) { w.ReadAt = now.Add(time.Second) },
		"old":          func(w *UsageWindow) { w.ReadAt = now.Add(-MaxReadingAge - time.Second) },
		"not a number": func(w *UsageWindow) { w.UsedPercent = math.NaN() },
		"over 100":     func(w *UsageWindow) { w.UsedPercent = 101 },
	} {
		w := good
		change(&w)
		if got := EstimateCost(EstimateFacts{Now: now, Reports: true, UsageWindow: &w}); got.UsageWindow != nil || strings.Contains(got.Text, "weekly") {
			t.Errorf("%s: %+v", name, got)
		}
	}
	if got := EstimateCost(EstimateFacts{Now: now, Metered: true, UsageWindow: &good}); got.UsageWindow != nil {
		t.Errorf("a metered route showed a subscription window: %+v", got)
	}
}

func TestRoundedTokens(t *testing.T) {
	for n, want := range map[int64]string{7: "7", 99: "99", 101: "100", 9_960: "10,000", 84_321: "84,000", 85_500: "86,000", 1_234_567: "1,200,000"} {
		if got := roundedTokens(n); got != want {
			t.Errorf("%d: %q, want %q", n, got, want)
		}
	}
}
