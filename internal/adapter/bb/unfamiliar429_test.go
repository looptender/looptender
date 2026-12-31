package bb

import (
	"context"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/decide"
)

func TestAnUnfamiliarCodeWith429NeedsASecondSignInBB(t *testing.T) {
	reset := now.Add(3 * time.Hour)
	for name, c := range map[string]struct {
		log  string
		want decide.ErrorClass
	}{
		"a rate-limit category with an empty code": {providerError("rate-limit", 429, "", nil), decide.ErrRateLimit},
		"a rate-limit category with a new code":    {providerError("rate-limit", 429, "example_new_code", nil), decide.ErrRateLimit},
		"no category and no code":                  {providerError("unknown", 429, "", nil), decide.ErrRateLimit},
		"no category and a new code":               {providerError("unknown", 429, "example_new_code", nil), decide.ErrUnknown},
		"a budget category":                        {providerError("budget-exceeded", 429, "", nil), decide.ErrUnknown},
		"a new code and a blocked window":          {rateLimitsEvent("blocked", reset) + "," + providerError("unknown", 429, "example_new_code", nil), decide.ErrRateLimit},
		"a new code and an open window":            {rateLimitsEvent("allowed", reset) + "," + providerError("unknown", 429, "example_new_code", nil), decide.ErrUnknown},
	} {
		a, _ := newFake(`{"thread":{"status":"error"}}`, "["+turnStarted+","+c.log+"]", false)
		if obs, err := a.Observe(context.Background()); err != nil || obs.State != decide.Error || obs.ErrorClass != c.want {
			t.Errorf("loop, %s: %s %v", name, obs.ErrorClass, err)
		}
		lane, w := newLane(t)
		w.log = "[" + turnStarted + "," + c.log + "]"
		if f := lane.InspectLane(context.Background(), laneID); f.Class != c.want {
			t.Errorf("lane, %s: %+v", name, f)
		}
	}
}
