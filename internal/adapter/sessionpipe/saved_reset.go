package sessionpipe

import (
	"time"

	"github.com/looptender/looptender/internal/config"
)

func SavedReset(target config.Sessionpipe, dir string, now time.Time) (resetsAt time.Time, passed bool) {
	if target.LimitsFile == "" {
		return time.Time{}, false
	}
	a := New(target, dir)
	a.CheckAt(now)
	s := a.loadLimits()
	if resetsAt, _ = s.spent(now); !resetsAt.IsZero() {
		return resetsAt, false
	}
	for _, w := range s.Windows {
		if w.UsedPercent >= 100 && !w.ResetsAt.IsZero() && !w.ResetsAt.After(now) && w.ResetsAt.After(s.ErrorAt) {
			return time.Time{}, true
		}
	}
	return time.Time{}, false
}
