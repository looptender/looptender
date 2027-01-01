package main

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/adapter/sessionpipe"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/prompt"
)

const (
	wakeWhenIdleFlag = "wake-when-idle"
	wakeTextFile     = "wake.md"
	wakeTextLimit    = 20000
	wakeAskOn        = "sessionpipe ask on"
	wakeAllowFolder  = "sessionpipe control folders add <folder>"
)

var wakeReviewedFlags = []string{"agent", "session", "events-file", "name", "directory", "interval", "dry-run", wakeWhenIdleFlag, "task", "task-file", "max-sends"}

func wakeWhenIdleProblem(o initOptions, asJSON bool, visited map[string]bool) error {
	if o.agent != config.SessionpipeAdapter {
		return errors.New("--wake-when-idle applies only to --agent sessionpipe")
	}
	if !startFirstSessionByPerson() {
		return errors.New("--wake-when-idle is refused from a BB thread or a supervised session: a person runs it from an ordinary terminal outside BB, because it sets up messages to a session they may be typing into. This check is cooperative, not proof of a person")
	}
	if o.nonInteractive || asJSON {
		return errors.New("--wake-when-idle cannot be used with --non-interactive or --json: a person reads the review and types yes")
	}
	var unreviewed []string
	for name := range visited {
		if !slices.Contains(wakeReviewedFlags, name) {
			unreviewed = append(unreviewed, "--"+name)
		}
	}
	if len(unreviewed) > 0 {
		slices.Sort(unreviewed)
		return fmt.Errorf("%s cannot be used with --wake-when-idle: the review would not show what it does", strings.Join(unreviewed, ", "))
	}
	switch {
	case visited["task"] && visited["task-file"]:
		return errors.New("choose --task or --task-file, not both")
	case !visited["task"] && !visited["task-file"]:
		return errors.New("--wake-when-idle needs --task or --task-file: the text each wake sends")
	case o.maxSends < 1:
		return errors.New("--wake-when-idle needs --max-sends N, 1 or more: the loop holds for you after that many sends")
	}
	return nil
}

func wakeText(o initOptions) ([]byte, string, error) {
	if o.taskFile != "" {
		b, err := readSetupTask(o.taskFile)
		return b, o.taskFile, err
	}
	if !utf8.ValidString(o.task) {
		return nil, "", errors.New("the task must be valid UTF-8")
	}
	return []byte(o.task), "--task", initTaskProblem(o.task)
}

func composedWake(loop config.Loop, text []byte) (string, error) {
	loop.PromptFile, loop.Prompt = "", strings.TrimSpace(string(text))
	for line := range strings.SplitSeq(loop.Prompt, "\n") {
		if strings.HasPrefix(line, "[looptender:away id=") {
			return "", errors.New("a line beginning with [looptender:away id= is reserved for the away notice")
		}
	}
	m, err := prompt.ComposeWakeOnChange(loop, prompt.WakeFacts{}, nil)
	if err != nil {
		return "", err
	}
	wake := strings.TrimRight(prompt.WithoutAwayLine(m).Text, "\n")
	if len(wake) > wakeTextLimit {
		return "", fmt.Errorf("the wake would be %s bytes, over the %s-byte limit on one wake; shorten the text", grouped(int64(len(wake))), grouped(wakeTextLimit))
	}
	return wake, nil
}

func wakeReview(loop config.Loop, wake, source string) (string, error) {
	first, most := loop.Progress.IdleSpacingWaits()
	if !loop.Agent.WakesObserved() || first <= 0 || most <= 0 || loop.Limits.MaxSends < 1 {
		return "", errors.New("the configuration does not hold the wake, its spacing and its send limit, so it cannot be reviewed")
	}
	cli := loop.Agent.Sessionpipe.CLI
	if cli == "" {
		cli = config.SessionpipeAdapter
	}
	session := loop.Agent.Sessionpipe.Session
	var b strings.Builder
	row := func(label string, lines ...string) {
		for _, l := range lines {
			b.WriteString(strings.TrimRight(fmt.Sprintf("%-14s%s", label, l), " ") + "\n")
			label = ""
		}
	}
	b.WriteString("This loop will SEND to a session. Read before you answer.\n\n")
	open := []string{session, "An observed session is usually one you have open and type into."}
	setUp := []string{wakeAskOn, wakeAllowFolder,
		"with the folder the session works in.",
		"looptender runs neither. Until both are done nothing reaches",
		"the session."}
	if waitReachesChat(session) {
		open = append(open,
			"A wake is sent only while the chat runs sessionpipe wait. Otherwise",
			"nothing is sent, and looptender status says so.")
		setUp = append(setUp, "Then "+sessionpipe.StartListening)
	} else {
		open = append(open,
			"An open "+chatName(session)+" is not known to answer a wake.",
			"Sessionpipe may refuse it.")
	}
	row("Session:", open...)
	row("The message:", fmt.Sprintf("%s, %s, from %s (limit %s bytes)", counted(int64(strings.Count(wake, "\n")+1), "line"), counted(int64(len(wake)), "byte"), visibleText(source), grouped(wakeTextLimit)), "---")
	for _, line := range strings.Split(visibleText(wake), "\n") {
		row("", "| "+line)
	}
	row("", "---",
		"Setup keeps it as "+wakeTextFile+" beside the configuration. Looptender may add",
		"short fixed lines of its own, such as your away state.")
	row("When:", "only while the session reads idle: not while it works, waits on",
		"you, has background work, is in error, or cannot be read.")
	row("How often:", "at the first idle check, then spaced from "+spelledWait(first)+" up to "+spelledWait(most)+",",
		"because looptender cannot see whether a wake changed anything.",
		"It checks every "+spelledWait(loop.Daemon.Interval.Duration)+".")
	row("How many:", "at most "+counted(loop.Limits.MaxSends, "send")+", then the loop holds for you.",
		"A wake that is refused or held back is not counted.")
	row("How:", visibleText(cli)+" ask "+session+" --quiet --json --text -",
		"on this computer. looptender reads which session answered, never the",
		"answer itself.")
	row("Never:", "no nudge, re-prompt, stop, handoff or move to another route.",
		"Nothing is sent after a turn that ended in error, whatever the error.",
		"looptender cannot see a refusal that ended as an ordinary turn.")
	row("You set up:", setUp...)
	row("Stop it:", "looptender pause or stop, at any time; or remove the send and",
		"prompt_file lines. A wake already sent is not taken back.")
	row("Older builds:", "a looptender from before v0.3.0 refuses this configuration and",
		"stops checking the loop.")
	return b.String(), nil
}

func waitReachesChat(session string) bool {
	harness, _, ok := config.SplitSessionpipeRef(session)
	return ok && harness == claudeCodeHarness
}

func chatName(session string) string {
	if harness, _, ok := config.SplitSessionpipeRef(session); ok && harness == "codex" {
		return "Codex chat"
	}
	return "chat of this agent"
}

func visibleText(s string) string {
	var b strings.Builder
	for _, r := range strings.ReplaceAll(s, "\r\n", "\n") {
		if r == '\n' || r == '\t' || unicode.IsPrint(r) {
			b.WriteRune(r)
			continue
		}
		b.WriteString(strings.Trim(strconv.QuoteRuneToASCII(r), "'"))
	}
	return b.String()
}

func spelledWait(d time.Duration) string {
	if d >= time.Minute && d%time.Minute == 0 {
		return counted(int64(d/time.Minute), "minute")
	}
	return d.String()
}

func counted(n int64, one string) string {
	if n == 1 {
		return "1 " + one
	}
	return grouped(n) + " " + one + "s"
}

func grouped(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
