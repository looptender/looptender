package decide

import (
	"cmp"
	"fmt"
	"math"
	"time"
)

type QuotaHold struct {
	WindowName       string
	Threshold        float64
	Window           string
	ReadingAvailable bool
	Used             float64
	ReadingAge       time.Duration
	MaxAge           time.Duration
	Stale            bool
	MatchedWindow    string
}

func decideQuotaHold(in Input) (Decision, bool) {
	h := in.HoldAt
	if math.IsNaN(h.Threshold) || math.IsInf(h.Threshold, 0) || h.Threshold <= 0 || h.Threshold > 1 {
		return Decision{}, false
	}
	if !h.ReadingAvailable || h.Stale {
		return Decision{}, false
	}
	if h.MaxAge <= 0 || h.ReadingAge < 0 || h.ReadingAge > h.MaxAge {
		return Decision{}, false
	}
	if math.IsNaN(h.Used) || math.IsInf(h.Used, 0) || h.Used < 0 || h.Used > 1 {
		return Decision{}, false
	}
	if h.Used < h.Threshold {
		return Decision{}, false
	}
	if in.Control.Stop || in.Control.Paused || !in.Control.Enabled || in.Control.Completed || in.Control.AwaitingUser {
		return Decision{}, false
	}
	if in.Obs.State != Idle {
		return Decision{}, false
	}
	if in.RefusalStreak > 0 || Declined(in.Obs.ErrorClass) {
		return Decision{}, false
	}
	if in.Failover.Available {
		return Decision{}, false
	}
	win := cmp.Or(h.WindowName, h.MatchedWindow, h.Window)
	reason := fmt.Sprintf("quota usage %.0f%% reached hold_at %.0f%% with no available fallback", h.Used*100, h.Threshold*100)
	if win != "" {
		reason = fmt.Sprintf("quota window %s usage %.0f%% reached hold_at %.0f%% with no available fallback", win, h.Used*100, h.Threshold*100)
	}
	return Decision{Action: AwaitUser, Reason: reason}, true
}
