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
	p.onSend = func() { turns.Requests++; turns.Starts++; turns.Person++ }
	return w, p, turns
}

func TestAPersonsMessageRenewsTheSendAllowance(t *testing.T) {
	w, p, turns := sendWindowWorld(t, 3)
	at := func(i int) time.Time { return t0.Add(time.Duration(i) * 5 * time.Minute) }
	for i := range 2 {
		if res := runTick(t, w, at(i)); res.Action != string(decide.Wake) {
			t.Fatalf("check %d: %+v", i, res)
		}
	}
	res := runTick(t, w, at(2))
	if res.Action != string(decide.None) || res.Reason != decide.SendReserveReason || len(p.sent) != 2 {
		t.Fatalf("near the cap an idle wake that changed nothing was not withheld first: %+v, %d sent", res, len(p.sent))
	}
	if used, _ := state.LoadSends(w.dir); used != 2 {
		t.Fatalf("a withheld wake spent the allowance: %d", used)
	}
	turns.Requests++
	turns.Starts++
	turns.Person++
	if res := runTick(t, w, at(3)); res.Action != string(decide.Wake) || len(p.sent) != 3 {
		t.Fatalf("after a person's message: %+v", res)
	}
	used, _ := state.LoadSends(w.dir)
	win, err := state.LoadSendWindow(w.dir)
	if err != nil || win == nil || used != 1 || win.Number != 1 || win.Cause != decide.SendWindowPersonMessage || win.Lifetime(used) != 3 || !win.OpenedAt.Equal(at(3)) {
		t.Fatalf("the allowance was not renewed by the person's message: used %d, %+v, %v", used, win, err)
	}
}

func TestAgentMessagesAndLooptendersOwnWakesNeverRenewTheAllowance(t *testing.T) {
	w, p, turns := sendWindowWorld(t, 3)
	var res Result
	for i := range 6 {
		turns.Requests++
		turns.Starts++
		res = runTick(t, w, t0.Add(time.Duration(i)*5*time.Minute))
	}
	if res.Action != string(decide.None) || len(p.sent) != 3 {
		t.Fatalf("%+v, %d sent", res, len(p.sent))
	}
	ctl, err := control.Load(w.dir)
	if err != nil || !ctl.AwaitingUser {
		t.Fatalf("an agent-steered loop was not held at the cap: %+v %v", ctl, err)
	}
	if win, _ := state.LoadSendWindow(w.dir); win == nil || win.Number != 0 {
		t.Fatalf("renewed without a person: %+v", win)
	}
}

func TestAnUnattendedLoopWithoutTurnCountsStillHoldsAtTheCap(t *testing.T) {
	w, p, _ := sendWindowWorld(t, 3)
	p.obs.Turns, p.onSend = nil, nil
	for i := range 5 {
		runTick(t, w, t0.Add(time.Duration(i)*5*time.Minute))
	}
	ctl, err := control.Load(w.dir)
	if err != nil || !ctl.AwaitingUser || len(p.sent) != 3 {
		t.Fatalf("held %t after %d sends: %v", ctl.AwaitingUser, len(p.sent), err)
	}
}

func TestANewOwnerGenerationRenewsTheSendAllowance(t *testing.T) {
	w, p, turns := sendWindowWorld(t, 5)
	set := func(gen uint64) {
		if _, err := control.Update(w.dir, func(f *control.File) {
			f.Ownership = &control.Ownership{ThreadID: "thr_example_owner", Generation: gen}
		}); err != nil {
			t.Fatal(err)
		}
	}
	set(1)
	for i := range 2 {
		turns.Requests++
		turns.Starts++
		runTick(t, w, t0.Add(time.Duration(i)*5*time.Minute))
	}
	set(2)
	runTick(t, w, t0.Add(10*time.Minute))
	used, _ := state.LoadSends(w.dir)
	win, _ := state.LoadSendWindow(w.dir)
	if win == nil || win.Cause != decide.SendWindowTransfer || win.Generation != 2 || win.Lifetime(used) != 3 || len(p.sent) != 3 {
		t.Fatalf("used %d, %+v, %d sent", used, win, len(p.sent))
	}
}
