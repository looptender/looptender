package scenario

import (
	"fmt"
	"testing"
	"time"
)

func TestScenarioDeclinedRetryNotice(t *testing.T) {
	t.Parallel()
	for _, declined := range []bool{false, true} {
		name := "no decision recorded"
		if declined {
			name = "BB declined the retry"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := NewWorld(t, scenarioStart)
			w.Init("await_user", "complete", "stop")
			primary := w.Thread(primaryThread)
			requests := 0
			primary.OnSend = func(th *Thread, m Send) {
				requests++
				th.Event("client/turn/requested", map[string]any{"requestId": fmt.Sprintf("creq_example%d", requests)})
				reactToNetwork(th, m)
			}
			w.Control("enable")
			w.Advance(time.Minute)
			s := w.Tick()
			w.Check(s, "first wake", all(action(s, "wake"), sentExactly(s, Send{Kind: "tell", Thread: primaryThread, Mode: "auto"})))

			w.Advance(4 * time.Minute)
			primary.NetworkError(true)
			if declined {
				primary.RetryDeclined()
			}
			w.Advance(time.Minute)
			s = w.Tick()
			if !declined {
				w.Check(s, "the notice is honoured", all(action(s, "none"), reasonIs(s, "provider is retrying the turn"), nothingSent(s), holds(s)))
				w.Advance(10 * time.Minute)
				s = w.Tick()
				w.Check(s, "still waiting inside the interval", all(action(s, "none"), reasonIs(s, "provider is retrying the turn"), nothingSent(s)))
				w.Advance(6 * time.Minute)
				s = w.Tick()
				w.Check(s, "recovered when the notice aged out", all(action(s, "reprompt"), sentExactly(s, Send{Kind: "retry", Thread: primaryThread}), holds(s)))
				return
			}
			w.Check(s, "recovered on the first check after the decline", all(action(s, "reprompt"), sentExactly(s, Send{Kind: "retry", Thread: primaryThread}), holds(s)))
			if got := s.Tick["retrySignal"]; got != "declined" {
				w.Failf(s, "tick line has retrySignal %v, want declined", got)
			}
			w.Advance(time.Minute)
			s = w.Tick()
			w.Check(s, "working after recovery", all(action(s, "none"), nothingSent(s), holds(s)))
		})
	}
}
