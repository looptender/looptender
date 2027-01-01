package main

import (
	"fmt"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
)

type quietLoopOut struct {
	Target string    `json:"target"`
	Since  time.Time `json:"since"`
	LastAt time.Time `json:"lastAt"`
	Cause  string    `json:"cause"`
	Told   bool      `json:"told"`
	words  string
	action string
}

func quietLoopOf(dir, held string) *quietLoopOut {
	if held != "" {
		return nil
	}
	q, err := state.LoadQuietLoop(dir)
	if err != nil || q == nil || !q.Due() {
		return nil
	}
	out := &quietLoopOut{Target: q.Target, Since: q.Since, LastAt: q.LastAt, Cause: q.Cause, Told: q.Report != nil && q.Report.Sent}
	out.words, out.action = q.Words()
	return out
}

func (q quietLoopOut) line() string {
	told := "nobody was told by a report"
	if q.Told {
		told = "a report was sent"
	}
	return fmt.Sprintf("since %s (%s at the last check): %s; %s. %s", q.Since.UTC().Format(time.RFC3339), state.ShortDuration(q.LastAt.Sub(q.Since)), q.words, told, q.action)
}

func doctorReportChannel(r *doctorReport, rep *config.Report) {
	if rep == nil || rep.Format != "bb-push" {
		return
	}
	r.add("report.error_channel", "warning",
		"This loop's only report channel is bb-push, which cannot carry an `error` report. No report is sent when checks cannot read the agent or when no turn finishes; the menu, Studio and `looptender status` still show it.",
		"Choose another report.format for this loop if a person must be told away from this device.")
}
