package supervise

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
)

// loop.context_window.propose_handoff_at_tokens is shown by status only. A
// check decides, sends, reads and saves exactly the same with it set or
// unset, on an estimated reading above the threshold, as BB marks a Claude
// thread's readings.
func TestHandoffThresholdChangesNoCheck(t *testing.T) {
	steps := []decide.Observation{
		{State: decide.Idle},
		{State: decide.Active},
		{State: decide.Idle},
		{State: decide.Error, ErrorClass: decide.ErrUnknown},
		{State: decide.Error, ErrorClass: decide.ErrRateLimit},
		{State: decide.Idle},
	}
	run := func(cw *config.ContextWindow) string {
		w := newWorld(t, true, false)
		w.cfg.Loop.Progress.Repositories = []string{"/fictional/repo"}
		w.cfg.Loop.ContextWindow = cw
		p := w.primary(decide.Observation{})
		a := &contextFake{fakeAdapter: p, reading: adapter.ContextReading{UsedTokens: 360_000, WindowTokens: 1_000_000, Estimated: true}}
		var results []Result
		for i, obs := range steps {
			p.obs = obs
			o := w.opts(t0.Add(time.Duration(i) * 40 * time.Minute))
			o.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return a, nil }
			o.Fingerprint = func([]string) (string, error) { return "unchanged", nil }
			res, err := Tick(context.Background(), w.cfg, o)
			if err != nil {
				t.Fatalf("step %d: %v", i, err)
			}
			res.At = time.Time{}
			results = append(results, res)
		}
		st := loadState(t, w)
		st.CheckFinishedAt = time.Time{} // wall time
		if st.Context == nil || st.Context.Latest.UsedTokens < 350_000 {
			t.Fatal("no reading above the threshold was recorded, so the comparison proves nothing")
		}
		b, _ := json.Marshal(results)
		s, _ := json.Marshal(st)
		return string(b) + "\n" + string(s) + "\n" + jsonString(p.sent) + "\n" + jsonString(a.calls)
	}
	unset := run(nil)
	for _, n := range []int64{20_000, 350_000, 100_000_000} {
		v := config.Tokens(n)
		if got := run(&config.ContextWindow{ProposeHandoffAtTokens: &v}); got != unset {
			t.Errorf("propose_handoff_at_tokens %d: the checks differ\nunset: %s\n  set: %s", n, unset, got)
		}
	}
}
