package away

import (
	"fmt"
	"slices"
	"time"
)

const WakeRecordName = DirName + "/" + StateName

const StillWaits = "Holds after a refusal, policy block or restriction, and every person-only step, still wait for the person."

var meanings = map[string]string{
	Quiet:   "Quiet: the person is away until the time shown and has handed over no decisions, so do not stop for a question that can wait: queue it for their return with `looptender away ask` and carry on with the work that does not need it.",
	Routine: "Routine: the person is away until the time shown and has handed over the decisions the project's own rules already let the coordinator take, so take those without stopping to ask, record each one with `looptender cortex decision add --away` and the id shown, queue any other question with `looptender away ask` and carry on with the work that does not need it.",
}

func Meaning(level string) string {
	m, ok := meanings[level]
	if !ok {
		return ""
	}
	return m + " " + StillWaits
}

func WakeLine(r Record, projectKey, loop string, now time.Time) string {
	if !r.Valid() || !r.Standing(now) || !slices.Contains(Available, r.Level) || !r.InScope(projectKey, loop) {
		return ""
	}
	return fmt.Sprintf("[looptender:away id=%s level=%s until=%s extras=- record=%s]\n", r.ID, r.Level, r.End().UTC().Format("2006-01-02T15:04Z"), WakeRecordName)
}
