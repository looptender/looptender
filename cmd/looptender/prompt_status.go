package main

import (
	"fmt"
	"io"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/state"
)

type promptSendStatus struct {
	Availability          string            `json:"availability"`
	Last                  *state.PromptSend `json:"last,omitempty"`
	CurrentGoalComparison string            `json:"currentGoalComparison"`
	Delivery              string            `json:"delivery"`
	GoalCopy              *state.GoalCopy   `json:"goalCopy,omitempty"`
}

func describePromptSend(last *state.PromptSend, goal *control.GoalSummary) promptSendStatus {
	r := promptSendStatus{Availability: "unavailable", CurrentGoalComparison: "unavailable", Delivery: "unverified"}
	if last == nil || !last.Valid() {
		return r
	}
	r.Availability, r.Last = "recorded", last
	switch {
	case last.GoalID == "":
		r.CurrentGoalComparison = "not_included"
	case goal == nil:
	case goal.ID != last.GoalID:
		r.CurrentGoalComparison = "different_goal"
	case goal.Revision != last.GoalRevision:
		r.CurrentGoalComparison = "different_revision"
	default:
		r.CurrentGoalComparison = "same_revision"
	}
	return r
}

func printPromptSend(w io.Writer, r promptSendStatus) {
	if r.Last == nil {
		fmt.Fprintln(w, "last automatic prompt: unavailable; this does not prove nothing was sent")
		return
	}
	p := r.Last
	fmt.Fprintf(w, "last recorded automatic prompt: %s to %s (%s, %s); check %s\n", p.Action, p.Target, p.Mode, p.Outcome, when(p.CheckAt))
	if p.GoalID == "" {
		fmt.Fprintln(w, "  goal context: not included")
	} else {
		fmt.Fprintf(w, "  goal context: %s revision %d; current record: %s\n", p.GoalID, p.GoalRevision, r.CurrentGoalComparison)
	}
	if p.Bytes > 0 {
		goal := "no goal"
		switch p.GoalForm {
		case "full":
			goal = "goal in full"
		case "short":
			goal = "goal named as unchanged"
		}
		fmt.Fprintf(w, "  size: %d bytes, %s (bytes measured, tokens not)\n", p.Bytes, goal)
	}
	if g := r.GoalCopy; g != nil {
		fmt.Fprintf(w, "  last full goal copy: %s revision %d to %s; check %s; %d short send(s) since\n", g.GoalID, g.GoalRevision, g.Target, when(g.At), g.ShortSends)
	}
	fmt.Fprintln(w, "  saved after adapter return; delivery and execution unverified; queued messages may retain older revisions")
}

type wakePolicyStatus struct {
	prompt.PolicyState
	CommandPrefix            string                 `json:"commandPrefix,omitempty"`
	CommandPrograms          []promptCommandFinding `json:"commandPrograms,omitempty"`
	CommandProgramsNotLooked int                    `json:"commandProgramsNotLooked,omitempty"`
	CommandProgramsMore      int                    `json:"commandProgramsMore,omitempty"`
	CommandProgramsUnchecked bool                   `json:"commandProgramsUnchecked,omitempty"`
	Message                  string                 `json:"message"`
}

const wakePolicyOptIn = "Run `looptender prompt-policy apply -c CONFIG` to follow them: it rewrites the text above the line `Task:` to the current wording, keeps the task, keeps the previous file beside it, and records the new file."

const wakePolicyNeedsTask = "To follow them, first put the task after a line reading exactly `Task:`: `looptender prompt-policy apply -c CONFIG` refuses a file without one and writes nothing."

