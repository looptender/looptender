package supervise

import (
	"testing"

	"github.com/looptender/looptender/internal/decide"
)

// The incident of 2026-12-01: a job held this computer's load at 150 and
// every loop kept waking its idle session. At load 150 an idle session with
// no lanes running is not woken; nothing is sent.
func TestNoWakeAtLoad150(t *testing.T) {
	w := newWorld(t, true, false)
	p := w.primary(decide.Observation{State: decide.Idle})
	setHost(t, true, 150)
	res := runTick(t, w, t0)
	if res.Action != "none" || len(p.sent) != 0 {
		t.Fatalf("at load 150: action %q, reason %q, %d sent", res.Action, res.Reason, len(p.sent))
	}
}
