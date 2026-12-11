package supervise

import (
	"testing"
	"time"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

func TestALimitWithNoResetTimeHoldsAndAResumeSendsOneReprompt(t *testing.T) {
	w := newWorld(t, true, false)
	w.cfg.Loop.Errors.FailoverOn = []string{"rate_limit"}
	p := w.primary(decide.Observation{State: decide.Error, ErrorClass: decide.ErrRateLimit, ResetUnknown: true})
	res := runTick(t, w, t0)
	if res.Action != "await_user" || res.Reason != decide.UnknownResetHoldReason || res.Target != "primary" || len(p.sent) != 0 {
		t.Fatalf("first tick: %+v sent=%v", res, p.sent)
	}
	if res := runTick(t, w, t0.Add(6*time.Hour)); res.Action == "reprompt" || len(p.sent) != 0 {
		t.Fatalf("prompted while held: %+v sent=%v", res, p.sent)
	}
	for i := 1; i <= 2; i++ {
		at := t0.Add(time.Duration(i) * 24 * time.Hour)
		resume(t, w)
		res := runTick(t, w, at)
		if res.Action != "reprompt" || res.Reason != decide.LimitAcknowledgedReason || len(p.sent) != i {
			t.Fatalf("resume %d: %+v sent=%d", i, res, len(p.sent))
		}
		if st, _ := state.Load(w.dir); st.LimitHeldTarget != "" {
			t.Fatalf("resume %d: acknowledgement kept: %+v", i, st)
		}
		res = runTick(t, w, at.Add(time.Minute))
		if res.Action != "await_user" || res.Reason != decide.UnknownResetHoldReason || len(p.sent) != i {
			t.Fatalf("limited again after resume %d: %+v sent=%d", i, res, len(p.sent))
		}
	}
}

func TestALimitWithNoResetTimeHandsOffToAConfirmedFallback(t *testing.T) {
	w, p := declinedWorld(t, decide.ErrRateLimit)
	p.obs.ResetUnknown = true
	res := runTick(t, w, t0)
	if res.Action != "handoff" || res.Handoff == nil || len(p.sent) != 0 {
		t.Fatalf("%+v sent=%v", res, p.sent)
	}
}
