package usageburn

import (
	"math"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/accounts"
)

const week = 7 * 24 * time.Hour

type Reading struct {
	Bucket      string
	UsedPercent float64
	ResetsAt    time.Time
}

func Weekly(v accounts.QuotaView) (Reading, bool) {
	if v.State != "reported" {
		return Reading{}, false
	}
	if d := v.Details; d != nil {
		for _, b := range d.Buckets {
			if strings.HasPrefix(b.Key, "seven_day_") {
				continue
			}
			for _, w := range b.Windows {
				if w.DurationMinutes != nil && *w.DurationMinutes == int64(week/time.Minute) && w.ResetsAt != nil {
					return Reading{Bucket: b.Key, UsedPercent: w.UsedPercent, ResetsAt: w.ResetsAt.UTC()}, true
				}
			}
		}
		return Reading{}, false
	}
	for _, w := range v.Windows {
		if w.DurationMinutes != nil && *w.DurationMinutes == int64(week/time.Minute) && w.ResetsAt != nil {
			return Reading{Bucket: w.Name, UsedPercent: float64(w.UsedPercent), ResetsAt: w.ResetsAt.UTC()}, true
		}
	}
	return Reading{}, false
}

type Projection struct {
	PercentPerHour float64
	ExhaustsAt     time.Time
	BeforeReset    bool
}

const MinElapsed = 12 * time.Hour

func Project(r Reading, now time.Time) (Projection, bool) {
	start := r.ResetsAt.Add(-week)
	elapsed := now.Sub(start)
	if elapsed < MinElapsed || !now.Before(r.ResetsAt) || r.UsedPercent <= 0 || r.UsedPercent > 100 || math.IsNaN(r.UsedPercent) {
		return Projection{}, false
	}
	rate := r.UsedPercent / elapsed.Hours()
	left := time.Duration(math.MaxInt64)
	if nanos := (100 - r.UsedPercent) / rate * float64(time.Hour); nanos < math.MaxInt64 {
		left = time.Duration(nanos)
	}
	at := now.Add(left).UTC().Truncate(time.Minute)
	return Projection{PercentPerHour: rate, ExhaustsAt: at, BeforeReset: at.Before(r.ResetsAt)}, true
}

func Hours(exhaustsAt, now time.Time) int {
	return max(1, int(math.Round(exhaustsAt.Sub(now).Hours())))
}
