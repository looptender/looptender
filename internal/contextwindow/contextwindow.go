package contextwindow

import (
	"fmt"
	"math"
	"strconv"
	"time"
)

const (
	SafetyLimit = 24 * time.Hour
	MinInterval = 6 * time.Hour
	DailyCap    = 2
)

const (
	RuleConfiguration = "configuration"
	RuleControls      = "controls"
	RuleReading       = "reading"
	RuleSession       = "session"
	RuleLanes         = "lanes"
	RuleThreshold     = "threshold"
	RuleSpacing       = "spacing"
	RuleWouldReset    = "would_reset"
)

const (
	NotConfigured       = "not_configured"
	Stopped             = "stopped"
	Paused              = "paused"
	Held                = "held"
	ControlsUnreadable  = "controls_unreadable"
	NotSupported        = "not_supported"
	NoReading           = "no_reading"
	MalformedReading    = "malformed_reading"
	EstimateFlagMissing = "estimate_flag_missing"
	FreshnessUnknown    = "freshness_unknown"
	ReadingTooOld       = "reading_too_old"
	PastSafetyLimit     = "past_safety_limit"
	NoObservation       = "no_observation"
	InError             = "in_error"
	LimitWait           = "limit_wait"
	Retrying            = "retrying"
	Refusal             = "refusal"
	AwaitingInput       = "awaiting_input"
	NotIdle             = "not_idle"
	LanesActive         = "lanes_active"
	LanesUnverified     = "lanes_unverified"
	BelowThreshold      = "below_threshold"
	TooSoon             = "too_soon"
	DailyCapUsed        = "daily_cap_used"
	AtOrAboveThreshold  = "at_or_above_threshold"
)

type Reading struct {
	UsedTokens      int64
	WindowTokens    int64
	Estimated       *bool
	At              time.Time
	Malformed       bool
	TurnEndsTracked bool
	TurnEndSeenAt   time.Time
}

type Controls struct {
	Stop, Paused bool
	Held         bool
	Unreadable   bool
}

type Session struct {
	Observed                     bool
	State                        string
	AwaitingInput                bool
	LimitWait, Retrying, Refusal bool
}

type Lanes struct {
	Working    int
	Unverified bool
}

type Input struct {
	Now         time.Time
	ResetAt     *float64
	Supported   bool
	Reading     *Reading
	LastSentAt  time.Time
	Controls    Controls
	Session     Session
	Lanes       Lanes
	LastReset   *time.Time
	ResetsToday int
}

type Decision struct {
	WouldReset              bool
	Rule                    string
	Reason                  string
	Threshold               float64
	Share                   float64
	UsedTokens              int64
	Window                  int64
	Estimated               *bool
	ReadingAge              time.Duration
	SentSince, TurnEndSince bool
	SinceReset              *time.Duration
	Lanes                   int
	State                   string
	SafetyLimit             time.Duration
	MinInterval             time.Duration
	DailyCap                int
	ResetsToday             int
}

func Decide(in Input) Decision {
	d := Decision{SafetyLimit: SafetyLimit, MinInterval: MinInterval, DailyCap: DailyCap, ResetsToday: in.ResetsToday, State: in.Session.State, Lanes: in.Lanes.Working}
	no := func(rule, reason string) Decision { d.Rule, d.Reason = rule, reason; return d }
	if in.ResetAt == nil {
		return no(RuleConfiguration, NotConfigured)
	}
	d.Threshold = *in.ResetAt
	if in.LastReset != nil {
		since := in.Now.Sub(*in.LastReset)
		d.SinceReset = &since
	}
	c := in.Controls
	switch {
	case c.Unreadable:
		return no(RuleControls, ControlsUnreadable)
	case c.Stop:
		return no(RuleControls, Stopped)
	case c.Paused:
		return no(RuleControls, Paused)
	case c.Held:
		return no(RuleControls, Held)
	}
	r := in.Reading
	switch {
	case !in.Supported:
		return no(RuleReading, NotSupported)
	case r == nil:
		return no(RuleReading, NoReading)
	case r.Malformed || r.WindowTokens <= 0 || r.UsedTokens < 0 || r.At.IsZero() || r.At.After(in.Now):
		return no(RuleReading, MalformedReading)
	}
	d.UsedTokens, d.Window, d.Estimated = r.UsedTokens, r.WindowTokens, r.Estimated
	d.Share = float64(r.UsedTokens) / float64(r.WindowTokens)
	d.ReadingAge = in.Now.Sub(r.At)
	switch {
	case r.Estimated == nil:
		return no(RuleReading, EstimateFlagMissing)
	case !r.TurnEndsTracked:
		return no(RuleReading, FreshnessUnknown)
	}
	d.SentSince = !in.LastSentAt.IsZero() && !in.LastSentAt.Before(r.At)
	d.TurnEndSince = r.TurnEndSeenAt.After(r.At)
	switch {
	case d.SentSince || d.TurnEndSince:
		return no(RuleReading, ReadingTooOld)
	case d.ReadingAge > SafetyLimit:
		return no(RuleReading, PastSafetyLimit)
	}
	s := in.Session
	switch {
	case !s.Observed:
		return no(RuleSession, NoObservation)
	case s.State == "error":
		return no(RuleSession, InError)
	case s.LimitWait:
		return no(RuleSession, LimitWait)
	case s.Retrying:
		return no(RuleSession, Retrying)
	case s.Refusal:
		return no(RuleSession, Refusal)
	case s.AwaitingInput:
		return no(RuleSession, AwaitingInput)
	case s.State != "idle":
		return no(RuleSession, NotIdle)
	}
	switch {
	case in.Lanes.Unverified:
		return no(RuleLanes, LanesUnverified)
	case in.Lanes.Working > 0:
		return no(RuleLanes, LanesActive)
	}
	if d.Share < d.Threshold {
		return no(RuleThreshold, BelowThreshold)
	}
	switch {
	case d.SinceReset != nil && *d.SinceReset < MinInterval:
		return no(RuleSpacing, TooSoon)
	case in.ResetsToday >= DailyCap:
		return no(RuleSpacing, DailyCapUsed)
	}
	d.WouldReset = true
	return no(RuleWouldReset, AtOrAboveThreshold)
}

