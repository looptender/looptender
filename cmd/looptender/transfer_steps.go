package main

import (
	"fmt"
	"io"
)

type takeoverStep struct {
	Step        string `json:"step"`
	Text        string `json:"text"`
	Command     string `json:"command,omitempty"`
	NeedsPerson bool   `json:"needsPerson,omitempty"`
}

func remainingTakeoverSteps(from, to string) []takeoverStep {
	return []takeoverStep{
		{Step: "start_supervisor", Text: "Start the supervisor from " + to + "; starting clears no hold", Command: "looptender start --background -c <config>"},
		{Step: "rename_thread", Text: "Rename " + to + " to say what the work is", Command: "bb thread update " + to + " --title \"<project> · <goal> (<provider>)\""},
		{Step: "update_current_record", Text: "Update the project's Current record to name " + to},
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
