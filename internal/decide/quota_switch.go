package decide

import (
	"cmp"
	"fmt"
	"math"
	"time"
)

type QuotaSwitch struct {
	WindowName       string
	Threshold        float64
	ReadingAvailable bool
	HighestUsed      float64
	ReadingAge       time.Duration
	MaxAge           time.Duration
	Stale            bool
	Window           string
}

func decideQuotaSwitch(in Input) (Decision, bool) {
	q := in.QuotaSwitch
	if math.IsNaN(q.Threshold) || math.IsInf(q.Threshold, 0) || q.Threshold <= 0 || q.Threshold > 1 {
		return Decision{}, false
	}
	if !q.ReadingAvailable || q.Stale {
		return Decision{}, false
	}
	if q.MaxAge <= 0 || q.ReadingAge < 0 || q.ReadingAge > q.MaxAge {
		return Decision{}, false
	}
	if math.IsNaN(q.HighestUsed) || math.IsInf(q.HighestUsed, 0) || q.HighestUsed < 0 || q.HighestUsed > 1 {
		return Decision{}, false
	}
	if q.HighestUsed < q.Threshold {
		return Decision{}, false
	}
	if in.RefusalStreak > 0 || Declined(in.Obs.ErrorClass) {
		return Decision{}, false
	}
	if !in.Failover.Available {
		return Decision{}, false
	}
	if in.HandoffDeferred {
		return none(HandoffDeferredReason), true
	}
	reason := fmt.Sprintf("quota usage %.0f%% reached switch_at %.0f%%", q.HighestUsed*100, q.Threshold*100)
	if q.Window != "" {
		reason = fmt.Sprintf("quota window %s usage %.0f%% reached switch_at %.0f%%", cmp.Or(q.WindowName, q.Window), q.HighestUsed*100, q.Threshold*100)
	}
	return Decision{Action: Handoff, QuotaSwitch: true, Reason: reason}, true
}