func describeWakePolicy(l config.Loop, cfgPath ...string) *wakePolicyStatus {
	if l.SendsNothing() {
		return nil
	}
	st, raw, err := prompt.ReadPolicy(l)
	s := &wakePolicyStatus{PolicyState: st}
	if err != nil {
		s.CommandProgramsUnchecked = true
		s.Message = "The prompt file is unavailable (" + st.PromptProblem + "); no prompt text or commands were inspected. Check the file and its access; the stored prompt limit is 4 MiB of nonblank UTF-8."
		return s
	}
	optIn, prefixNote := wakePolicyOptIn, ""
	if st.Source != prompt.PolicyInline {
		if _, ok := taskAfterLine(string(raw)); !ok {
			if _, matched := prompt.MatchPolicy(string(raw)); !matched {
				optIn = wakePolicyNeedsTask
			}
		}
		if m, ok := prompt.MatchPolicy(string(raw)); ok {
			verdict, program := checkPromptPrefix(m.Prefix)
			s.CommandPrefix = verdict
			prefixNote = prefixSentence(verdict, program)
		}
	}
	switch {
	case s.RecordState == "unavailable":
		s.Message = "The prompt file was read, but its policy record is unavailable (" + s.RecordProblem + "). The accepted file is used without policy updates. Inspect the record before deliberately recording the file again."
	case s.Source == prompt.PolicyInline:
		s.Message = "The prompt is set in the configuration (loop.prompt) and sent exactly as written; it does not receive policy updates."
	case s.Source == prompt.PolicyCustom:
		s.Message = "The prompt file is hand-edited: it differs from every wording setup wrote, so it is sent exactly as written and does not receive policy updates. " + optIn
	case s.Source == prompt.PolicyGenerated && s.Recorded:
		s.Message = fmt.Sprintf("The prompt file was edited after it was recorded as following policy updates (it now reads as generated wording version %d), so it is sent exactly as written and no longer follows them. %s", s.FileVersion, optIn)
	case s.Source == prompt.PolicyGenerated:
		s.Message = fmt.Sprintf("The prompt file matches generated wording version %d but is not recorded as following policy updates, so it is sent exactly as written. %s", s.FileVersion, optIn)
	case s.FileVersion == s.CurrentVersion:
		s.Message = fmt.Sprintf("Follows policy updates: the prompt file holds the current wording (version %d), followed by the task.", s.CurrentVersion)
	default:
		s.Message = fmt.Sprintf("Follows policy updates: the prompt file holds version %d of the wording; each wake sends this build's version %d followed by the file's task. The file is not rewritten.", s.FileVersion, s.CurrentVersion)
	}
	text, skip := string(raw), ""
	if l.PromptFile != "" {
		if m, ok := prompt.MatchPolicy(text); ok {
			skip = prefixProgram(m.Prefix)
		}
	}

	cfg := ""
	if len(cfgPath) > 0 {
		cfg = cfgPath[0]
	}
	res := promptCommandFindings(text, cfg, skip)
	s.CommandPrograms, s.CommandProgramsMore, s.CommandProgramsNotLooked, s.CommandProgramsUnchecked = res.Findings, res.More, res.NotLooked, res.Unchecked
	s.Message += prefixNote + promptCommandsSentence(res, skip != "")
	return s
}

func printWakePolicy(w io.Writer, s *wakePolicyStatus) {
	if s != nil {
		fmt.Fprintf(w, "standing wake policy: %s\n", s.Message)
	}
}

func prefixSentence(verdict, program string) string {
	switch verdict {
	case prefixOtherBuild:
		return fmt.Sprintf(" The commands in the prompt run %s, which is not the program file running now: policy updates never change the command prefix. `looptender prompt-policy apply -c CONFIG --refresh-prefix` previews rewriting them.", program)
	case prefixMissing:
		return fmt.Sprintf(" The commands in the prompt run %s, which does not exist or is not executable, so the agent's complete and await-user commands would fail. `looptender prompt-policy apply -c CONFIG --refresh-prefix` previews rewriting them.", program)
	}
	return ""
}

func prefixProgram(prefix string) string {
	p, _ := promptPrefixProgram(prefix)
	return p
}
