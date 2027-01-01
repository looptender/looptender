package main

import (
	"fmt"
	"io"
	"os"

	"github.com/looptender/looptender/internal/config"
)

const codexRootSessionVar = "CODEX_SESSION_ID"

type chatSession struct {
	session, variable, program string
}

var chatSessionVars = []struct{ variable, harness, program string }{
	{claudeCodeSessionVar, claudeCodeHarness, "Claude Code"},
	{codexRootSessionVar, "codex", "Codex"},
}

var chatShellVars = []string{claudeCodeSessionVar, "CLAUDECODE", codexRootSessionVar, codexSessionVar, "SESSIONPIPE_CONTROL_JOB"}

func inChatShell() bool {
	if fromAgentSession() {
		return false
	}
	for _, name := range chatShellVars {
		if os.Getenv(name) != "" {
			return true
		}
	}
	return false
}

func chatShellSession() (chatSession, error) {
	if fromAgentSession() {
		return chatSession{}, nil
	}
	var found []chatSession
	for _, v := range chatSessionVars {
		if id := os.Getenv(v.variable); id != "" {
			found = append(found, chatSession{session: v.harness + ":" + id, variable: v.variable, program: v.program})
		}
	}
	switch len(found) {
	case 0:
		return chatSession{}, nil
	case 1:
		if _, _, ok := config.SplitSessionpipeRef(found[0].session); !ok {
			return chatSession{}, fmt.Errorf("%s does not hold a session id sessionpipe would use; give the session with --session", found[0].variable)
		}
		return found[0], nil
	}
	return chatSession{}, &severalSessionsError{first: found[0].variable, second: found[1].variable}
}

type severalSessionsError struct{ first, second string }

func (e *severalSessionsError) Error() string {
	return fmt.Sprintf("this shell names two sessions, in %s and %s, and setup does not choose between them; give the one to observe with --session", e.first, e.second)
}

var chatInputIsTerminal = func(r io.Reader) bool {
	f, ok := r.(*os.File)
	return ok && isTerminal(f)
}

func wakeSetupInsideAChatProblem(session string) error {
	if !inChatShell() {
		return nil
	}
	if session == "" {
		if found, err := chatShellSession(); err == nil {
			session = found.session
		}
	}
	if _, _, ok := config.SplitSessionpipeRef(session); !ok {
		session = "<harness>:<id>"
	} else {
		session = commandQuote(session)
	}
	return fmt.Errorf("--wake-when-idle is refused inside a chat: a person reads the review and types yes in a terminal of their own. Nothing was created. There, run this with your own text file and limit:\n  %s init --agent sessionpipe --session %s --wake-when-idle --task-file <file> --max-sends <number>", initCommandPrefix(), session)
}

func (c chatSession) origin() string {
	return "from " + c.variable + ", which " + c.program + " sets in this shell"
}

func printChatShellSteps(w io.Writer, sh initShell, cfg *config.Config, cfgPath, sink string) {
	fmt.Fprintln(w, "Created private setup. You ran this inside a chat, so the next steps are split in two.")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "For you, in a terminal of your own. The chat's agent must not run these:")
	fmt.Fprintln(w)
	printInitStep(w, "The short way: one review and one typed yes, for the sink and for turning the loop on. It also says how to add wakes and lanes, and prints what is left:", sh.command(cfgPath, "finish"))
	fmt.Fprintln(w, "Or one by one:")
	fmt.Fprintln(w)
	printInitStep(w, "1. Once, tell sessionpipe to write the events file (looptender does not run this for you here):", sink)
	fmt.Fprintf(w, "%s\n\n", sinkHolds)
	if serviceInstallCommand(cfgPath) != nil {
		printInitStep(w, "2. Turn the loop on and keep its checks running, also across restarts:", sh.command(cfgPath, "enable"), sh.command(cfgPath, "service", "install"))
	} else {
		printInitStep(w, "2. Turn the loop on and keep its checks running after the terminal closes:", sh.command(cfgPath, "start", "--background"))
	}
	printLanesAreOff(w, cfg, sh, cfgPath)
	printInitStep(w, "For the chat's agent, at any time. These read and change nothing; doctor says what is still missing:", sh.command(cfgPath, "doctor"), sh.command(cfgPath, "status"))
	fmt.Fprintln(w, "This setup never wakes the chat. Turning wakes on is yours to do in a terminal of your own; docs/sessionpipe.md says how.")
	fmt.Fprintln(w)
	printChatText(w, "For the chat's agent to remember. Paste it again if the agent forgets.", cfg, sh, cfgPath)
}
