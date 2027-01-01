package scenario

import (
	"testing"
	"time"
)

func TestALimitThatResetsWithinSixHoursMovesPastOnlyBBsOwnRetry(t *testing.T) {
	t.Parallel()
	type change = func(row, failed map[string]any)
	for name, c := range map[string]struct {
		change   change
		personal bool
		moves    bool
	}{
		"BB's own retry":         {change: func(_, _ map[string]any) {}, moves: true},
		"a person's message too": {change: func(_, _ map[string]any) {}, personal: true},
		"never accepted":         {change: func(_, failed map[string]any) { failed["inputAccepted"] = false }},
		"superseded": {change: func(row, _ map[string]any) {
			row["state"], row["sendAt"], row["waitingOn"] = "waiting", nil, map[string]any{"kind": "superseded"}
		}},
		"scheduled by a person": {change: func(row, _ map[string]any) { row["payload"].(map[string]any)["reason"] = "fictional reason" }},
		"moved by a person":     {change: func(row, _ map[string]any) { row["sendAt"] = scenarioStart.Add(5 * time.Hour).UnixMilli() }},
		"acceptance missing":    {change: func(_, failed map[string]any) { delete(failed, "inputAccepted") }},
		"no sending time":       {change: func(row, _ map[string]any) { row["sendAt"] = nil }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := NewWorld(t, scenarioStart)
			setupIncident(w, incident{fallback: true, events: incidentEvents})
			primary := w.Thread(primaryThread)
			w.Advance(5 * time.Minute)
			reset := w.Now.Add(3 * time.Hour)
			primary.StartTurn()
			primary.RateLimited(reset)
			primary.QueueRetry(reset.Add(time.Minute), c.change)
			if c.personal {
				primary.Queue(2)
			}
			w.Advance(5 * time.Minute)
			s := w.Tick()
			deleted := 0
			for _, call := range s.Calls {
				if len(call) > 4 && call[1] == "queue" && call[2] == "delete" && call[3] == primaryThread && call[4] == "qm_example1" {
					deleted++
				} else if len(call) > 2 && (call[1] == "cancel" || call[2] == "delete") {
					w.Failf(s, "ran bb %v", call)
				}
			}
			if !c.moves {
				w.Check(s, "what is queued is kept", all(action(s, "none"), reasonHas(s, "already queued"), nothingSent(s), spawns(w, 0)))
				if deleted != 0 {
					w.Failf(s, "deleted %d", deleted)
				}
				return
			}
			w.Check(s, "the loop moves", all(action(s, "handoff"), spawns(w, 1)))
			if deleted != 1 {
				w.Failf(s, "deleted %d", deleted)
			}
		})
	}
}

func TestALaneWithBBsQueuedRetryIsReplacedOnTheNewProvider(t *testing.T) {
	t.Parallel()
	w := NewWorld(t, scenarioStart)
	_, reset := armIncident(w, armed{blocked: 4})
	w.Thread(blockedLane(1)).QueueOwnRetry(reset.Add(time.Minute))
	w.Thread(blockedLane(2)).QueueOwnRetry(reset.Add(time.Minute))
	w.Thread(blockedLane(2)).Queue(2)
	w.Thread(blockedLane(4)).QueueRetry(reset.Add(time.Minute), func(_, failed map[string]any) { failed["inputAccepted"] = false })
	w.Check(w.Tick(), "handoff", spawns(w, 1))
	w.Advance(5 * time.Minute)
	s := w.Tick()
	w.Check(s, "only lanes nobody wrote to are replaced", all(
		replacedExactly(w, blockedLane(1), blockedLane(3)), successorsAre(s, 2, 2), noSendsTo(w, blockedLane(1), blockedLane(2), blockedLane(4))))
	cancelled := ""
	for _, st := range w.Journal {
		for _, c := range st.Calls {
			if len(c) > 3 && c[1] == "queue" && c[2] == "delete" {
				cancelled += c[3] + " "
			} else if c[0] == "provider-retry" && c[1] == "cancel" {
				w.Failf(s, "ran bb %v", c)
			}
		}
	}
	if cancelled != blockedLane(1)+" " {
		w.Failf(s, "cancelled the retries of %q", cancelled)
	}
}
