package timing

import (
	"fmt"
	"math"
	"time"

	"github.com/looptender/looptender/internal/allowance"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/probe"
)

const First = "primary"

const FreshForStepUp = time.Hour

const (
	Stay = "stay"
	Up   = "up"
	Down = "down"
	Back = "back"
)

const (
	RuleGate          = "gate"
	RuleReturnAtReset = "return_at_reset"
	RuleStepBackEarly = "step_back_early"
	RuleStepDown      = "step_down"
	RuleStepUp        = "step_up"
	RuleNothingDue    = "nothing_due"
)

const (
	NoSteps                = "no_steps"
	Held                   = "held"
	InError                = "in_error"
	OtherMove              = "other_move"
	TurnNotEnded           = "turn_not_ended"
	RefusalOrUnknown       = "refusal_or_unknown"
	OnFallbackByFailover   = "on_fallback_by_failover"
	Retargeted             = "retargeted"
	ModelSwitched          = "model_switched"
	NotOnStep              = "not_on_step"
	ResetPassed            = "reset_passed"
	RunsOutSinceStepUp     = "runs_out_since_step_up"
	IntoReserveSinceStepUp = "into_reserve_since_step_up"
	ProjectedOverDownAt    = "projected_over_down_at"
	ProjectedIntoReserve   = "projected_into_reserve"
	AtFloor                = "at_floor"
	NearResetUnused        = "near_reset_unused"
	AtCeiling              = "at_ceiling"
	AlreadySteppedUp       = "already_stepped_up"
	OtherWindowHigh        = "other_window_high"
	GaveUp                 = "gave_up"
	ReserveReached         = "reserve_reached"
	TooSoon                = "too_soon"
	NoReading              = "no_reading"
	ReadingTooOld          = "reading_too_old"
	ProjectedUnder         = "projected_under_down_at"
	CannotProject          = "cannot_project"
	NoNamedWindow          = "no_named_window"
	StepResting            = "step_resting"
)

var MoveReasons = []string{NearResetUnused, ProjectedOverDownAt, ProjectedIntoReserve, ResetPassed, RunsOutSinceStepUp, IntoReserveSinceStepUp}

type Move struct {
	At       time.Time
	From, To string
	Action   string
	Window   string
	ResetsAt time.Time
}

type Retarget struct {
	At       time.Time
	ResetsAt *time.Time
}

type Input struct {
	Now              time.Time
	Timing           config.Timing
	ProbeTTL         time.Duration
	Current          string
	MovedByFailover  bool
	Retarget         *Retarget
	ModelSwitch      bool
	LastMove         *Move
	LastStepUp       *Move
	GaveUp           *Move
	Usage            *probe.Usage
	History          *allowance.History
	Held             bool
	InError          bool
	OtherMove        bool
	TurnEnded        bool
	RefusalOrUnknown bool
	Resting          map[string]bool
}

type Decision struct {
	Action     string
	To         string
	Rule       string
	Reason     string
	Window     string
	ResetsAt   *time.Time
	Current    string
	ResetsIn   time.Duration
	Unused     float64
	ReadingAge time.Duration
	Projection *allowance.Projection
	SinceMove  time.Duration
	MinOnStep  time.Duration
	Reserve    float64
}

