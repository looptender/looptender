package incident

import (
	"testing"

	"github.com/looptender/looptender/internal/timing"
)

func TestTimingMoveReasonsAreKept(t *testing.T) {
	for _, reason := range append(append([]string{}, timing.MoveReasons...), "left_configuration") {
		var d Decisions
		d.AddTiming("step_down", TimingStepDown, reason)
		if len(d.Evaluations) != 1 || d.Evaluations[0].Cause != reason {
			t.Errorf("%q kept as %+v", reason, d.Evaluations)
		}
	}
}
