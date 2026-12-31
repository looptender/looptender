package scenario

import (
	"testing"
	"time"
)

func TestALimitThatResetsWithinSixHoursMovesPastBBsQueuedRetry(t *testing.T) {
	t.Parallel()
	for name, personal := range map[string]bool{"only BB's retry": false, "a person's message too": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := NewWorld(t, scenarioStart)
			setupIncident(w, incident{fallback: true, events: incidentEvents})
			primary := w.Thread(primaryThread)
			w.Advance(5 * time.Minute)
			reset := w.Now.Add(3 * time.Hour)
			primary.StartTurn()
			primary.RateLimited(reset)
			primary.QueueOwnRetry(reset.Add(time.Minute))
			if personal {
				primary.Queue(2)
			}
			w.Advance(5 * time.Minute)
			s := w.Tick()
			if personal {
				w.Check(s, "the person's message is kept", all(action(s, "none"), reasonHas(s, "already queued"), nothingSent(s), spawns(w, 0)))
				return
			}
			w.Check(s, "the loop moves", all(action(s, "handoff"), spawns(w, 1)))
			cancelled := 0
			for _, c := range s.Calls {
				if len(c) == 4 && c[0] == "provider-retry" && c[1] == "cancel" && c[2] == primaryThread {
					cancelled++
				}
			}
			if cancelled != 1 {
				w.Failf(s, "cancelled %d times", cancelled)
			}
		})
	}
}

func TestALaneWithBBsQueuedRetryIsReplacedOnTheNewProvider(t *testing.T) {
	t.Parallel()
	w := NewWorld(t, scenarioStart)
	_, reset := armIncident(w, armed{blocked: 3})
	w.Thread(blockedLane(1)).QueueOwnRetry(reset.Add(time.Minute))
	w.Thread(blockedLane(2)).QueueOwnRetry(reset.Add(time.Minute))
	w.Thread(blockedLane(2)).Queue(2)
	w.Check(w.Tick(), "handoff", spawns(w, 1))
	w.Advance(5 * time.Minute)
	s := w.Tick()
	w.Check(s, "only lanes nobody wrote to are replaced", all(
		replacedExactly(w, blockedLane(1), blockedLane(3)), successorsAre(s, 2, 2), noSendsTo(w, blockedLane(1), blockedLane(2))))
	cancelled := ""
	for _, st := range w.Journal {
		for _, c := range st.Calls {
			if len(c) == 4 && c[0] == "provider-retry" && c[1] == "cancel" {
				cancelled += c[2] + " "
			}
		}
	}
	if cancelled != blockedLane(1)+" " {
		w.Failf(s, "cancelled the retries of %q", cancelled)
	}
}
