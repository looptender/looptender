package scenario

import (
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/state"
)

func TestScenarioNoLaneStartsOnAnotherSpentRoute(t *testing.T) {
	t.Parallel()
	w := laneLoop(t, 2)
	reset := w.Now.Add(48 * time.Hour)
	if err := state.SaveUsageLimit(w.runtimeDir(), &state.UsageLimit{Target: laneRoute, Provider: "codex", ResetsAt: reset, ObservedAt: w.Now}); err != nil {
		t.Fatal(err)
	}
	primary := w.Thread(primaryThread)
	primary.StartTurn()
	w.Advance(10 * time.Minute)
	s := w.Tick()
	w.Check(s, "a healthy check on the loop's own route moves nothing", all(exit(s, 0), action(s, "none"), holds(s), check(s.Tick["target"] == "primary", "target %v", s.Tick["target"])))

	w.requestLane("docs")
	w.Advance(10 * time.Minute)
	s = w.Tick()
	stamp := reset.UTC().Format(time.RFC3339)
	w.Check(s, "the next check refuses the lane with the reset", all(exit(s, 0), holds(s),
		check(w.laneTurns("docs") == 0 && w.laneState("docs") == "not recorded", "docs is %s after %d turns", w.laneState("docs"), w.laneTurns("docs")),
		check(strings.Contains(warningsOf(s), "lane request docs refused, nothing started") && strings.Contains(warningsOf(s), stamp), "warnings %s", warningsOf(s))))
	st := w.Run("status", "-c", w.Config)
	w.Check(s, "status claims no limit for the loop itself", check(st.Code == 0 && !strings.Contains(st.Stdout, "usage limit: "), "status: exit %d\n%s%s", st.Code, st.Stdout, st.Stderr))

	w.At(reset)
	w.requestLane("notes")
	s = w.Tick()
	w.laneTurnEnds("notes")
	w.standinsEnd()
	w.Check(s, "a new request starts once at the reset", all(exit(s, 0),
		check(w.laneTurns("notes") == 1 && w.laneTurns("docs") == 0, "notes ran %d turns, docs %d", w.laneTurns("notes"), w.laneTurns("docs"))))
}
