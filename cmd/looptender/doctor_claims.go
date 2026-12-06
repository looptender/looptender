package main

import (
	"fmt"

	"github.com/looptender/looptender/internal/session"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/supervise"
)

// doctorDaemonClaims reports, as an error, a running daemon whose checks
// fail because it cannot take a session claim: such a daemon acts on
// nothing and wakes nobody, and the failed-check count alone does not say
// why. When this command can write the claim directory itself, the daemon
// most likely inherited a sandbox from the agent shell that started it.
func doctorDaemonClaims(r *doctorReport, st state.File, stateReadable bool, d daemonStatus) {
	if !stateReadable || d.State != "responsive" || st.LastCheck == nil ||
		st.LastCheck.Outcome != "failed" || st.LastCheck.Reason != supervise.ReasonClaimUnsafe {
		return
	}
	checks := "Its last check"
	if st.FailedChecks > 1 {
		checks = fmt.Sprintf("Its last %d checks in a row", st.FailedChecks)
	}
	message := "The running daemon cannot take session claims, so it acts on nothing and wakes nobody. " + checks + " failed: " + supervise.ReasonClaimUnsafe + "."
	fix := "Run `looptender status` for the path and reason the daemon recorded, fix the claim directory, then end the daemon and start it again."
	if dir, _, err := session.Lookup(); err == nil && dir != "" {
		if _, werr := probeWritable(dir); werr == nil {
			message += " This command can write the claim directory " + dir + ", so the daemon most likely runs inside a sandbox inherited from the agent shell it was started from."
			fix = "End the daemon, then start it again from a person's terminal (`looptender start --background -c CONFIG`) or with `looptender service install`."
		} else {
			message += " The claim directory " + dir + " cannot be written by this command either: " + werr.Error() + "."
		}
	}
	r.add("supervisor.session_claims", "error", message, fix)
}
