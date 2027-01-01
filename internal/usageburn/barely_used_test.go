package usageburn

import (
	"testing"
	"time"
)

func TestBarelyUsedWeekDoesNotRunOutBeforeReset(t *testing.T) {
	reset := time.Date(2026, 3, 9, 0, 0, 0, 0, time.UTC)
	for _, now := range []time.Time{reset.Add(-week + MinElapsed), reset.Add(-time.Hour)} {
		for _, used := range []float64{0.01, 0.001, 1e-12, 5e-324} {
			p, ok := Project(Reading{UsedPercent: used, ResetsAt: reset}, now)
			if !ok || p.BeforeReset || !p.ExhaustsAt.After(reset) {
				t.Errorf("%g%% used at %s: %+v %v", used, now, p, ok)
			}
		}
	}
}
