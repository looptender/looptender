package main

import (
	"fmt"
	"time"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

func progressChangedBy(stateDir string, p state.Progress) (string, int, bool) {
	by, used, _, known := laneProgressOf(stateDir, p)
	return by, used, known
}

func laneProgressOf(stateDir string, p state.Progress) (string, int, time.Time, bool) {
	lp, err := state.LoadLaneProgress(stateDir)
	if err != nil {
		return "unknown", 0, p.ChangedAt, false
	}
	used := state.LaneExtensionsUsed(lp)
	git := state.GitProgressTime(p, lp)
	if lp != nil && lp.Counted != nil && lp.Counted.At.Equal(p.ChangedAt) {
		return lp.Counted.Kind, used, git, true
	}
	return decide.GitProgressEvidence, used, git, true
}

func progressEvidenceWords(kind string) string {
	switch kind {
	case decide.LaneStarted:
		return "a lane started"
	case decide.LaneFinished:
		return "a lane finished a turn"
	case decide.NativeLaneStarted:
		return "a Looptender lane started"
	case decide.NativeLaneFinished:
		return "a Looptender lane finished"
	case decide.GitProgressEvidence:
		return "a Git change or the start of the count"
	}
	return "unknown evidence"
}

func laneExtensionsWords(x *laneExtensionsStatus) string {
	if x == nil {
		return "lane extensions unknown"
	}
	return fmt.Sprintf("lane extensions %d of %d used since the last Git progress", x.Used, x.Max)
}

func laneProgressWords(a *progressAllowanceStatus) string {
	git := a.ChangedAt
	if a.GitChangedAt != nil {
		git = a.GitChangedAt
	}
	s := "last Git progress " + git.Format(time.RFC3339)
	if a.ExtendedUntil != nil {
		s += "; extended by lane activity until " + a.ExtendedUntil.Format(time.RFC3339) + " (" + progressEvidenceWords(a.ChangedBy) + ")"
	}
	return s
}
