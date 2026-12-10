package supervise

import (
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

type bbLog struct {
	turns   *decide.TurnCounts
	p       *fakeAdapter
	queued  bool
	ownSeqs []int64
}

func (l *bbLog) event(person bool) int64 {
	l.turns.LogSeq++
	l.turns.Requests++
	l.turns.Starts++
	if person {
		l.turns.PersonSeqs = append(l.turns.PersonSeqs, l.turns.LogSeq)
	}
	return l.turns.LogSeq
}

func (l *bbLog) personMessage() { l.event(true) }
func (l *bbLog) agentMessage()  { l.event(false) }

func sendWindowWorld(t *testing.T, max int64) (*world, *bbLog) {
	t.Helper()
	w := newWorld(t, true, false)
	w.cfg.Loop.Limits.MaxSends = max
	l := &bbLog{turns: &decide.TurnCounts{}}
	l.p = w.primary(decide.Observation{State: decide.Idle, Turns: l.turns})
	l.p.onSend = func() {
		seq := l.event(true)
		l.ownSeqs = append(l.ownSeqs, seq)
		l.p.sentSeq = seq
		if l.queued {
			l.p.sentSeq = 0
		}
	}
	return w, l
}

func checkAt(i int) time.Time { return t0.Add(time.Duration(i) * 5 * time.Minute) }

func TestAPersonsMessageRenewsTheSendAllowance(t *testing.T) {
	w, l := sendWindowWorld(t, 3)
	for i := range 2 {
		if res := runTick(t, w, checkAt(i)); res.Action != string(decide.Wake) {
			t.Fatalf("check %d: %+v", i, res)
		}
	}
	res := runTick(t, w, checkAt(2))
	if res.Action != string(decide.None) || res.Reason != decide.SendReserveReason || len(l.p.sent) != 2 {
		t.Fatalf("near the cap an idle wake that changed nothing was not withheld first: %+v, %d sent", res, len(l.p.sent))
	}
	if used, _ := state.LoadSends(w.dir); used != 2 {
		t.Fatalf("a withheld wake spent the allowance: %d", used)
	}
	l.personMessage()
	if res := runTick(t, w, checkAt(3)); res.Action != string(decide.Wake) || len(l.p.sent) != 3 {
		t.Fatalf("after a person's message: %+v", res)
	}
	used, _ := state.LoadSends(w.dir)
	win, err := state.LoadSendWindow(w.dir)
	if err != nil || win == nil || used != 1 || win.Number != 1 || win.Cause != decide.SendWindowPersonMessage || win.Lifetime(used) != 3 || !win.OpenedAt.Equal(checkAt(3)) {
		t.Fatalf("the allowance was not renewed by the person's message: used %d, %+v, %v", used, win, err)
	}
	if len(win.Own) != 1 || win.Own[0] != l.ownSeqs[2] || win.Unmatched != 0 {
		t.Fatalf("the wake sent after renewal was not matched by its sequence: %+v", win)
	}
}

func TestAWakeAndAPersonsMessageInTheSameCheck(t *testing.T) {
	for _, queued := range []bool{false, true} {
		name := "the wake's sequence is known"
		if queued {
			name = "the wake was queued, so only the count offsets it"
		}
		t.Run(name, func(t *testing.T) {
			w, l := sendWindowWorld(t, 20)
			l.queued = queued
			runTick(t, w, checkAt(0))
			runTick(t, w, checkAt(1))
			if win, _ := state.LoadSendWindow(w.dir); win == nil || win.Number != 0 {
				t.Fatalf("looptender's own wake renewed the allowance: %+v", win)
			}
			l.p.onSend = func() {
				seq := l.event(true)
				l.p.sentSeq = seq
				if l.queued {
					l.p.sentSeq = 0
				}
				l.personMessage()
			}
			runTick(t, w, checkAt(2))
			l.p.onSend = nil
			runTick(t, w, checkAt(3))
			win, err := state.LoadSendWindow(w.dir)
			if err != nil || win == nil || win.Number != 1 || win.Cause != decide.SendWindowPersonMessage {
				t.Fatalf("a person's message that landed with looptender's wake did not renew: %+v %v", win, err)
			}
		})
	}
}

func TestAgentMessagesAndLooptendersOwnWakesNeverRenewTheAllowance(t *testing.T) {
	for _, queued := range []bool{false, true} {
		w, l := sendWindowWorld(t, 3)
		l.queued = queued
		var res Result
		for i := range 6 {
			l.agentMessage()
			res = runTick(t, w, checkAt(i))
		}
		if res.Action != string(decide.None) || len(l.p.sent) != 3 {
			t.Fatalf("queued %t: %+v, %d sent", queued, res, len(l.p.sent))
		}
		ctl, err := control.Load(w.dir)
		if err != nil || !ctl.AwaitingUser {
			t.Fatalf("queued %t: an agent-steered loop was not held at the cap: %+v %v", queued, ctl, err)
		}
		if win, _ := state.LoadSendWindow(w.dir); win == nil || win.Number != 0 {
			t.Fatalf("queued %t: renewed without a person: %+v", queued, win)
		}
	}
}

func TestAnUnattendedLoopWithoutTurnCountsStillHoldsAtTheCap(t *testing.T) {
	w, l := sendWindowWorld(t, 3)
	l.p.obs.Turns, l.p.onSend = nil, nil
	for i := range 5 {
		runTick(t, w, checkAt(i))
	}
	ctl, err := control.Load(w.dir)
	if err != nil || !ctl.AwaitingUser || len(l.p.sent) != 3 {
		t.Fatalf("held %t after %d sends: %v", ctl.AwaitingUser, len(l.p.sent), err)
	}
}

func TestANewOwnerGenerationRenewsTheSendAllowance(t *testing.T) {
	w, l := sendWindowWorld(t, 5)
	set := func(gen uint64) {
		if _, err := control.Update(w.dir, func(f *control.File) {
			f.Ownership = &control.Ownership{ThreadID: "thr_example_owner", Generation: gen}
		}); err != nil {
			t.Fatal(err)
		}
	}
	set(1)
	for i := range 2 {
		l.agentMessage()
		runTick(t, w, checkAt(i))
	}
	set(2)
	runTick(t, w, checkAt(2))
	used, _ := state.LoadSends(w.dir)
	win, _ := state.LoadSendWindow(w.dir)
	if win == nil || win.Cause != decide.SendWindowTransfer || win.Generation != 2 || win.Lifetime(used) != 3 || len(l.p.sent) != 3 {
		t.Fatalf("used %d, %+v, %d sent", used, win, len(l.p.sent))
	}
}
