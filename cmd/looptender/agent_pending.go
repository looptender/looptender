package main

import (
	"fmt"
	"time"

	"github.com/looptender/looptender/internal/state"
)

const agentPendingWarnAfter = 3 * time.Hour

type agentPendingOut struct {
	Target string    `json:"target"`
	Since  time.Time `json:"since"`
	LastAt time.Time `json:"lastAt"`
	Checks int       `json:"checks"`
}

func agentPendingOf(dir string, last *state.Check) *agentPendingOut {
	p, err := state.PendingAtLastCheck(dir, last)
	if err != nil || p == nil {
		return nil
	}
	return &agentPendingOut{Target: p.Target, Since: p.Since, LastAt: p.LastAt, Checks: p.Checks}
}

func (p agentPendingOut) line() string {
	return fmt.Sprintf("since %s (%s at the last check, seen by %d checks); nothing is sent to the agent while it reads pending",
		p.Since.UTC().Format(time.RFC3339), state.ShortDuration(p.LastAt.Sub(p.Since)), p.Checks)
}

func doctorAgentPending(r *doctorReport, dir string, last *state.Check) {
	p, err := state.PendingAtLastCheck(dir, last)
	if err != nil {
		r.add("supervisor.agent_pending", "unavailable", "The agent reads pending, and since when is unavailable: "+err.Error()+".", "The next check starts the record again.")
		return
	}
	if p == nil || p.Lasted() < agentPendingWarnAfter {
		return
	}
	r.add("supervisor.agent_pending", "warning",
		fmt.Sprintf("The agent (%s) has read pending since %s, %s at the last check. Pending means it is queued or starting and has not begun to work, so every check waits and nothing is sent to it.",
			p.Target, p.Since.UTC().Format(time.RFC3339), state.ShortDuration(p.Lasted())),
		"Look at the agent where it runs: whether its machine or environment is paused or stopped, whether it is queued behind other work (for a BB thread, `bb concurrency-limit status`), and what the loop's status command prints. The loop goes on by itself once the agent reads another state.")
}
