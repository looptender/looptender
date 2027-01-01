package supervise

import (
	"slices"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/decide"
)

func exactCheckTimes(t *testing.T, w *world, id string, from, to time.Duration) []time.Duration {
	t.Helper()
	var at []time.Duration
	for d := from; d <= to; d += 5 * time.Minute {
		n := probeCount(w.probes, id+":exact")
		runTick(t, w, t0.Add(d))
		if probeCount(w.probes, id+":exact") > n {
			at = append(at, d)
		}
	}
	return at
}

func TestAMiddleStepIsCheckedAgainAtTheResetItsCheckReported(t *testing.T) {
	for name, c := range map[string]struct{ reset, want time.Duration }{
		"a reset before the spacing": {75 * time.Minute, 75 * time.Minute},
		"a reset after the spacing":  {4 * time.Hour, 4 * time.Hour},
		"no reset":                   {0, 90 * time.Minute},
	} {
		t.Run(name, func(t *testing.T) {
			w, _ := thirdRouteWorld(t)
			if c.reset > 0 {
				w.probeReset = map[string]time.Time{"claude-other": t0.Add(c.reset)}
			}
			at := exactCheckTimes(t, w, "claude-other", time.Hour, c.want)
			if !slices.Equal(at, []time.Duration{time.Hour, c.want}) {
				t.Fatalf("checked at %v, want 1h0m0s and %v", at, c.want)
			}
		})
	}
}

func TestTheFirstRouteIsCheckedAgainAtTheResetItsCheckReported(t *testing.T) {
	w, _, _ := switchBackWorld(t)
	w.cfg.Loop.SwitchBack = returnPolicy()
	w.probeReset = map[string]time.Time{"primary": t0.Add(135 * time.Minute)}
	at := exactCheckTimes(t, w, "primary", 2*time.Hour, 135*time.Minute)
	if !slices.Equal(at, []time.Duration{2 * time.Hour, 135 * time.Minute}) {
		t.Fatalf("checked at %v", at)
	}
}

func TestAReportedResetDoesNotGoPastTheDailyCap(t *testing.T) {
	w, _, _ := switchBackWorld(t)
	w.cfg.Loop.SwitchBack = returnPolicy()
	w.cfg.Loop.SwitchBack.MaxProbesPerDay = 1
	w.probeReset = map[string]time.Time{"primary": t0.Add(135 * time.Minute)}
	if at := exactCheckTimes(t, w, "primary", 2*time.Hour, 6*time.Hour); !slices.Equal(at, []time.Duration{2 * time.Hour}) {
		t.Fatalf("checked at %v with a cap of 1", at)
	}
	n := probeCount(w.probes, "primary:exact")
	runTick(t, w, t0.Add(26*time.Hour+time.Minute))
	if probeCount(w.probes, "primary:exact") != n+1 {
		t.Fatal("not checked once the cap allowed it")
	}
}

func TestAWaitedOutLimitIsTriedOnItsOwnRouteFirst(t *testing.T) {
	for name, next := range map[string]time.Time{
		"the same reset":       t0.Add(10 * time.Minute),
		"a new reset far away": t0.Add(5 * time.Hour),
		"no reset":             {},
	} {
		t.Run(name, func(t *testing.T) {
			w, p := declinedWorld(t, decide.ErrRateLimit)
			p.obs.ResetsAt = t0.Add(10 * time.Minute)
			if res := runTick(t, w, t0); res.Action != "none" || res.Target != "primary" {
				t.Fatalf("did not wait for a near reset: %+v", res)
			}
			res := runTick(t, w, t0.Add(10*time.Minute))
			if res.Action != "reprompt" || res.Target != "primary" || res.Reason != decide.LimitPassedReason || len(p.sent) != 1 || len(w.probes) != 0 {
				t.Fatalf("left the route it waited for: %+v sent=%v probes=%v", res, p.sent, w.probes)
			}
			p.obs.ResetsAt = next
			if res := runTick(t, w, t0.Add(25*time.Minute)); res.Target != "claude-other" {
				t.Fatalf("stayed on a route that failed again at a limit: %+v", res)
			}
		})
	}
}
