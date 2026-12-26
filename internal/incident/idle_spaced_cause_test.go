package incident

import (
	"testing"

	"github.com/looptender/looptender/internal/decide"
)

func TestIdleCausesReadBothWordings(t *testing.T) {
	for reason, want := range map[string]string{
		decide.IdleSpacedReason: "idle_unchanged",
		"idle; previous idle wakes changed nothing looptender can see; next idle wake spaced": "idle_unchanged",
		"3" + decide.IdleHoldReason: "idle_unchanged_hold",
		"3 idle wake(s) in a row changed nothing looptender watches (loop.progress.idle_spacing.hold_after); inspect the work, then resume: the session is woken again and the count starts over": "idle_unchanged_hold",
	} {
		if got := Cause(reason); got != want {
			t.Errorf("%q: %s", reason, got)
		}
	}
}
