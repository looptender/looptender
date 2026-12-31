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
