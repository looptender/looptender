package supervise

import (
	"testing"
	"time"

	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/probe"
)

func TestSameGroupFallbackDoesNotCountTowardHandoff(t *testing.T) {
	w := newWorld(t, true, true)
	p := w.primary(limited)
	reg := &health.Registry{Candidates: map[string]*health.Entry{}}
	reg.Record("same-account", probe.Result{At: t0.Add(-time.Hour), Tier: probe.Scheduled, OK: true})
	reg.Save(w.dir)
	w.probeOK = map[string]bool{"same-account": true}
	res := runTick(t, w, t0)
	if res.Redundancy == nil || res.Redundancy.Meets || res.Redundancy.Distinct != 0 {
		t.Fatalf("redundancy = %+v", res.Redundancy)
	}
	if res.Action != "reprompt" || res.Handoff != nil || len(p.sent) != 1 {
		t.Fatalf("%+v", res)
	}
}
