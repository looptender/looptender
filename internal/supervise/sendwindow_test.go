package supervise

import (
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

func sendWindowWorld(t *testing.T, max int64) (*world, *fakeAdapter, *decide.TurnCounts) {
	t.Helper()
	w := newWorld(t, true, false)
	w.cfg.Loop.Limits.MaxSends = max
	turns := &decide.TurnCounts{}
	p := w.primary(decide.Observation{State: decide.Idle, Turns: turns})
	p.onSend = func() { turns.Requests++; turns.Starts++ }
	return w, p, turns
}

func checkAt(i int) time.Time { return t0.Add(time.Duration(i) * 5 * time.Minute) }

func TestNearTheCapIdleWakesThatChangedNothingAreWithheldUntilSomethingChanges(t *testing.T) {
	w, p, turns := sendWindowWorld(t, 3)
	for i := range 2 {
		if res := runTick(t, w, checkAt(i)); res.Action != string(decide.Wake) {
			t.Fatalf("check %d: %+v", i, res)
		}
	}
	res := runTick(t, w, checkAt(2))
	if res.Action != string(decide.None) || res.Reason != decide.SendReserveReason || len(p.sent) != 2 {
		t.Fatalf("near the cap an idle wake that changed nothing was not withheld first: %+v, %d sent", res, len(p.sent))
	}
	if used, _ := state.LoadSends(w.dir); used != 2 {
		t.Fatalf("a withheld wake spent the allowance: %d", used)
	}
	turns.Requests++
	turns.Starts++
	if res := runTick(t, w, checkAt(3)); res.Action != string(decide.Wake) || len(p.sent) != 3 {
		t.Fatalf("after a change: %+v", res)
	}
	if used, _ := state.LoadSends(w.dir); used != 3 {
		t.Fatalf("a message renewed the allowance: %d", used)
	}
}

func TestNoMessageRenewsTheAllowanceNotEvenASelfTell(t *testing.T) {
	w, p, turns := sendWindowWorld(t, 3)
	var res Result
	for i := range 6 {
		turns.Requests++
		turns.Starts++
		res = runTick(t, w, checkAt(i))
	}
	if res.Action != string(decide.None) || len(p.sent) != 3 {
		t.Fatalf("%+v, %d sent", res, len(p.sent))
	}
	ctl, err := control.Load(w.dir)
	if err != nil || !ctl.AwaitingUser {
		t.Fatalf("a loop whose thread kept receiving messages was not held at the cap: %+v %v", ctl, err)
	}
	if win, _ := state.LoadSendWindow(w.dir); win == nil || win.Number != 0 {
		t.Fatalf("renewed by a message: %+v", win)
	}
}

func TestAnUnattendedLoopWithoutTurnCountsStillHoldsAtTheCap(t *testing.T) {
	w, p, _ := sendWindowWorld(t, 3)
	p.obs.Turns, p.onSend = nil, nil
	for i := range 5 {
		runTick(t, w, checkAt(i))
	}
	ctl, err := control.Load(w.dir)
	if err != nil || !ctl.AwaitingUser || len(p.sent) != 3 {
		t.Fatalf("held %t after %d sends: %v", ctl.AwaitingUser, len(p.sent), err)
	}
}

func TestANewOwnerGenerationRenewsTheSendAllowance(t *testing.T) {
	w, p, turns := sendWindowWorld(t, 5)
	set := func(gen uint64, previous *control.Handoff) {
		if _, err := control.Update(w.dir, func(f *control.File) {
			f.Ownership = &control.Ownership{ThreadID: "thr_example_owner", Generation: gen, Previous: previous}
		}); err != nil {
			t.Fatal(err)
		}
	}
	set(1, nil)
	for i := range 2 {
		turns.Requests++
		turns.Starts++
		runTick(t, w, checkAt(i))
	}
	set(2, &control.Handoff{ThreadID: "thr_example_before", Status: control.StatusSupervisorHandoff, At: checkAt(2)})
	turns.Requests++
	runTick(t, w, checkAt(2))
	if win, _ := state.LoadSendWindow(w.dir); win == nil || win.Number != 0 || win.Generation != 2 {
		t.Fatalf("looptender's own handoff renewed the allowance: %+v", win)
	}
	set(3, &control.Handoff{ThreadID: "thr_example_before", Status: "handed_off", At: checkAt(3)})
	turns.Requests++
	runTick(t, w, checkAt(3))
	used, _ := state.LoadSends(w.dir)
	win, _ := state.LoadSendWindow(w.dir)
	if win == nil || win.Cause != decide.SendWindowTransfer || win.Generation != 3 || win.Lifetime(used) != len64(p.sent) || used != 1 {
		t.Fatalf("used %d, %+v, %d sent", used, win, len(p.sent))
	}
}

func len64(s []string) int64 { return int64(len(s)) }
