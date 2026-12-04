package poolplan

import (
	"testing"
	"time"
)

// Keep every unrelated evidence clock current so an unavailable result must
// reach the selected time check, rather than a reset, expiry or ordering guard.
func farFutureFixture() Input {
	in := fixture()
	in.Now = time.Date(9999, 1, 2, 12, 0, 0, 0, time.UTC)
	e := &in.Allowances[0].Evidence
	e.StartedAt, e.RetrievedAt, e.ExpiresAt = in.Now, in.Now, in.Now.Add(time.Minute)
	reset := in.Now.Add(time.Hour)
	e.Details.Buckets[0].Windows[0].ResetsAt = &reset
	in.Allowances[0].Windows[0].Reset = reset
	in.Occupancy.StartedAt, in.Occupancy.CapturedAt, in.Occupancy.AsOf = in.Now, in.Now, in.Now
	for j := range in.Demands {
		in.Demands[j].GateAt = in.Now
	}
	return in
}

func TestEvidenceTimeLimits(t *testing.T) {
	const maximum = time.Duration(1<<63 - 1)
	targets := []struct {
		name, reason string
		set          func(*Input, time.Time, time.Duration)
	}{
		{"quota-start", "quota_time_unavailable", func(in *Input, at time.Time, age time.Duration) {
			in.Policy.MaxQuotaAge = age
			in.Allowances[0].Evidence.StartedAt = at
		}},
		{"quota-retrieval", "quota_time_unavailable", func(in *Input, at time.Time, age time.Duration) {
			in.Policy.MaxQuotaAge = age
			in.Allowances[0].Evidence.StartedAt, in.Allowances[0].Evidence.RetrievedAt = at, at
		}},
		{"occupancy", "occupancy_time_unavailable", func(in *Input, at time.Time, age time.Duration) {
			in.Policy.MaxOccupancyAge = age
			in.Occupancy.AsOf = at
		}},
		{"gate", "gate_time_unavailable", func(in *Input, at time.Time, age time.Duration) {
			in.Policy.MaxGateAge = age
			in.Demands[0].GateAt = at
		}},
		{"capture-span", "occupancy_time_unavailable", func(in *Input, at time.Time, age time.Duration) {
			in.Policy.MaxCaptureSpan = age
			in.Occupancy.StartedAt = at
		}},
	}
	cases := []struct {
		name    string
		age     time.Duration
		over    bool
		ancient bool
	}{
		{"minute-exact", time.Minute, false, false},
		{"minute-over", time.Minute, true, false},
		{"maximum-exact", maximum, false, false},
		{"maximum-over", maximum, true, false},
		{"multi-century", maximum, false, true},
	}
	for _, target := range targets {
		for _, tc := range cases {
			t.Run(target.name+"/"+tc.name, func(t *testing.T) {
				in := farFutureFixture()
				at := in.Now.Add(-tc.age)
				if tc.over {
					// Subtract separately: maximum + 1ns cannot fit a Duration.
					at = at.Add(-time.Nanosecond)
				}
				if tc.ancient {
					at = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
				}
				target.set(&in, at, tc.age)
				got := Preview(in)
				if !tc.over && !tc.ancient {
					if got.State != "preview" || len(got.Recommendations) != 3 {
						t.Fatalf("exact time boundary refused: %+v", got)
					}
				} else if got.State != "unavailable" || got.Reason != target.reason || len(got.Recommendations) != 0 || len(got.Outcomes) != 0 {
					t.Fatalf("outside time limit did not reach %s: %+v", target.reason, got)
				}
			})
		}
	}
}

func TestFreshSupportedYearBounds(t *testing.T) {
	const maximum = time.Duration(1<<63 - 1)
	earliest := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	latest := time.Date(9999, 12, 31, 23, 59, 59, 999999999, time.UTC)
	// A computed deadline before the input year range is legal. Conversely,
	// adding a positive age to latest could exceed that range; fresh subtracts.
	for _, now := range []time.Time{earliest, latest} {
		if !fresh(now, now, maximum) || !fresh(now, now, time.Nanosecond) {
			t.Fatal("supported endpoint refused by computed deadline")
		}
	}
	if fresh(earliest.Add(-time.Nanosecond), earliest, maximum) || fresh(latest.Add(time.Nanosecond), latest, maximum) {
		t.Fatal("unsupported input year or future timestamp accepted")
	}
	for _, age := range []time.Duration{0, -1, -1 << 63} {
		if fresh(earliest, earliest, age) {
			t.Fatal("nonpositive policy accepted or negation overflowed")
		}
	}
}