func Decide(in Input) Decision {
	t := timingConfig{in.Timing}
	d := Decision{Action: Stay, Current: in.Current, MinOnStep: t.MinOnStep.Duration, Reserve: t.Reserve}
	gate := func(reason string) Decision { d.Rule, d.Reason = RuleGate, reason; return d }
	switch {
	case len(t.Steps) == 0:
		return gate(NoSteps)
	case in.Held:
		return gate(Held)
	case in.InError:
		return gate(InError)
	case in.OtherMove:
		return gate(OtherMove)
	case in.RefusalOrUnknown:
		return gate(RefusalOrUnknown)
	case !in.TurnEnded:
		return gate(TurnNotEnded)
	case in.MovedByFailover:
		return gate(OnFallbackByFailover)
	case in.Retarget != nil && (in.Retarget.ResetsAt == nil || in.Now.Before(*in.Retarget.ResetsAt)):
		d.ResetsAt = in.Retarget.ResetsAt
		return gate(Retargeted)
	case in.ModelSwitch:
		return gate(ModelSwitched)
	case t.StepIndex(in.Current) < 0:
		return gate(NotOnStep)
	}
	cur := t.StepIndex(in.Current)
	m := in.LastMove
	if m != nil && m.To != in.Current {
		m = nil
	}
	if m != nil {
		d.SinceMove = in.Now.Sub(m.At)
	}
	tooSoon := m != nil && d.SinceMove < t.MinOnStep.Duration

	if m != nil && in.Current != First && !in.Now.Before(m.ResetsAt) {
		at := m.ResetsAt
		d.Rule, d.Reason, d.Action, d.To, d.Window, d.ResetsAt = RuleReturnAtReset, ResetPassed, Back, First, m.Window, &at
		return d
	}
	if m != nil && m.Action == Up {
		if p := in.project(m.Window, m.At); p != nil && (p.RunsOutAt != nil || p.UsedUpSince != nil || t.intoReserve(p.UsedAtReset)) {
			at := m.ResetsAt
			d.Rule, d.Window, d.ResetsAt, d.Projection = RuleStepBackEarly, m.Window, &at, p
			if tooSoon {
				d.Reason = TooSoon
				return d
			}
			d.Reason, d.Action, d.To = RunsOutSinceStepUp, Back, First
			if p.RunsOutAt == nil && p.UsedUpSince == nil {
				d.Reason = IntoReserveSinceStepUp
			}
			return d
		}
	}
	for _, key := range t.Windows {
		w := in.window(key)
		if w == nil || w.ResetsAt == nil || w.ResetsAt.Sub(in.Now) <= t.NearReset.Duration {
			continue
		}
		since := time.Time{}
		if m != nil {
			since = m.At
		}
		p := in.project(key, since)
		overDown := p != nil && p.UsedAtReset >= t.DownAt
		projReserve := p != nil && t.intoReserve(p.UsedAtReset)
		nowReserve := t.intoReserve(w.Used) && in.freshUsage()
		if !overDown && !projReserve && !nowReserve {
			continue
		}
		at := *w.ResetsAt
		d.Rule, d.Window, d.ResetsAt, d.Projection, d.ResetsIn = RuleStepDown, key, &at, p, at.Sub(in.Now)
		switch {
		case cur == 0:
			d.Reason = AtFloor
		case tooSoon:
			d.Reason = TooSoon
		case in.Resting[t.Steps[cur-1]]:
			d.Reason = StepResting
		case overDown:
			d.Reason, d.Action, d.To = ProjectedOverDownAt, Down, t.Steps[cur-1]
		default:
			d.Reason, d.Action, d.To = ProjectedIntoReserve, Down, t.Steps[cur-1]
		}
		return d
	}
	for _, key := range t.Windows {
		w := in.window(key)
		if w == nil || w.ResetsAt == nil || !w.ResetsAt.After(in.Now) || w.ResetsAt.Sub(in.Now) > t.NearReset.Duration {
			continue
		}
		age := in.Now.Sub(in.Usage.At)
		if age < 0 || age > FreshForStepUp || 1-w.Used < t.UnusedAtLeast {
			continue
		}
		at := *w.ResetsAt
		d.Rule, d.Window, d.ResetsAt, d.ResetsIn, d.Unused, d.ReadingAge = RuleStepUp, key, &at, at.Sub(in.Now), 1-w.Used, age
		ceiling := t.StepIndex(t.Ceiling)
		switch {
		case steppedUpFor(in.LastStepUp, key, at) || steppedUpFor(in.LastMove, key, at):
			d.Reason = AlreadySteppedUp
		case in.GaveUp != nil && in.GaveUp.To == t.Ceiling && in.GaveUp.Window == key && sameReset(in.GaveUp.ResetsAt, at):
			d.Reason = GaveUp
		case cur >= ceiling:
			d.Reason = AtCeiling
		case in.otherWindowHigh(key):
			d.Reason = OtherWindowHigh
		case in.reserveReached(key, w.Used, m):
			d.Reason = ReserveReached
		case tooSoon:
			d.Reason = TooSoon
		case in.Resting[t.Ceiling]:
			d.Reason = StepResting
		default:
			d.Reason, d.Action, d.To = NearResetUnused, Up, t.Ceiling
		}
		return d
	}
	d.Rule = RuleNothingDue
	if in.Usage == nil {
		d.Reason = NoReading
		return d
	}
	for _, key := range t.Windows {
		w := in.window(key)
		if w == nil {
			continue
		}
		d.Window, d.ReadingAge = key, in.Now.Sub(in.Usage.At)
		if w.ResetsAt != nil {
			at := *w.ResetsAt
			d.ResetsAt, d.ResetsIn = &at, at.Sub(in.Now)
			if at.After(in.Now) && at.Sub(in.Now) <= t.NearReset.Duration && d.ReadingAge > FreshForStepUp {
				d.Reason = ReadingTooOld
				return d
			}
		}
		since := time.Time{}
		if m != nil {
			since = m.At
		}
		if p := in.project(key, since); p != nil {
			d.Reason, d.Projection = ProjectedUnder, p
		} else {
			d.Reason = CannotProject
			pr := in.projection(key, since)
			d.Projection = &pr
		}
		return d
	}
	d.Reason = NoNamedWindow
	return d
}

