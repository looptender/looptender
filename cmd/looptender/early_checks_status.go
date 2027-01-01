package main

import (
	"fmt"
	"io"
	"time"

	"github.com/looptender/looptender/internal/state"
)

type earlyChecksStatus struct {
	Reason    string `json:"reason"`
	Unchanged int    `json:"unchanged,omitempty"`
	Interval  string `json:"interval"`
}

func describeEarlyChecks(stateDir string, interval time.Duration) *earlyChecksStatus {
	r, err := state.LoadEarlyChecks(stateDir)
	switch {
	case err != nil:
		return &earlyChecksStatus{Reason: "record_unreadable", Interval: interval.String()}
	case r.Off():
		return &earlyChecksStatus{Reason: "idle_unchanged", Unchanged: r.Unchanged, Interval: interval.String()}
	}
	return nil
}

func printEarlyChecks(w io.Writer, s *earlyChecksStatus) {
	switch {
	case s == nil:
	case s.Reason == "record_unreadable":
		fmt.Fprintf(w, "early checks: off; their count (%s) cannot be read, so the daemon checks every %s until the next idle wake replaces it\n", state.EarlyChecksFileName, s.Interval)
	default:
		fmt.Fprintf(w, "early checks: off; %d turns in a row were short and changed nothing looptender can see, so the daemon checks every %s until a longer turn or a change\n", s.Unchanged, s.Interval)
	}
}
