package incident

import (
	"testing"

	"github.com/looptender/looptender/internal/decide"
)

func TestIdleSpacedCauseReadsBothWordings(t *testing.T) {
	for _, reason := range []string{decide.IdleSpacedReason, decide.EarlierIdleSpacedReason} {
		if got := Cause(reason); got != "idle_unchanged" {
			t.Errorf("%q: %s", reason, got)
		}
	}
}
