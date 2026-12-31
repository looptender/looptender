package decide

import (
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
)

func LaneQueueStays(queued int, onlyOwnRetry bool) LaneStay {
	switch {
	case queued > 0 && onlyOwnRetry:
		return LaneStayOwnRetry
	case queued > 0:
		return LaneStayQueued
	}
	return ""
}

func LaneStaysAtLimit(f LaneFacts, onlyOwnRetry bool, now time.Time, waitIfResetWithin time.Duration) LaneStay {
	if !f.Verified {
		return LaneStayUnread
	}
	if !f.Errored {
		return LaneStayNotAtLimit
	}
	if why := LaneQueueStays(f.Queued, onlyOwnRetry); why != "" {
		return why
	}
	switch {
	case f.WaitingOnPerson:
		return LaneStayPerson
	case !f.InputKnown, !f.ClassKnown:
		return LaneStayUnread
	case f.Class != ErrRateLimit:
		return LaneStayNotAtLimit
	case f.Retrying:
		return LaneStayRetrying
	case !f.ResetsAt.IsZero() && !f.ResetsAt.After(now):
		return LaneStayResetPassed
	case f.Window.AllModels():
		return LaneStayAccountLimit
	case !f.ResetsAt.IsZero() && f.ResetsAt.Sub(now) <= waitIfResetWithin:
		return LaneStayResetSoon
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
}

func NextLaneStep(steps []LaneStep, model string, tried func(id string) bool) (LaneStep, LaneStay) {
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
		case !s.Ready:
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
