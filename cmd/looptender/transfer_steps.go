package main

import (
	"fmt"
	"io"

	"github.com/looptender/looptender/internal/control"
)

const (
	takeoverNotHeld    = ""
	takeoverSelfHold   = "self"
	takeoverPersonHold = "person"
)

func takeoverHold(f control.File, to string) string {
	if f.Supervising() {
		return takeoverNotHeld
	}
	if f.Enabled && !f.Paused && !f.Stop && !f.Completed {
		if _, err := control.DecideSelfResume(control.SelfResumeRequest{Caller: to, Control: f}); err == nil {
			return takeoverSelfHold
		}
	}
	return takeoverPersonHold
}

func startStepText(to, hold string) string {
	switch hold {
	case takeoverNotHeld:
		return "Start the supervisor from " + to + "; the loop is not held, so it runs from the first check"
	case takeoverSelfHold:
		return "Start the supervisor from " + to + "; the loop awaits a resume that " + to + " may run itself with looptender resume -c <config>"
	}
	return "Start the supervisor from " + to + "; the loop is held, and a person lifts that hold with Resume… in Needs you in Looptender Studio"
}

type takeoverStep struct {
	Step        string `json:"step"`
	Text        string `json:"text"`
	Command     string `json:"command,omitempty"`
	NeedsPerson bool   `json:"needsPerson,omitempty"`
}

func remainingTakeoverSteps(from, to, hold string) []takeoverStep {
	return []takeoverStep{
		{Step: "start_supervisor", Text: startStepText(to, hold), Command: "looptender start --background -c <config>"},
		{Step: "rename_thread", Text: "Rename " + to + " to say what the work is", Command: "bb thread update " + to + " --title \"<project> · <goal> (<provider>)\""},
		{Step: "update_current_record", Text: "Update your project's record of which thread coordinates it to name " + to},
		{Step: "lanes", Text: "Re-parent or replace stalled lanes; preview replacements first", Command: "looptender transfer replace-children -c <config> --dry-run"},
		{Step: "retire_predecessor", Text: "Copy what " + from + " still holds, then archive it only with a person's OK", NeedsPerson: true},
	}
}

func printTakeoverSteps(w io.Writer, steps []takeoverStep) {
	fmt.Fprintln(w, "Remaining takeover steps (looptender does none of them):")
	for i, s := range steps {
		if s.Command != "" {
			fmt.Fprintf(w, "  %d. %s: %s\n", i+1, s.Text, s.Command)
		} else {
			fmt.Fprintf(w, "  %d. %s.\n", i+1, s.Text)
		}
	}
}
