package main

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/adapter/sessionpipe"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/diskspace"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/state"
)

const summaryIndent = "           "

func printStatusSummary(w io.Writer, out statusOut, st state.File) {
	reason := out.Runtime.Reason
	if out.ControlState == "awaiting user" && observedSessionEnded(&out) {
		reason = "the observed session ended; " + reason
	}
	if observedChatClosed(&out) {
		reason = decide.ChatClosedReason
	}
	disk := ""
	if out.DiskSpace.Level == diskspace.Critical {
		disk = "; disk nearly full"
	}
	fmt.Fprintf(w, "summary:   %s; %s%s\n", out.ControlState, reason, disk)
	switch c := st.LastCheck; {
	case out.stateUnreadable:
		fmt.Fprintf(w, "%slast check: unavailable (state.json could not be read)\n", summaryIndent)
	case c == nil:
		fmt.Fprintf(w, "%slast check: none recorded yet\n", summaryIndent)
	default:
		fmt.Fprintf(w, "%slast check: %s, %s, outcome %s\n", summaryIndent, c.At.UTC().Format(time.RFC3339), c.Action, c.Outcome)
	}
	fmt.Fprintf(w, "%snext check: %s; supervisor: %s\n", summaryIndent, out.Runtime.NextCheck, out.Daemon.State)
	if step := statusNextStep(out); step != "" {
		fmt.Fprintf(w, "%snext step: %s\n", summaryIndent, step)
	}
	fmt.Fprintln(w, "details:")
}

const targetGonePrefix = "target gone"

func observedSessionEnded(out *statusOut) bool {
	if !out.TargetAgent.Observed {
		return false
	}
	if out.Control.Note != "" {
		return strings.HasPrefix(out.Control.Note, targetGonePrefix)
	}
	c := out.State.LastCheck
	return c != nil && c.Action == "await_user" && strings.HasPrefix(c.Reason, targetGonePrefix)
}

func observedChatClosed(out *statusOut) bool {
	return out.TargetAgent.Observed && out.ControlState == "enabled" && out.lastCheckCause == incident.ChatClosedCause
}

func lastCheckCause(j incident.Journal, last *state.Check) string {
	if last == nil {
		return ""
	}
	for i := len(j.Records) - 1; i >= 0; i-- {
		if r := j.Records[i]; r.Kind == "tick" {
			if r.CheckStartedAt.Equal(last.At) && r.Action == last.Action {
				return r.Cause
			}
			return ""
		}
	}
	return ""
}

func statusNextStep(out statusOut) string {
	if out.Archived != nil {
		return "none; the loop is archived (unarchive lists it normally again)"
	}
	if s := out.CoordinatorStart; s != nil {
		if s.Running {
			return "wait for its launch from Studio to finish"
		}
		return "a person is needed: its start is unclear; see start below"
	}
	switch out.ControlState {
	case "disabled":
		if holds := controlHolds(out.Control); len(holds) > 0 {
			return fmt.Sprintf("the loop is also held (%s): resume clears the hold and start turns supervision on; it sends nothing until both are done", strings.Join(holds, ", "))
		}
		return "start turns supervision on; nothing is sent while the loop is disabled"
	case "completed":
		return "the task is marked complete; stop and archive the loop when you are done with it, or resume to reopen it"
	case "stop requested":
		return "archive the loop when you are done with it, which also ends its daemon; resume starts it again"
	case "paused":
		return "resume when you want it to continue"
	case "awaiting user":
		if observedSessionEnded(&out) {
			return "open the session again in its own program, then resume (if you resume first, the loop waits for the same session), or stop the loop if its work is finished"
		}
		if out.holdStep != "" {
			return out.holdStep
		}
		return "a person is needed: read the reason, act, then resume"
	case "superseded":
		return "none; another loop carries this work on"
	case "enabled":
		if out.Daemon.State != "responsive" {
			return "no supervisor answers; run start, or check the service or scheduler that runs this loop's checks"
		}
		closed := observedChatClosed(&out)
		if !closed && out.CarryOn != nil {
			return out.CarryOn.line()
		}
		if pw := out.SessionpipeWake; pw != nil && (pw.Held || pw.Outcome == sessionpipe.WakeNotSent) {
			step := sessionpipeWakeStep(pw.Outcome, pw.Code)
			if closed {
				return "open the same chat again, then " + step
			}
			return step
		}
		if closed {
			return "open the chat again in its own program and the loop carries on by itself, or stop the loop if its work is finished"
		}
	}
	return ""
}

func controlHolds(c control.File) []string {
	var holds []string
	for _, h := range []struct {
		on   bool
		name string
	}{{c.Stop, "stop requested"}, {c.Paused, "paused"}, {c.AwaitingUser, "awaiting user"}, {c.Completed, "completed"}} {
		if h.on {
			holds = append(holds, h.name)
		}
	}
	return holds
}

func initSummaryTarget(o initOptions) string {
	if o.agent == "bb" {
		return "BB thread " + o.thread
	}
	return "a new headless " + o.agent + " session"
}

func printInitSummary(w io.Writer, o initOptions, configPath string) {
	target := initSummaryTarget(o)
	fmt.Fprintf(w, "Summary: loop %s will keep %s going on %s.\n", o.name, target, o.project)
	fmt.Fprintln(w, "  Supervision stays off until you run start; setup runs no agent.")
	fmt.Fprintf(w, "  Configuration: %s\n", configPath)
	if o.dryRun {
		fmt.Fprintln(w, "  Dry run: nothing is written, so no doctor or start command is printed.")
	} else {
		fmt.Fprintln(w, "  Next, once setup writes it: run doctor, then start; setup prints both commands after writing the configuration.")
	}
	fmt.Fprintln(w, "Details:")
}

func doctorVerdict(r doctorReport) string {
	var errs, warns []string
	unavailable := 0
	ready := "no problems found"
	if r.ControlState == "disabled" {
		ready = "ready to start"
	}
	if len(r.holds) > 0 {
		ready = fmt.Sprintf("held (%s); it sends nothing until resume", strings.Join(r.holds, ", "))
		if r.ControlState == "disabled" {
			ready = fmt.Sprintf("held (%s) and disabled; it sends nothing until resume and start", strings.Join(r.holds, ", "))
		}
	}
	for _, c := range r.Checks {
		switch c.Status {
		case "error":
			errs = append(errs, c.ID)
		case "warning":
			warns = append(warns, c.ID)
		case "unavailable", "unknown":
			unavailable++
		}
	}
	note := ""
	if unavailable > 0 && r.offline {
		note = fmt.Sprintf("; %d not checked or not recorded yet ([unavailable] below; --offline skips the checks that run a CLI or use the network)", unavailable)
	} else if unavailable > 0 {
		note = fmt.Sprintf("; %d not checked or not recorded yet ([unavailable] below; often expected before the first check)", unavailable)
	}
	switch {
	case len(errs) > 0:
		return fmt.Sprintf("verdict: %d to fix first (%s)%s", len(errs), strings.Join(errs, ", "), warningsNote(warns)) + note
	case len(warns) > 0:
		return fmt.Sprintf("verdict: %s; %d warning%s to read first (%s)", ready, len(warns), plural(len(warns), "", "s"), strings.Join(warns, ", ")) + note
	}
	return "verdict: " + ready + "; no errors or warnings" + note
}

func warningsNote(warns []string) string {
	if len(warns) == 0 {
		return ""
	}
	return fmt.Sprintf("; %d warning%s (%s)", len(warns), plural(len(warns), "", "s"), strings.Join(warns, ", "))
}
