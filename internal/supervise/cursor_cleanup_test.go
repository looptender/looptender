package supervise

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

// The runner fixtures prove real Start/delivery with this ordinary cleanup
// outcome. Here the actual supervisor reader must retain receipt/caps/spacing.
func TestCursorCleanupFailureRetainsSpentAttempt(t *testing.T) {
	for _, message := range []string{"cursor: turn started; coordination cleanup could not be fully verified", "cursor: launch outcome is unknown; coordination cleanup could not be fully verified"} {
		t.Run(message, func(t *testing.T) {
			w := newWorld(t, true, false)
			w.cfg.Loop.Limits.MaxSends = 10
			p := w.primary(decide.Observation{State: decide.Idle})
			p.sendErr = errors.New(message)
			res, e := Tick(context.Background(), w.cfg, w.opts(t0))
			if e == nil || !res.Recorded || len(p.sent) != 1 {
				t.Fatal("cleanup was hidden", res, e)
			}
			used, e := state.LoadSends(w.dir)
			if e != nil || used != 1 {
				t.Fatal("attempt refunded", used, e)
			}
			st, e := state.Load(w.dir)
			if e != nil || st.LastPromptSend == nil || st.LastPromptSend.Outcome != "adapter_error" || !st.LastSendAttemptAt.Equal(t0) || st.FailedChecks != 1 || st.StartRefused != nil {
				t.Fatal("dishonest receipt", st, e)
			}
			if !strings.Contains(w.reportTypes(), "error") {
				t.Fatal("cleanup not reported")
			}
			p.obs = decide.Observation{State: decide.Active}
			p.sendErr = nil
			if _, e := Tick(context.Background(), w.cfg, w.opts(t0.Add(time.Second))); e != nil || len(p.sent) != 1 {
				t.Fatal("cleanup replayed", e)
			}
			used, _ = state.LoadSends(w.dir)
			if used != 1 {
				t.Fatal("spent attempt changed", used)
			}
		})
	}
}
