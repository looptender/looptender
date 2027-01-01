package decide

import (
	"slices"
	"strings"
	"time"
)

type LaneStay string

const (
	LaneStayUnread        LaneStay = "unread"
	LaneStayNotAtLimit    LaneStay = "not_at_limit"
	LaneStayOwnRetry      LaneStay = "own_retry_queued"
	LaneStayQueued        LaneStay = "queued"
	LaneStayPerson        LaneStay = "waiting_on_person"
	LaneStayRetrying      LaneStay = "provider_retrying"
	LaneStayResetPassed   LaneStay = "reset_passed"
	LaneStayResetSoon     LaneStay = "resets_soon"
	LaneStayAccountLimit  LaneStay = "account_limit"
	LaneStayBusy          LaneStay = "busy"
	LaneStayOtherProvider LaneStay = "other_provider"
	LaneStayModelUnread   LaneStay = "model_unread"
	LaneStayModelChanged  LaneStay = "model_changed"
	LaneStayNotListed     LaneStay = "model_not_listed"
	LaneStayLastStep      LaneStay = "last_step"
	LaneStayStepsNotReady LaneStay = "steps_not_ready"
	LaneStayTried         LaneStay = "steps_tried"
	LaneStayDayCap        LaneStay = "day_cap"
	LaneStaySendAllowance LaneStay = "send_allowance"
	LaneStayOtherLoop     LaneStay = "other_loop"
	LaneStayReplaced      LaneStay = "replaced"
	LaneStayNotSeen       LaneStay = "not_seen_working"
	LaneStayUnknown       LaneStay = "unknown_outcome"
	LaneStayNotSetBack    LaneStay = "not_set_back"
	LaneStayTurnUnread    LaneStay = "turn_unread"
	LaneStayProvider      LaneStay = "provider_unknown"
	LaneStayMoved         LaneStay = "already_moved"
	LaneStayEffortUnread  LaneStay = "effort_unread"
	LaneStayBeforeReset   LaneStay = "before_reset"
	LaneStayStillLimited  LaneStay = "still_limited"
	LaneStayNoCheck       LaneStay = "no_check_since"
	LaneStayPersonChose   LaneStay = "changed_by_person"
	LaneStayReturnOff     LaneStay = "return_off"
	LaneStayNotTaken      LaneStay = "change_not_taken"
	LaneStayNotIdle       LaneStay = "not_idle"
	LaneStaySettling      LaneStay = "settling"
	LaneStayNotTold       LaneStay = "not_told"
)

func (s LaneStay) Known() bool {
	switch s {
	case LaneStayUnread, LaneStayNotAtLimit, LaneStayOwnRetry, LaneStayQueued, LaneStayPerson, LaneStayRetrying, LaneStayResetPassed, LaneStayResetSoon,
		LaneStayAccountLimit, LaneStayBusy, LaneStayOtherProvider, LaneStayModelUnread, LaneStayModelChanged, LaneStayNotListed, LaneStayLastStep,
		LaneStayStepsNotReady, LaneStayTried, LaneStayDayCap, LaneStaySendAllowance, LaneStayOtherLoop, LaneStayReplaced, LaneStayNotSeen, LaneStayUnknown,
		LaneStayNotSetBack, LaneStayTurnUnread, LaneStayProvider, LaneStayMoved, LaneStayEffortUnread,
		LaneStayBeforeReset, LaneStayStillLimited, LaneStayNoCheck, LaneStayPersonChose, LaneStayReturnOff, LaneStayNotTaken, LaneStayNotIdle, LaneStaySettling, LaneStayNotTold:
		return true
	}
	return false
}

type FailedTurn struct {
	Request string `json:"request,omitempty"`
	Start   int64  `json:"start,omitempty"`
	Error   int64  `json:"error,omitempty"`
}

func (t FailedTurn) Known() bool { return t.Request != "" && t.Start > 0 && t.Error > t.Start }

func (t FailedTurn) SameTurn(o FailedTurn) bool {
	return t.Known() && o.Known() && t.Request == o.Request && t.Start == o.Start
}

type LaneFailure struct {
	Turn   FailedTurn
	Class  ErrorClass
	Model  string
	Effort string
	At     time.Time
}

type BlockedLimit struct {
	Window   LimitWindow
	ResetsAt time.Time
	At       time.Time
}

type ParkedLane struct {
	Facts        LaneFacts
	OnlyOwnRetry bool
	Retry        QueuedRow
	Released     bool
	Options      ThreadOptions
	Counted      bool
	Failure      LaneFailure
	ShownTurn    string
	Blocked      []BlockedLimit
	WorkedAt     time.Time
}

type SpentModels struct {
	All      bool
	Families []string
}

func (s SpentModels) With(blocked []BlockedLimit, now time.Time) SpentModels {
	s.Families = slices.Clone(s.Families)
	for _, b := range blocked {
		if !b.ResetsAt.IsZero() && !b.ResetsAt.After(now) {
			continue
		}
		s.All = s.All || b.Window.AllModels()
		if f := b.Window.Model(); f != "" && !slices.Contains(s.Families, f) {
			s.Families = append(s.Families, f)
		}
	}
	return s
}

func (s SpentModels) Covers(model string) bool {
	return s.All || slices.ContainsFunc(s.Families, func(f string) bool { return strings.Contains(strings.ToLower(model), f) })
}

