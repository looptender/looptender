package decide

import (
	"regexp"
	"slices"
	"strings"
	"time"
)

const ErrorPersistedReason = "error persisted after re-prompts"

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

func HasItsOwnReprompt(o Observation) bool {
	return UnknownError(o) && o.Unfamiliar.Any() && !StoppedByTurnCap(o)
}

func RepromptsSpent(in Input) bool {
	if HasItsOwnReprompt(in.Obs) {
		return in.MaxReprompts <= 0 || in.UnfamiliarTried
	}
	return in.Reprompts >= in.MaxReprompts
}

type UnfamiliarTry struct {
	Target    string    `json:"target"`
	Error     string    `json:"error,omitempty"`
	Since     time.Time `json:"since"`
	Reprompts int       `json:"reprompts,omitempty"`
	Tried     []string  `json:"tried,omitempty"`
}

func (u UnfamiliarTry) Spent(configured int) bool {
	return slices.Contains(u.Tried, u.Error) || len(u.Tried) >= max(configured, 1)
}

func (u UnfamiliarTry) StartOver() UnfamiliarTry {
	u.Reprompts, u.Tried = 0, nil
	return u
}

func NextUnfamiliarTry(last *UnfamiliarTry, target, name string, reprompts int, now time.Time) UnfamiliarTry {
	if last == nil || last.Target != target || last.Since.After(now) || reprompts < last.Reprompts {
		return UnfamiliarTry{Target: target, Error: name, Since: now, Reprompts: reprompts}
	}
	next := *last
	if next.Error != "" && reprompts > next.Reprompts && !slices.Contains(next.Tried, next.Error) {
		next.Tried = append(slices.Clone(next.Tried), next.Error)
	}
	if next.Error != name {
		if next.Error == "" || name == "" || reprompts > last.Reprompts {
			next.Since = now
		}
		next.Error, next.Reprompts = name, reprompts
	}
	return next
}

func AsksAboutUnknownError(d Decision, in Input) bool {
	return d.Action == AwaitUser && strings.HasPrefix(d.Reason, ErrorPersistedReason) && UnknownError(in.Obs) && !StoppedByTurnCap(in.Obs) &&
		in.RefusalStreak == 0 && !in.AfterDecline
}

type UsageWindow struct {
	Name        string
	AllModels   bool
	UsedPercent float64
	ResetsAt    time.Time
}

func HighestUsage(windows []UsageWindow, now time.Time) (UsageWindow, bool) {
	var best UsageWindow
	found := false
	for _, w := range windows {
		if !w.ResetsAt.After(now) {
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
	SameError  bool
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
	if !a.ResetsAt.IsZero() {
		until = a.ResetsAt
	}
	switch {
	case !a.SameTarget, a.At.IsZero(), a.At.After(now), !now.Before(until), a.LastSendAt.After(a.At):
		return LimitAnswerOver
	case o.State == Unknown, o.State == Stopping, o.State == Pending:
		return LimitAnswerWaits
	case !UnknownError(o), !a.SameTurn, !a.SameError:
		return LimitAnswerOver
	}
	return LimitAnswerApplies
}

var (
	windowLength = regexp.MustCompile(`\b[0-9]+[ -]?(h|hr|hour|hours|d|day|days|w|week|weeks|m|month|months)\b`)
	generalWords = map[string]bool{"five": true, "seven": true, "hour": true, "hours": true, "hourly": true, "day": true, "days": true, "daily": true, "week": true, "weekly": true, "month": true, "monthly": true,
		"session": true, "current": true, "all": true, "models": true, "limit": true, "limits": true, "usage": true, "window": true, "primary": true, "secondary": true, "codex": true, "claude": true, "code": true, "grok": true, "build": true}
)

func nameParts(name string) []string {
	return strings.FieldsFunc(strings.ToLower(name), func(r rune) bool { return (r < 'a' || r > 'z') && (r < '0' || r > '9') })
}

func WindowCovers(window, model string) (applies, allModels bool) {
	of := nameParts(model)
	named := false
	for _, part := range nameParts(windowLength.ReplaceAllString(strings.ToLower(strings.ReplaceAll(window, "_", " ")), " ")) {
		if generalWords[part] {
			continue
		}
		if named = true; !slices.Contains(of, part) {
			return false, false
		}
	}
	return named || strings.TrimSpace(window) != "", !named
}
