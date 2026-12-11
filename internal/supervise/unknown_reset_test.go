package supervise

import (
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

func resumeEpisodeHold(t *testing.T, w *world, at time.Time) {
	t.Helper()
	c, err := control.Load(w.dir)
	if err != nil || !c.AwaitingUser || !c.EpisodeHold {
		t.Fatalf("not an episode hold: %+v %v", c, err)
	}
	st, err := state.Load(w.dir)
	if err != nil {
		t.Fatal(err)
	}
	st.NewEpisode(at)
	if err := state.Save(w.dir, st); err != nil {
		t.Fatal(err)
	}
	if _, err := control.Update(w.dir, func(f *control.File) { f.AwaitingUser, f.EpisodeHold, f.Note, f.Question = false, false, "", nil }); err != nil {
		t.Fatal(err)
	}
}

func TestALimitWithNoResetTimeGetsOneRepromptAndAResumeGivesOneMore(t *testing.T) {
	w := newWorld(t, true, false)
	w.cfg.Loop.Errors.FailoverOn = []string{"rate_limit"}
	p := w.primary(decide.Observation{State: decide.Error, ErrorClass: decide.ErrRateLimit, ResetUnknown: true})
	if res := runTick(t, w, t0); res.Action != "reprompt" || len(p.sent) != 1 {
		t.Fatalf("first sight: %+v sent=%d", res, len(p.sent))
	}
	res := runTick(t, w, t0.Add(time.Hour))
	if res.Action != "await_user" || res.Reason != decide.UnknownResetHoldReason || res.Target != "primary" || len(p.sent) != 1 {
		t.Fatalf("after the re-prompt: %+v sent=%d", res, len(p.sent))
	}
	if res := runTick(t, w, t0.Add(6*time.Hour)); res.Action == "reprompt" || len(p.sent) != 1 {
		t.Fatalf("prompted while held: %+v sent=%d", res, len(p.sent))
	}
	for i := 2; i <= 3; i++ {
		at := t0.Add(time.Duration(i) * 24 * time.Hour)
		resumeEpisodeHold(t, w, at)
		if res := runTick(t, w, at); res.Action != "reprompt" || len(p.sent) != i {
			t.Fatalf("resume %d: %+v sent=%d", i, res, len(p.sent))
		}
		if res := runTick(t, w, at.Add(time.Hour)); res.Action != "await_user" || res.Reason != decide.UnknownResetHoldReason || len(p.sent) != i {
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
