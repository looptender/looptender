package main

import (
	"time"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

func progressChangedBy(stateDir string, changedAt time.Time) string {
	lp, err := state.LoadLaneProgress(stateDir)
	switch {
	case err != nil:
		return "unknown"
	case lp != nil && lp.Counted != nil && lp.Counted.At.Equal(changedAt):
		return lp.Counted.Kind
	}
	return decide.GitProgressEvidence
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
