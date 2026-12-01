package supervise

import (
	"testing"
	"time"

	"github.com/looptender/looptender/internal/decide"
)

// The incident of 2026-12-01: a job held this computer's load at 150 and
// every loop kept waking its idle session. At load 150 an idle session with
// no lanes running receives at most the one per-episode overload notice, and
// subsequent overloaded checks send nothing.
func TestNoWakeAtLoad150(t *testing.T) {
	w := newWorld(t, true, false)
	p := w.primary(decide.Observation{State: decide.Idle})
	setHost(t, true, 150)
	res1 := runTick(t, w, t0)
	if res1.Action != "wake" || !res1.HostOverloadTold || res1.Admission == nil || !res1.Admission.Deferred || len(p.sent) != 1 {
		t.Fatalf("first check at load 150: action %q, reason %q, overloadTold=%t, %d sent", res1.Action, res1.Reason, res1.HostOverloadTold, len(p.sent))
	}
	res2 := runTick(t, w, t0.Add(2*time.Hour))
	if res2.Action != "none" || len(p.sent) != 1 {
		t.Fatalf("second check at load 150: action %q, reason %q, %d sent", res2.Action, res2.Reason, len(p.sent))
	}
}
