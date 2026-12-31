package supervise

import (
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

func TestAStepLeftAtALimitRestsWhenItsCheckCannotSeeLimits(t *testing.T) {
	for kind, rests := range map[string]bool{"command": true, "claude": false} {
		t.Run(kind, func(t *testing.T) {
			w, _ := declinedWorld(t, decide.ErrRateLimit)
			for i := range w.cfg.FallbackSet.Candidates {
				if c := &w.cfg.FallbackSet.Candidates[i]; c.ID == "claude-other" {
					c.Probe.Kind = kind
				}
			}
			w.cfg.Loop.SwitchBack.RetryEvery.Duration = config.DefaultSwitchBackRetry
			st, err := state.Load(w.dir)
			if err != nil {
				t.Fatal(err)
			}
			st.NoteLeftRoute("claude-other", t0.Add(-5*time.Minute), time.Time{})
			if err := state.Save(w.dir, st); err != nil {
				t.Fatal(err)
			}
			res := runTick(t, w, t0)
			want := "claude-other"
			if rests {
				want = "codex-main"
			}
			if res.Handoff == nil || res.Handoff.To != want || strings.Contains(strings.Join(res.Handoff.Skipped, " "), decide.StepRestingReason) != rests {
				t.Fatalf("%+v", res.Handoff)
			}
		})
	}
}
