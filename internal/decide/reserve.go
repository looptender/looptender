package decide

import (
	"cmp"
	"fmt"
	"math"
	"time"
)

const (
	MaxPersonalReservePercent        = 50
	PersonalReserveStepPercent       = 5
	PersonalReserveHysteresisPercent = 5
	MaxPersonalReserve               = 0.50
	PersonalReserveHysteresis        = 0.05
	reserveEpsilon                   = 1e-9
)

func ValidPersonalReservePercent(pct int) bool {
	return pct >= 0 && pct <= MaxPersonalReservePercent && pct%PersonalReserveStepPercent == 0
}

type ReserveWindow struct {
	Key      string
	Used     float64
	ResetsAt *time.Time
}

type ReserveEvaluation struct {
	ReadingAvailable      bool
	Stale                 bool
	Breached              bool
	ClearWithHysteresis   bool
	MostConstrainedWindow string
	HighestUsed           float64
	ReadingAge            time.Duration
	LatestReset           *time.Time
}

func EvaluateReserveWindows(windows []ReserveWindow, reserve float64, readingAt, now time.Time, maxAge time.Duration) ReserveEvaluation {
	if math.IsNaN(reserve) || math.IsInf(reserve, 0) || reserve <= 0 || reserve > MaxPersonalReserve {
		return ReserveEvaluation{ClearWithHysteresis: true}
	}
	if readingAt.IsZero() || len(windows) == 0 {
		return ReserveEvaluation{}
	}
	age := now.Sub(readingAt)
	eval := ReserveEvaluation{
		ReadingAvailable: true,
		ReadingAge:       age,
	}
	if maxAge <= 0 || age < 0 || age > maxAge {
		eval.Stale = true
		return eval
	}
	threshold := 1.0 - reserve
	hysteresisThreshold := 1.0 - reserve - PersonalReserveHysteresis
	activeWindows := 0
	var highest float64
	var winKey string
	var latestReset *time.Time
	breached := false
	clearHysteresis := true
	for _, w := range windows {
		if w.ResetsAt != nil && !w.ResetsAt.After(now) {
			continue
		}
		if math.IsNaN(w.Used) || math.IsInf(w.Used, 0) || w.Used < 0 || w.Used > 1 {
			continue
		}
		activeWindows++
		if activeWindows == 1 || w.Used > highest {
			highest = w.Used
			winKey = w.Key
		}
		if w.Used+reserveEpsilon >= threshold {
			breached = true
			if w.ResetsAt != nil && (latestReset == nil || w.ResetsAt.After(*latestReset)) {
				rt := *w.ResetsAt
				latestReset = &rt
			}
		}
		if w.Used > hysteresisThreshold+reserveEpsilon {
			clearHysteresis = false
		}
	}
	if activeWindows == 0 {
		eval.Stale = true
		return eval
	}
	eval.MostConstrainedWindow = winKey
	eval.HighestUsed = highest
	eval.Breached = breached
	eval.ClearWithHysteresis = clearHysteresis
	eval.LatestReset = latestReset
	return eval
}

type PersonalReserve struct {
	WindowName        string
	Reserve           float64
	ReadingAvailable  bool
	HighestUsed       float64
	ReadingAge        time.Duration
	MaxAge            time.Duration
	Stale             bool
	Window            string
	TimingStepDownDue bool
}

func decideReserveSwitch(in Input) (Decision, bool) {
	r := in.PersonalReserve
	if math.IsNaN(r.Reserve) || math.IsInf(r.Reserve, 0) || r.Reserve <= 0 || r.Reserve > MaxPersonalReserve {
		return Decision{}, false
	}
	if !r.ReadingAvailable || r.Stale {
		return Decision{}, false
	}
	if r.MaxAge <= 0 || r.ReadingAge < 0 || r.ReadingAge > r.MaxAge {
		return Decision{}, false
	}
	if math.IsNaN(r.HighestUsed) || math.IsInf(r.HighestUsed, 0) || r.HighestUsed < 0 || r.HighestUsed > 1 {
		return Decision{}, false
	}
	if r.HighestUsed+reserveEpsilon < 1.0-r.Reserve {
		return Decision{}, false
	}
	if in.Obs.ActiveChildren > 0 {
		return Decision{}, false
	}
	if in.RefusalStreak > 0 || Declined(in.Obs.ErrorClass) {
		return Decision{}, false
	}
	if r.TimingStepDownDue {
		return Decision{}, false
	}
	if !in.Failover.Available {
		return Decision{}, false
	}
	if in.HandoffDeferred {
		return none(HandoffDeferredReason), true
	}
	reason := fmt.Sprintf("personal reserve %.0f%% reached (usage %.0f%%)", r.Reserve*100, r.HighestUsed*100)
	if r.Window != "" {
		reason = fmt.Sprintf("personal reserve %.0f%% reached on %s (usage %.0f%%)", r.Reserve*100, cmp.Or(r.WindowName, r.Window), r.HighestUsed*100)
	}
	return Decision{Action: Handoff, ReserveSwitch: true, Reason: reason}, true
}

type ReturnReserve struct {
	Reserve          float64
	ReadingAvailable bool
	Stale            bool
	HighestUsed      float64
	ReadingAt        time.Time
	ReadingAge       time.Duration
	MaxAge           time.Duration
}

func ReserveBlocksReturn(rr ReturnReserve) bool {
	if math.IsNaN(rr.Reserve) || math.IsInf(rr.Reserve, 0) || rr.Reserve <= 0 || rr.Reserve > MaxPersonalReserve {
		return false
	}
	if !rr.ReadingAvailable || rr.Stale {
		return false
	}
	if rr.MaxAge <= 0 || rr.ReadingAge < 0 || rr.ReadingAge > rr.MaxAge {
		return false
	}
	if math.IsNaN(rr.HighestUsed) || math.IsInf(rr.HighestUsed, 0) || rr.HighestUsed < 0 || rr.HighestUsed > 1 {
		return false
	}
	return rr.HighestUsed > 1.0-rr.Reserve-PersonalReserveHysteresis+reserveEpsilon
}

func reserveClearedAfterLeft(rr ReturnReserve, leftAt time.Time) bool {
	if math.IsNaN(rr.Reserve) || math.IsInf(rr.Reserve, 0) || rr.Reserve <= 0 || rr.Reserve > MaxPersonalReserve {
		return false
	}
	if !rr.ReadingAvailable || rr.Stale {
		return false
	}
	if rr.MaxAge <= 0 || rr.ReadingAge < 0 || rr.ReadingAge > rr.MaxAge {
		return false
	}
	if math.IsNaN(rr.HighestUsed) || math.IsInf(rr.HighestUsed, 0) || rr.HighestUsed < 0 || rr.HighestUsed > 1 {
		return false
	}
	if leftAt.IsZero() || !rr.ReadingAt.After(leftAt) {
		return false
	}
	return rr.HighestUsed <= 1.0-rr.Reserve-PersonalReserveHysteresis+reserveEpsilon
}
