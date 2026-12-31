package scenario

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

const (
	laneActive  = "thr_example_lane_a"
	laneIdle    = "thr_example_lane_b"
	laneParent  = "thr_example_lane_c"
	laneGrandch = "thr_example_lane_c1"
)

func stopsIn(s *Step) []string {
	var out []string
	for _, c := range s.Calls {
		if len(c) >= 3 && c[0] == "thread" && c[1] == "stop" {
			out = append(out, c[2])
		}
	}
	return out
}

func TestScenarioStopLanesNow(t *testing.T) {
	t.Parallel()
	w := NewWorld(t, scenarioStart)
	w.Init("await_user", "complete", "stop")
	primary := w.Thread(primaryThread)
	w.Control("enable")
	w.Advance(time.Minute)
	s := w.Tick()
	w.Check(s, "first wake", action(s, "wake"))

	primary.Child(laneActive).StartTurn()
	primary.Child(laneIdle).Set("idle")
	parent := primary.Child(laneParent)
	parent.Set("idle")
	parent.Child(laneGrandch).StartTurn()

	w.Advance(time.Minute)
	s = w.Control("stop", "--lanes", "--immediately")
	w.Check(s, "the command carried out the stop", all(exit(s, 0), nothingSent(s), reported(s, "keepgoing.stop")))
	if !strings.Contains(s.Result.Stdout, "stop carried out now: stop") || !strings.Contains(s.Result.Stdout, "lanes: 2 stopped, 2 already idle, 0 left to another loop, 0 failed, 0 not checked") {
		w.Failf(s, "output:\n%s", s.Result.Stdout)
	}
	if got := strings.Join(stopsIn(s), ","); got != primaryThread+","+laneActive+","+laneGrandch {
		w.Failf(s, "stopped %s", got)
	}
	for _, c := range s.Calls {
		if c[0] == "thread" && (c[1] == "tell" || c[1] == "retry" || c[1] == "spawn" || c[1] == "update") {
			w.Failf(s, "the stop ran bb %v", c)
		}
	}
	if r := s.Reports[0].Body; !strings.Contains(fmt.Sprint(r), "stopped:2") {
		w.Failf(s, "report %v", r)
	}

	for i := 0; i < 2; i++ {
		w.Advance(10 * time.Minute)
		s = w.Tick()
		w.Check(s, "stopped", all(nothingSent(s), noReports(s)))
		if got := stopsIn(s); len(got) != 0 {
			w.Failf(s, "stopped %v again", got)
		}
	}
}

func TestScenarioStopReachesAnOldWorkingLaneBehindTwoHundredNewerOnes(t *testing.T) {
	t.Parallel()
	w := NewWorld(t, scenarioStart)
	w.Init("await_user", "complete", "stop")
	primary := w.Thread(primaryThread)
	w.Control("enable")
	w.Advance(time.Minute)
	s := w.Tick()
	w.Check(s, "first wake", action(s, "wake"))

	primary.Child(laneActive).StartTurn()
	rows := []map[string]any{}
	for i := 0; i < 205; i++ {
		id := fmt.Sprintf("thr_example_rest_%03d", i)
		w.writeJSON(id+".show", map[string]any{"thread": map[string]any{"id": id, "parentThreadId": primaryThread, "status": "idle"}})
		rows = append(rows, map[string]any{"id": id, "status": "idle", "queuedWork": "none", "visibility": "hidden"})
	}
	rows = append(rows, map[string]any{"id": laneActive, "status": "active", "queuedWork": "none", "visibility": "hidden"})
	w.writeJSON(primaryThread+".children", rows)

	w.Advance(time.Minute)
	s = w.Control("stop", "--lanes", "--immediately")
	w.Check(s, "the command carried out the stop", all(exit(s, 0), nothingSent(s), reported(s, "keepgoing.stop")))
	if got := strings.Join(stopsIn(s), ","); got != primaryThread+","+laneActive {
		w.Failf(s, "stopped %s", got)
	}
	if !strings.Contains(s.Result.Stdout, "lanes: 1 stopped, 49 already idle, 0 left to another loop, 0 failed, at least 156 not checked") {
		w.Failf(s, "output:\n%s", s.Result.Stdout)
	}
}
