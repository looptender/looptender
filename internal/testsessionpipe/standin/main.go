package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const Version = "0.170.0"

const Reply = "Fictional reply from the stand-in agent"

const ReceivedFile = "received.jsonl"

type Received struct {
	Thread string   `json:"thread"`
	Prompt string   `json:"prompt"`
	Args   []string `json:"args"`
}

func main() {
	os.Exit(run(os.Args[1:]))
}

const ClaudeVersion = "2.1.0"

const CopyID = "0f1e2d3c-4b5a-4678-9abc-def012345678"

const claudeHelp = `Usage: claude [options] [command] [prompt]

Options:
  --fork-session                    When resuming, create a new session ID instead of reusing the original
  --permission-mode <mode>          Permission mode to use for the session (choices: "acceptEdits", "auto", "dontAsk", "plan")
  -p, --print                       Print response and exit
  -r, --resume [value]              Resume a conversation by session ID
`

func run(args []string) int {
	if name := strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe"); name == "claude" {
		return claude(args)
	}
	switch {
	case len(args) == 1 && args[0] == "--version":
		fmt.Println("codex-cli " + Version)
		return 0
	case len(args) == 2 && args[0] == "login" && args[1] == "status":
		fmt.Println("Logged in as a stand-in")
		return 0
	case len(args) >= 5 && args[0] == "exec" && args[1] == "resume" && args[len(args)-3] == "--":
		return turn(args)
	}
	fmt.Fprintln(os.Stderr, "the stand-in agent takes --version, login status and exec resume")
	return 3
}

func claude(args []string) int {
	switch {
	case len(args) == 1 && args[0] == "--version":
		fmt.Println(ClaudeVersion + " (Claude Code)")
		return 0
	case len(args) == 1 && args[0] == "--help":
		fmt.Print(claudeHelp)
		return 0
	case len(args) == 3 && args[0] == "auth" && args[1] == "status" && args[2] == "--json":
		fmt.Println(`{"loggedIn":true,"authMethod":"stand-in"}`)
		return 0
	}
	resume := slices.Index(args, "--resume")
	if len(args) < 4 || args[0] != "-p" || resume < 0 || resume+2 >= len(args) {
		fmt.Fprintln(os.Stderr, "the stand-in agent takes --version, --help, auth status --json and -p --resume")
		return 3
	}
	thread := args[resume+1]
	if !record(Received{Thread: thread, Prompt: args[len(args)-1], Args: args[:len(args)-1]}) {
		return 4
	}
	answering := thread
	if slices.Contains(args, "--fork-session") {
		answering = CopyID
	}
	out, err := json.Marshal(map[string]any{"type": "result", "subtype": "success", "is_error": false, "result": Reply, "session_id": answering})
	if err != nil {
		return 4
	}
	fmt.Println(string(out))
	return 0
}

func record(got Received) bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	line, err := json.Marshal(got)
	if err != nil {
		return false
	}
	f, err := os.OpenFile(filepath.Join(filepath.Dir(exe), ReceivedFile), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return false
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		f.Close()
		return false
	}
	return f.Close() == nil
}

func turn(args []string) int {
	got := Received{Thread: args[len(args)-2], Prompt: args[len(args)-1], Args: args[:len(args)-1]}
	if !record(got) {
		return 4
	}
	for _, event := range []map[string]any{
		{"type": "thread.started", "thread_id": got.Thread},
		{"type": "item.completed", "item": map[string]any{"type": "agent_message", "text": Reply}},
		{"type": "turn.completed"},
	} {
		out, err := json.Marshal(event)
		if err != nil {
			return 4
		}
		fmt.Println(string(out))
	}
	return 0
}
