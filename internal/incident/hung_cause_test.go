package incident

import (
	"testing"

	"github.com/looptender/looptender/internal/decide"
)

func TestHungTurnCauses(t *testing.T) {
	for reason, want := range map[string]string{
		decide.QueueDeferredReason: "nudge_queued_input",
		"no progress after 3 nudge intervals (2 skipped because input was queued)":                                    "stall_limit_queued_input",
		"no progress after 3 nudge intervals (1 skipped because input was queued) (1" + decide.HeldNudgesClause + ")": "stall_limit_queued_input",
		decide.HungTurnNudgeReason: "nudge_held",
		decide.HungTurnReason:      "hung_wait",
		"no progress after 3 nudges (3" + decide.HeldNudgesClause + "); " + decide.HungTurnHoldReason: "stall_limit_held",
		"no progress after 3 nudges (1" + decide.HeldNudgesClause + ")":                               "stall_limit_held",
		"no progress after 3 nudges": "stall_limit",
	} {
		if got := Cause(reason); got != want || cleanCause(got) != want {
			t.Errorf("%q: %s", reason, got)
		}
	}
}
