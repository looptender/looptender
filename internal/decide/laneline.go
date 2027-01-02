package decide

import "time"

const (
	LanesLineQuiet      = 30 * time.Minute
	LanesLineMaxMinutes = 7 * 24 * 60
)

type LaneUse struct {
	Slots        int
	Working      int
	Verified     bool
	NoneFor      time.Duration
	OrdinaryWake bool
	NoticeOnly   bool
	AfterRefusal bool
	PersonReply  bool
	AtDailyCap   bool
	LaneLimited  bool
	UsageWarned  bool
	Overloaded   bool
}

type LanesLine struct {
	Slots   int
	Minutes int
}

func OrdinaryWake(d Decision) bool {
	return OrdinaryIdleWake(d) || LimitResetWake(d) || d.Action == Wake && d.LaneSettledWake && d.Reason == LaneSettledWakeReason
}

func LanesLineDue(u LaneUse) (LanesLine, bool) {
	due := u.Slots > 0 && u.Verified && u.Working == 0 && u.NoneFor >= LanesLineQuiet &&
		u.OrdinaryWake && !u.NoticeOnly && !u.AfterRefusal && !u.PersonReply &&
		!u.AtDailyCap && !u.LaneLimited && !u.UsageWarned && !u.Overloaded
	if !due {
		return LanesLine{}, false
	}
	return LanesLine{Slots: u.Slots, Minutes: int(min(u.NoneFor/time.Minute, LanesLineMaxMinutes))}, true
}
