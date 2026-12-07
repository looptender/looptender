package scenario

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/decide"
)

func TestScenarioHungTurnAfterAShortOutageAndASleep(t *testing.T) {
	t.Parallel()
	w := NewWorld(t, scenarioStart)
	w.Init("await_user", "hung_turn", "complete", "stop")
	w.EditConfig(func(loop map[string]any) {
		loop["daemon"] = map[string]any{"interval": "5m"}
	})
	w.Thread(primaryThread)

	w.Control("enable")
	w.Advance(time.Minute)
	s := w.Tick()
	w.Check(s, "first wake", all(action(s, "wake"), sentExactly(s, Send{Kind: "tell", Thread: primaryThread, Mode: "auto"})))
	for i := 0; i < 4; i++ {
		w.Advance(5 * time.Minute)
		s = w.Tick()
		w.Check(s, "working", all(action(s, "none"), nothingSent(s)))
	}

	w.Advance(2 * time.Minute)
	drop := w.Now
	w.Net.Offline()
	w.At(drop.Add(3 * time.Minute))
	s = w.Tick()
	w.Check(s, "just after the drop: nothing sent, no hold", all(action(s, "none"), nothingSent(s), holds(s), noReports(s)))
	w.At(drop.Add(20 * time.Minute))
	w.Net.Online()

	var hungReports, holdAt int
	var sent []string
	for i := 1; i <= 60 && holdAt == 0; i++ {
		w.At(drop.Add(20*time.Minute + time.Duration(i)*5*time.Minute))
		s = w.Tick()
		for _, m := range s.Sent {
			sent = append(sent, fmt.Sprintf("+%dm %s %s", i*5, m.Kind, m.Mode))
		}
		for _, r := range s.Reports {
			if r.Type == "keepgoing.hung_turn" {
				hungReports++
			}
		}
		if s.action() == "await_user" {
			holdAt = i * 5
			w.Check(s, "held with the hung-turn reason", all(holds(s, "awaitingUser"), reported(s, "keepgoing.await_user")))
			if !strings.Contains(s.reason(), decide.HungTurnHoldReason) {
				w.Failf(s, "held with %q", s.reason())
			}
		} else if s.reason() != "active" && s.reason() != decide.HungTurnReason && s.reason() != decide.HungTurnNudgeReason {
			w.Failf(s, "after the sleep: %s (%s)", s.action(), s.reason())
		}
	}
	var err error
	if len(sent) != 0 {
		err = fmt.Errorf("sent into the hung turn: %v", sent)
	}
	w.Check(s, "nothing is sent into the hung turn", err)
	err = nil
	if hungReports != 1 {
		err = fmt.Errorf("%d hung_turn reports", hungReports)
	}
	w.Check(s, "the wait is reported once", err)
	err = nil
	if holdAt != 200 {
		err = fmt.Errorf("held at +%dm, the stall rule alone at +200m", holdAt)
	}
	w.Check(s, "held at the stall rule's own check", err)
}

func TestScenarioHungTurnAfterALidClose(t *testing.T) {
	t.Parallel()
	w := NewWorld(t, scenarioStart)
	w.Init("await_user", "hung_turn", "complete", "stop")
	w.EditConfig(func(loop map[string]any) {
		loop["daemon"] = map[string]any{"interval": "5m"}
	})
	primary := w.Thread(primaryThread)
	start := w.Now

	w.Control("enable")
	w.Advance(time.Minute)
	s := w.Tick()
	w.Check(s, "first wake", all(action(s, "wake"), sentExactly(s, Send{Kind: "tell", Thread: primaryThread, Mode: "auto"})))
	for i := 0; i < 4; i++ {
		w.Advance(5 * time.Minute)
		s = w.Tick()
		w.Check(s, "working", all(action(s, "none"), nothingSent(s)))
	}
	w.At(start.Add(23 * time.Minute))
	primary.Event("item/completed", map[string]any{"item": map[string]any{"id": "item_example1", "type": "agentMessage"}})

	var hungReports int
	var holdAt time.Duration
	var sent []string
	for at := 2 * time.Hour; at <= 10*time.Hour && holdAt == 0; at += 5 * time.Minute {
		w.At(start.Add(at))
		s = w.Tick()
		for _, m := range s.Sent {
			sent = append(sent, fmt.Sprintf("+%s %s %s", at, m.Kind, m.Mode))
		}
		for _, r := range s.Reports {
			if r.Type == "keepgoing.hung_turn" {
				hungReports++
			}
		}
		if s.action() == "await_user" {
			holdAt = at
		}
	}
	var err error
	if len(sent) != 0 {
		err = fmt.Errorf("sent into the hung turn: %v", sent)
	}
	w.Check(s, "nothing is sent into the hung turn", err)
	err = nil
	if hungReports != 1 {
		err = fmt.Errorf("%d hung_turn reports", hungReports)
	}
	w.Check(s, "the wait is reported once", err)
	err = nil
	if holdAt != lidCloseStallRuleHold {
		err = fmt.Errorf("held at +%s, the stall rule alone at +%s", holdAt, lidCloseStallRuleHold)
	} else if !strings.Contains(s.reason(), decide.HungTurnHoldReason) {
		err = fmt.Errorf("held with %q", s.reason())
	}
	w.Check(s, "held with the hung-turn reason, at the stall rule's own check", err)
}

const lidCloseStallRuleHold = 5*time.Hour + 5*time.Minute