func (in Input) window(key string) *probe.UsageWindow {
	if in.Usage == nil {
		return nil
	}
	for i := range in.Usage.Windows {
		if in.Usage.Windows[i].Key == key {
			return &in.Usage.Windows[i]
		}
	}
	return nil
}

func (in Input) projection(key string, since time.Time) allowance.Projection {
	w := in.window(key)
	if w == nil || w.ResetsAt == nil {
		return allowance.Projection{Reason: allowance.NoResetTime}
	}
	s := in.History.Find(key)
	if s == nil || !sameReset(s.ResetsAt, *w.ResetsAt) {
		return allowance.Projection{Reason: allowance.NoHistory}
	}
	kept := allowance.Series{Key: s.Key, ResetsAt: s.ResetsAt}
	for _, x := range s.Samples {
		if !x.At.Before(since) {
			kept.Samples = append(kept.Samples, x)
		}
	}
	return allowance.Project(&kept, in.Now, allowance.DisplayRules(in.ProbeTTL))
}

func (in Input) project(key string, since time.Time) *allowance.Projection {
	p := in.projection(key, since)
	if !p.Projected {
		return nil
	}
	return &p
}

func (in Input) freshUsage() bool {
	if in.Usage == nil || in.Usage.At.IsZero() {
		return false
	}
	maxAge := in.ProbeTTL
	if maxAge <= 0 {
		maxAge = config.DefaultProbeTTL
	}
	age := in.Now.Sub(in.Usage.At)
	return age >= 0 && age <= maxAge
}

const reserveEpsilon = 1e-9

func (t timingConfig) intoReserve(used float64) bool {
	return t.Reserve > 0 && used >= 1-t.Reserve-reserveEpsilon
}

type timingConfig struct{ config.Timing }

func (in Input) reserveReached(key string, used float64, m *Move) bool {
	t := timingConfig{in.Timing}
	if t.Reserve <= 0 {
		return false
	}
	if t.intoReserve(used) {
		return true
	}
	since := time.Time{}
	if m != nil {
		since = m.At
	}
	p := in.project(key, since)
	return p != nil && (p.RunsOutAt != nil || p.UsedUpSince != nil || t.intoReserve(p.UsedAtReset))
}

func (in Input) otherWindowHigh(key string) bool {
	t := timingConfig{in.Timing}
	for _, k := range in.Timing.Windows {
		if k == key {
			continue
		}
		w := in.window(k)
		if w == nil {
			continue
		}
		if w.Used >= in.Timing.DownAt || t.intoReserve(w.Used) {
			return true
		}
		if p := in.project(k, time.Time{}); p != nil && (p.UsedAtReset >= in.Timing.DownAt || t.intoReserve(p.UsedAtReset)) {
			return true
		}
	}
	return false
}

func steppedUpFor(m *Move, key string, at time.Time) bool {
	return m != nil && m.Action == Up && m.Window == key && sameReset(m.ResetsAt, at)
}

func sameReset(a, b time.Time) bool {
	d := a.Sub(b)
	return d <= allowance.SameReset && d >= -allowance.SameReset
}

