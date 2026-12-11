package main

import (
	"fmt"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

func progressChangedBy(stateDir string, p state.Progress) (string, int, bool) {
	lp, err := state.LoadLaneProgress(stateDir)
	if err != nil {
		return "unknown", 0, false
	}
	used := state.LaneExtensionsUsed(p, lp)
	if lp != nil && lp.Counted != nil && lp.Counted.At.Equal(p.ChangedAt) {
		return lp.Counted.Kind, used, true
	}
	return decide.GitProgressEvidence, used, true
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