func LaneQueueStays(f LaneFacts, onlyOwnRetry bool, retryAt, now time.Time, waitIfResetWithin time.Duration) (why LaneStay, release bool) {
	resetIn := time.Duration(0)
	if !f.ResetsAt.IsZero() {
		resetIn = f.ResetsAt.Sub(now)
	}
	switch {
	case f.Queued <= 0:
		return "", false
	case LaneRetryInTheWay(f, onlyOwnRetry, resetIn, retryAt.Sub(now), waitIfResetWithin):
		return "", true
	case onlyOwnRetry:
		return LaneStayOwnRetry, false
	}
	return LaneStayQueued, false
}

func (p ParkedLane) RetryMayGo(now time.Time, waitIfResetWithin time.Duration) bool {
	_, release := LaneQueueStays(p.Facts, p.OnlyOwnRetry, p.Retry.SendAt, now, waitIfResetWithin)
	return release
}

func LaneParked(p ParkedLane, provider string) LaneStay { return laneParked(p, provider, false) }

func LaneParkedPastRetry(p ParkedLane, provider string, now time.Time, waitIfResetWithin time.Duration) LaneStay {
	return laneParked(p, provider, p.RetryMayGo(now, waitIfResetWithin))
}

func laneParked(p ParkedLane, provider string, pastRetry bool) LaneStay {
	f := p.Facts
	if !f.Verified {
		return LaneStayUnread
	}
	if !f.Errored && !p.Released {
		return LaneStayNotAtLimit
	}
	queued := 0
	switch {
	case pastRetry:
		queued = 1
	case f.Queued > 0 && p.OnlyOwnRetry:
		return LaneStayOwnRetry
	case f.Queued > 0:
		return LaneStayQueued
	}
	switch o := p.Options; {
	case f.WaitingOnPerson:
		return LaneStayPerson
	case !f.InputKnown, !f.ClassKnown, !p.Counted, !o.Read, !o.OptionsKnown:
		return LaneStayUnread
	case !p.Failure.Turn.Known():
		return LaneStayTurnUnread
	case p.Failure.Class != ErrRateLimit:
		return LaneStayNotAtLimit
	case f.Retrying && !pastRetry && !p.Released:
		return LaneStayRetrying
	case o.State != Error && (o.State != Idle || !p.Released), o.Queued != queued, o.Background != 0:
		return LaneStayBusy
	case provider == "" || o.Provider == "":
		return LaneStayProvider
	case o.Provider != provider:
		return LaneStayOtherProvider
	}
	return ""
}

func LaneLimitPasses(f LaneFacts, now time.Time, waitIfResetWithin time.Duration) LaneStay {
	switch {
	case f.ResetsAt.IsZero():
	case !f.ResetsAt.After(now):
		return LaneStayResetPassed
	case f.ResetsAt.Sub(now) <= waitIfResetWithin:
		return LaneStayResetSoon
	}
	return ""
}

func LaneStaysAtLimit(p ParkedLane, provider string, now time.Time, waitIfResetWithin time.Duration) LaneStay {
	if why := LaneParkedPastRetry(p, provider, now, waitIfResetWithin); why != "" {
		return why
	}
	if (SpentModels{}).With(p.Blocked, now).All {
		return LaneStayAccountLimit
	}
	if why := LaneLimitPasses(p.Facts, now, waitIfResetWithin); why != "" {
		return why
	}
	return LaneModelKept(p)
}

func LaneModelKept(p ParkedLane) LaneStay {
	switch o, f := p.Options, p.Failure; {
	case o.Model == "" || f.Model == "":
		return LaneStayModelUnread
	case o.Reasoning == "" || f.Effort == "":
		return LaneStayEffortUnread
	case o.Model != f.Model || o.Reasoning != f.Effort:
		return LaneStayModelChanged
	}
	return ""
}

type LaneStep struct {
	ID         string
	Model      string
	Effort     string
	Group      string
	MovesLanes bool
	Ready      bool
	GoesBack   bool
	Usable     bool
	Spent      bool
}

func NextLaneStep(steps []LaneStep, model string, spent SpentModels, tried func(id string) bool) (LaneStep, LaneStay) {
	at := -1
	for i, s := range steps {
		if s.Model != "" && SameModel(s.Model, model) {
			at = i
			break
		}
	}
	if at < 0 {
		return LaneStep{}, LaneStayNotListed
	}
	why := LaneStayLastStep
	for _, s := range steps[at+1:] {
		switch {
		case !s.MovesLanes || s.Model == "" || SameModel(s.Model, model) || s.Group != "" && s.Group == steps[at].Group:
		case !s.Ready || spent.Covers(s.Model):
			why = LaneStayStepsNotReady
		case tried(s.ID):
			if why == LaneStayLastStep {
				why = LaneStayTried
			}
		default:
			return s, ""
		}
	}
	return LaneStep{}, why
}

func LaneStepStands(steps []LaneStep, model, id string, spent SpentModels) (LaneStep, bool) {
	s, why := NextLaneStep(steps, model, spent, func(other string) bool { return other != id })
	return s, why == ""
}

func SameModel(a, b string) bool {
	x, _, _ := strings.Cut(a, "[")
	y, _, _ := strings.Cut(b, "[")
	return x != "" && strings.EqualFold(x, y)
}

func LaneEffort(lane, step string) string {
	if lane == "" || step == "" || EffortRaised(lane, step) {
		return lane
	}
	return step
}
