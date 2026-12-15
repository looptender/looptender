package supervise

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/gittest"
)

func TestAPartialCloneStaysReadableAcrossTheProgressTimeout(t *testing.T) {
	for _, tc := range []struct {
		name    string
		state   decide.State
		timeout time.Duration
	}{
		{"idle, no-progress timeout", decide.Idle, time.Hour},
		{"active, stall nudges", decide.Active, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := gittest.PartialCloneNeedingABlob(t)
			w := newWorld(t, true, false)
			w.primary(decide.Observation{State: tc.state})
			w.cfg.Loop.Progress.Repositories = []string{repo}
			w.cfg.Loop.Progress.MaxNudges = 1
			w.cfg.Loop.Limits.NoProgressTimeout = config.Duration{Duration: tc.timeout}
			for i := 0; i <= 18; i++ {
				res, err := Tick(context.Background(), w.cfg, w.opts(t0.Add(time.Duration(i)*5*time.Minute)))
				if err != nil {
					t.Fatalf("tick %d: %v", i, err)
				}
				if len(res.UnreadWorktrees) != 0 || res.ProgressHoldDeferred || strings.Contains(res.Reason, "could not") {
					t.Fatalf("tick %d read the partial clone as unreadable: %+v", i, res)
				}
			}
		})
	}
}
