package state

import (
	"slices"
	"strings"
	"time"
)

const (
	MinOverdue      = 15 * time.Minute
	OverdueFactor   = 3
	CadenceMinGaps  = 3
	FallbackOverdue = 24 * time.Hour
	ScheduleWindow  = 5
)

type ScheduleInput struct {
	DaemonInterval                                       time.Duration
	Enabled, Held, StopRequested                         bool
	ControlChangedAt                                     time.Time
	InWindow                                             func(from, to time.Time) time.Duration
	WindowID                                             string
	DaemonStartedAt, DaemonLastPassAt, DaemonNextCheckAt time.Time
	DaemonLastPassStartedAt                              time.Time
	TurnedAwayAt                                         time.Time
}

type Schedule struct {
	Overdue           bool
	NotJudged         string
	Basis             string
	GapsSeen          int
	LastCheckAt, From time.Time
	For               time.Duration
	Usual, Threshold  time.Duration
	Slept             bool
	NotRecorded       bool
	Blocked           bool
	StartedBy         *Routine
	Recent            time.Duration
}

type Gap struct {
	From        time.Time     `json:"from"`
	To          time.Time     `json:"to"`
	For         time.Duration `json:"forNs"`
	Usual       time.Duration `json:"usualNs,omitempty"`
	Threshold   time.Duration `json:"thresholdNs,omitempty"`
	Windowed    bool          `json:"windowed,omitempty"`
	StartedBy   *Routine      `json:"startedBy,omitempty"`
	Blocked     bool          `json:"blocked,omitempty"`
	NotRecorded bool          `json:"notRecorded,omitempty"`
}

func ScheduleOf(f File, in ScheduleInput, now time.Time) Schedule {
	gaps := f.ScheduleGaps
	if f.ScheduleWindowID != in.WindowID {
		gaps = nil
	}
	s := Schedule{LastCheckAt: f.CheckedAt, From: f.CheckedAt, StartedBy: f.StartedBy, GapsSeen: len(gaps)}
	if len(gaps) >= CadenceMinGaps {
		s.Recent = usualGap(gaps)
	}
	if in.ControlChangedAt.After(s.From) && !in.ControlChangedAt.After(now) {
		s.From = in.ControlChangedAt
	}
	switch {
	case !in.Enabled:
		s.NotJudged = "disabled"
		return s
	case in.Held, in.StopRequested && f.StopRequestedSent:
		s.NotJudged = "held"
		return s
	case f.CheckedAt.IsZero():
		return neverChecked(s, in, now)
	}
	s.For = gapLength(in, s.From, now)
	if s.GapsSeen < CadenceMinGaps {
		s.Basis, s.Threshold = "fallback", max(FallbackOverdue, OverdueFactor*in.DaemonInterval)
	} else {
		s.Basis, s.Usual = "usual", max(in.DaemonInterval, usualGap(gaps))
		s.Threshold = max(MinOverdue, OverdueFactor*s.Usual)
	}
	finished := f.CheckedAt
	if f.CheckFinishedAt.After(finished) {
		finished = f.CheckFinishedAt
	}
	after := func(at time.Time) bool { return at.After(finished.Add(passSlack)) && !at.After(now) }
	s.Blocked = after(in.TurnedAwayAt)
	daemon := !in.DaemonStartedAt.IsZero() && !in.DaemonStartedAt.After(f.CheckedAt)
	switch {
	case !in.DaemonLastPassStartedAt.IsZero():
		s.NotRecorded = in.DaemonLastPassStartedAt.After(finished) && !in.DaemonLastPassStartedAt.After(now)
	case daemon && !in.DaemonLastPassAt.IsZero():
		s.NotRecorded = after(in.DaemonLastPassAt)
	case daemon && !in.DaemonNextCheckAt.IsZero() && in.DaemonInterval > 0:
		s.NotRecorded = after(in.DaemonNextCheckAt.Add(-in.DaemonInterval))
	}
	s.NotRecorded = s.NotRecorded && !s.Blocked
	s.Slept = daemon && !s.Blocked && !s.NotRecorded
	s.Overdue = !s.Slept && s.For > s.Threshold
	return s
}

const NeverCheckedOverdue = MinOverdue

func neverChecked(s Schedule, in ScheduleInput, now time.Time) Schedule {
	if in.ControlChangedAt.IsZero() || in.ControlChangedAt.After(now) {
		s.NotJudged = "never_checked"
		return s
	}
	s.Basis, s.From = "never_checked", in.ControlChangedAt
	s.For = gapLength(in, s.From, now)
	s.Threshold = max(NeverCheckedOverdue, OverdueFactor*in.DaemonInterval)
	if !in.DaemonStartedAt.IsZero() {
		passed := in.DaemonLastPassStartedAt
		if passed.IsZero() {
			passed = in.DaemonLastPassAt
		}
		s.NotRecorded = !passed.IsZero() && !passed.After(now)
		if !s.NotRecorded {
			return s
		}
	}
	s.Overdue = s.For > s.Threshold
	return s
}

func NoteScheduleGap(f *File, in ScheduleInput, now time.Time) {
	if f.ScheduleWindowID != in.WindowID {
		f.ScheduleGaps, f.ScheduleWindowID = nil, in.WindowID
	}
	if f.CheckedAt.IsZero() || !now.After(f.CheckedAt) {
		return
	}
	from := f.CheckedAt
	if in.ControlChangedAt.After(from) && in.ControlChangedAt.Before(now) {
		from = in.ControlChangedAt
	}
	raw := now.Sub(from)
	if in.InWindow != nil && in.InWindow(from, now) < raw {
		return
	}
	gaps := append(f.ScheduleGaps, raw)
	f.ScheduleGaps = gaps[max(0, len(gaps)-ScheduleWindow):]
}

const passSlack = time.Minute

func usualGap(gaps []time.Duration) time.Duration {
	sorted := slices.Clone(gaps)
	slices.Sort(sorted)
	if len(sorted) < 2 {
		return 0
	}
	return sorted[len(sorted)-2]
}

func gapLength(in ScheduleInput, from, to time.Time) time.Duration {
	if !to.After(from) {
		return 0
	}
	if in.InWindow != nil {
		return in.InWindow(from, to)
	}
	return to.Sub(from)
}

func ShortDuration(d time.Duration) string {
	d = d.Truncate(time.Minute)
	if d < time.Minute {
		return "under a minute"
	}
	out := d.String()
	for _, z := range []string{"m0s", "h0m"} {
		if strings.HasSuffix(out, z) {
			out = strings.TrimSuffix(out, z[1:])
		}
	}
	return out
}

type Routine struct {
	Source  string `json:"source"`
	Routine string `json:"routine"`
}

const RoutineBBAutomation = "bb-automation"