func (d Decision) Text(duration func(time.Duration) string) string {
	pct := func(f float64) int { return int(math.Floor(f*100 + 1e-9)) }
	switch d.Reason {
	case NearResetUnused:
		return fmt.Sprintf("step up to %s: the %s allowance resets in %s with %d%% unused (reading %s old)", d.To, d.Window, duration(d.ResetsIn), pct(d.Unused), duration(d.ReadingAge))
	case ProjectedOverDownAt:
		return fmt.Sprintf("step down to %s: %s", d.To, d.projectionWords(duration))
	case ResetPassed:
		return fmt.Sprintf("return to %s: the %s window the step was for has reset", d.To, d.Window)
	case IntoReserveSinceStepUp:
		return fmt.Sprintf("return to %s: the readings since stepping up show %s reaching into the %s reserve before it resets", d.To, d.Window, config.ReservePercent(d.Reserve))
	case ProjectedIntoReserve:
		return fmt.Sprintf("step down to %s: %s, into the %s reserve", d.To, d.projectionWords(duration), config.ReservePercent(d.Reserve))
	case ReserveReached:
		return fmt.Sprintf("stay: the %s allowance resets in %s with %d%% unused, but stepping up would spend the %s reserve", d.Window, duration(d.ResetsIn), pct(d.Unused), config.ReservePercent(d.Reserve))
	case RunsOutSinceStepUp:
		return fmt.Sprintf("return to %s: the readings since stepping up show %s running out before it resets", d.To, d.Window)
	case NoSteps:
		return "stay: no steps are configured, so timing only collects readings"
	case Held:
		return "stay: the loop is held"
	case InError:
		return "stay: the session is in error; the error rules decide"
	case OtherMove:
		return "stay: another move was decided in this check"
	case RefusalOrUnknown:
		return "stay: the session's last observed state is unknown"
	case TurnNotEnded:
		return "stay: a turn is running; timing acts only at a turn boundary"
	case OnFallbackByFailover:
		return fmt.Sprintf("stay: the loop is on %s because the failover rules moved it there; timing does not move it off", d.Current)
	case Retargeted:
		return fmt.Sprintf("stay: a person moved the loop to %s; timing waits until the window resets", d.Current)
	case ModelSwitched:
		return fmt.Sprintf("stay: a person set a model for a while on %s; timing waits until that switch ends", d.Current)
	case NotOnStep:
		return fmt.Sprintf("stay: the loop is on %s, which is not one of the steps", d.Current)
	case AtFloor:
		return fmt.Sprintf("stay at %s, the cheapest step, although %s", d.Current, d.projectionWords(duration))
	case AtCeiling:
		return fmt.Sprintf("stay at %s, the ceiling, although the %s allowance resets in %s with %d%% unused", d.Current, d.Window, duration(d.ResetsIn), pct(d.Unused))
	case AlreadySteppedUp:
		return fmt.Sprintf("stay: timing already stepped up for this %s window", d.Window)
	case GaveUp:
		return fmt.Sprintf("stay: timing stopped trying to step up for this %s window after repeated failures", d.Window)
	case OtherWindowHigh:
		return fmt.Sprintf("stay: the %s allowance resets in %s with %d%% unused, but another named window is at or projected near its limit", d.Window, duration(d.ResetsIn), pct(d.Unused))
	case TooSoon:
		return fmt.Sprintf("stay: the last timing move was %s ago, under the %s each step is kept", duration(d.SinceMove), duration(d.MinOnStep))
	case StepResting:
		return fmt.Sprintf("stay on %s: the step timing would move to was left at a limit a short time ago", d.Current)
	case NoReading:
		return "stay: no usage reading of the first route's account is recorded"
	case ReadingTooOld:
		return fmt.Sprintf("stay: the %s allowance resets in %s, but the newest reading is %s old, older than %s", d.Window, duration(d.ResetsIn), duration(d.ReadingAge), duration(FreshForStepUp))
	case ProjectedUnder:
		return fmt.Sprintf("stay: %s", d.projectionWords(duration))
	case CannotProject:
		reason := "the readings cannot say"
		if d.Projection != nil {
			if w, ok := projectionWhy[d.Projection.Reason]; ok {
				reason = w
			}
		}
		return fmt.Sprintf("stay: %s cannot be projected: %s", d.Window, reason)
	case NoNamedWindow:
		return "stay: the latest reading reports none of the named windows"
	}
	return "stay"
}

var projectionWhy = map[string]string{
	allowance.NoHistory:      "no earlier reading of it is recorded",
	allowance.NoResetTime:    "no reset time was reported",
	allowance.WindowReset:    "the window has reset",
	allowance.TooFewReadings: "fewer than three readings",
	allowance.NewestTooOld:   "the newest reading is too old",
	allowance.SpanTooShort:   "the readings cover too short a time",
	allowance.TooEarly:       "too early in the window",
	allowance.UsedWentDown:   "a reading is lower than an earlier one",
}

func (d Decision) projectionWords(duration func(time.Duration) string) string {
	p := d.Projection
	if p == nil {
		return d.Window + " has no projection"
	}
	over := fmt.Sprintf("%d readings over %s", p.Readings, duration(p.Span))
	switch {
	case p.UsedUpSince != nil:
		return fmt.Sprintf("%s is used up", d.Window)
	case p.RunsOutAt != nil && d.ResetsAt != nil:
		return fmt.Sprintf("at the recent rate %s runs out about %s before it resets (%s)", d.Window, duration(d.ResetsAt.Sub(*p.RunsOutAt)), over)
	}
	return fmt.Sprintf("%s is projected at %d%% at reset (%s)", d.Window, int(math.Floor(math.Min(p.UsedAtReset, 9.99)*100+1e-9)), over)
}
