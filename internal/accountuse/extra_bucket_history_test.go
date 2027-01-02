package accountuse

import (
	"testing"
	"time"
)

func TestFiveHourHistoryOfTheMainLimitIsNotAppliedToAnExtraBucket(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	reset := now.Add(3 * time.Hour)
	read := now.Add(-25 * time.Minute)
	history := []WindowSample{
		{Window: "primary", DurationMinutes: FiveHourDurationMinutes, UsedPercent: 60, At: now.Add(-20 * time.Minute), ResetsAt: &reset},
		{Window: "primary", DurationMinutes: FiveHourDurationMinutes, UsedPercent: 90, At: now, ResetsAt: &reset},
	}
	for bucket, want := range map[string]string{"": ProjectionProjected, "codex": ProjectionProjected, "codex_example": ProjectionNotEnoughReadings} {
		w := WindowUse{Bucket: bucket, Name: "primary", Kind: "five_hour", UsedPercent: 10, ResetsAt: &reset}
		if got := projectWindow(w, &read, history, now); got.State != want {
			t.Errorf("%q: %s %q, want %s", bucket, got.State, got.Text, want)
		}
	}
}
