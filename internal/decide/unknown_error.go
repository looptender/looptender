package decide

import (
	"strings"
	"time"
)

const ErrorPersistedReason = "error persisted after re-prompts"

const UnfamiliarReprompts = 1

const UsageLooksLikeLimit = 99.0

const UsageAfterErrorSpacing = time.Hour

const LimitAnswerFor = 24 * time.Hour

type UnfamiliarError struct {
	Category string `json:"category,omitempty"`
	Code     string `json:"code,omitempty"`
}

func (u UnfamiliarError) Any() bool { return u.Category != "" || u.Code != "" }

func UnknownError(o Observation) bool {
	return o.State == Error && classOrUnknown(o.ErrorClass) == ErrUnknown && !o.AwaitingInput
}

func RepromptLimit(o Observation, configured int) int {
	if UnknownError(o) && o.Unfamiliar.Any() && !StoppedByTurnCap(o) {
		return min(configured, UnfamiliarReprompts)
	}
	return configured
}

func AsksAboutUnknownError(d Decision, in Input) bool {
	return d.Action == AwaitUser && strings.HasPrefix(d.Reason, ErrorPersistedReason) && UnknownError(in.Obs) && !StoppedByTurnCap(in.Obs) &&
		in.RefusalStreak == 0 && !in.AfterDecline
}

type UsageWindow struct {
	Name        string
	Model       string
	UsedPercent float64
	ResetsAt    time.Time
}

func HighestUsage(windows []UsageWindow, model string, now time.Time) (UsageWindow, bool) {
	var best UsageWindow
	found := false
	for _, w := range windows {
		if !w.ResetsAt.After(now) || w.Model != "" && !strings.Contains(strings.ToLower(model), strings.ToLower(w.Model)) {
			continue
		}
		if !found || w.UsedPercent > best.UsedPercent || w.UsedPercent == best.UsedPercent && w.ResetsAt.After(best.ResetsAt) {
			best, found = w, true
		}
	}
	return best, found
}

func LooksLikeALimit(percent float64, resetsAt, now time.Time) bool {
	return percent >= UsageLooksLikeLimit && resetsAt.After(now)
}

type LimitAnswer struct {
	SameTarget bool
	SameTurn   bool
	At         time.Time
	ResetsAt   time.Time
	LastSendAt time.Time
}

type LimitAnswerVerdict string

const (
	LimitAnswerApplies LimitAnswerVerdict = "applies"
	LimitAnswerWaits   LimitAnswerVerdict = "waits"
	LimitAnswerOver    LimitAnswerVerdict = "over"
)

func ReadLimitAnswer(o Observation, a LimitAnswer, now time.Time) LimitAnswerVerdict {
	until := a.At.Add(LimitAnswerFor)
	if a.ResetsAt.After(until) {
		until = a.ResetsAt
	}
	switch {
	case !a.SameTarget, a.At.IsZero(), a.At.After(now), !now.Before(until), a.LastSendAt.After(a.At):
		return LimitAnswerOver
	case o.State == Unknown, o.State == Stopping, o.State == Pending:
		return LimitAnswerWaits
	case !UnknownError(o), !a.SameTurn:
		return LimitAnswerOver
	}
	return LimitAnswerApplies
}

func ModelInWindowName(name string) string {
	lower := strings.ToLower(name)
	for _, family := range []string{"opus", "sonnet", "haiku", "fable"} {
		if strings.Contains(lower, family) {
			return family
		}
	}
	return ""
}
