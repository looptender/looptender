package away

import (
	"time"

	"github.com/looptender/looptender/internal/control"
)

func HoldOf(f control.File) (string, time.Time) {
	switch {
	case f.Completed:
		return "", time.Time{}
	case f.Stop:
		return HoldStop, f.UpdatedAt
	case f.Paused:
		return HoldPaused, f.UpdatedAt
	case f.Question != nil && f.Question.Kind == control.QuestionRefused:
		return HoldRefused, f.UpdatedAt
	case f.Question != nil && f.Question.Kind == control.QuestionRestricted:
		return HoldRestricted, f.UpdatedAt
	case f.Question != nil:
		return HoldQuestion, f.UpdatedAt
	case f.AwaitingUser:
		return HoldAwaitUser, f.UpdatedAt
	case f.EpisodeHold:
		return HoldEpisode, f.UpdatedAt
	case len(f.BriefHold) > 0:
		return HoldBrief, f.UpdatedAt
	}
	return "", time.Time{}
}
