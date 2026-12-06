package incident

import (
	"testing"

	"github.com/looptender/looptender/internal/timing"
)

// Every reason a timing move can carry, and the return when a step leaves
// the configuration, is kept in the decision record, never "unavailable".
func TestTimingMoveReasonsAreKept(t *testing.T) {
	for _, reason := range append(append([]string{}, timing.MoveReasons...), "left_configuration") {
		var d Decisions
		d.AddTiming("step_down", TimingStepDown, reason)
		if len(d.Evaluations) != 1 || d.Evaluations[0].Cause != reason {
			t.Errorf("%q kept as %+v", reason, d.Evaluations)
		}
	}
}