func (d Decision) Text(duration func(time.Duration) string) string {
	pct := func(f float64) int { return int(math.Floor(f*100 + 1e-9)) }
	figures := func() string {
		return fmt.Sprintf("%d%% of the window used (%s of %s tokens, %s)", pct(d.Share), digits(d.UsedTokens), digits(d.Window), d.source())
	}
	switch d.Reason {
	case NotConfigured:
		return "not configured"
	case AtOrAboveThreshold:
		return fmt.Sprintf("would reset: %s, at or above the %d%% threshold, the session idle after a turn that ended normally and no lane working", figures(), pct(d.Threshold))
	case ControlsUnreadable:
		return "would not reset: control.json could not be read"
	case Stopped:
		return "would not reset: the loop is stopped"
	case Paused:
		return "would not reset: the loop is paused"
	case Held:
		return "would not reset: the loop is held for a person"
	case NotSupported:
		return "would not reset: this target's agent reports no context window size"
	case NoReading:
		return "would not reset: no context window reading is recorded for this thread"
	case MalformedReading:
		return "would not reset: the recorded context window reading is not one this build can read"
	case EstimateFlagMissing:
		return "would not reset: the recorded reading does not say whether BB estimated it"
	case FreshnessUnknown:
		return "would not reset: the record cannot show whether a turn has run since the latest reading"
	case ReadingTooOld:
		if d.SentSince {
			return "would not reset: a turn has run since the latest reading (looptender sent to the session at or after it)"
		}
		return "would not reset: a turn has run since the latest reading (a check saw a turn end after it)"
	case PastSafetyLimit:
		return fmt.Sprintf("would not reset: the latest reading is %s old, over the %s safety limit", duration(d.ReadingAge), duration(d.SafetyLimit))
	case NoObservation:
		return "would not reset: no check has observed this thread yet"
	case InError:
		return "would not reset: the session is in error; the error rules decide"
	case LimitWait:
		return "would not reset: the loop is waiting out a provider limit"
	case Retrying:
		return "would not reset: a failed turn is being retried"
	case Refusal:
		return "would not reset: the last turn was refused"
	case AwaitingInput:
		return "would not reset: the session is waiting for a person's answer"
	case NotIdle:
		return fmt.Sprintf("would not reset: the session was last seen %s, not idle after a turn", d.State)
	case LanesUnverified:
		return "would not reset: the last check could not verify the lanes"
	case LanesActive:
		if d.Lanes == 1 {
			return "would not reset: 1 lane is working"
		}
		return fmt.Sprintf("would not reset: %d lanes are working", d.Lanes)
	case BelowThreshold:
		return fmt.Sprintf("would not reset: %s, below the %d%% threshold", figures(), pct(d.Threshold))
	case TooSoon:
		return fmt.Sprintf("would not reset: the last reset was %s ago, under the %s between resets", duration(*d.SinceReset), duration(d.MinInterval))
	case DailyCapUsed:
		return fmt.Sprintf("would not reset: %d of %d resets made today (UTC)", d.ResetsToday, d.DailyCap)
	}
	return "would not reset: " + d.Reason
}

func (d Decision) source() string {
	switch {
	case d.Estimated == nil:
		return "not marked as estimated or reported"
	case *d.Estimated:
		return "estimated by BB"
	}
	return "reported by BB"
}

func digits(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
