package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const Version = "0.170.0"

const Reply = "Fictional reply from the stand-in agent"

const ReceivedFile = "received.jsonl"

const HoldFile = "hold"

const holdLimit = 2 * time.Minute

type Received struct {
	Thread string   `json:"thread"`
	Prompt string   `json:"prompt"`
	Args   []string `json:"args"`
}

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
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

func turn(args []string) int {
	got := Received{Thread: args[len(args)-2], Prompt: args[len(args)-1], Args: args[:len(args)-1]}
	exe, err := os.Executable()
	if err != nil {
		return 4
	}
	line, err := json.Marshal(got)
	if err != nil {
		return 4
	}
	f, err := os.OpenFile(filepath.Join(filepath.Dir(exe), ReceivedFile), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return 4
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		f.Close()
		return 4
	}
	if err := f.Close(); err != nil {
		return 4
	}
	hold := filepath.Join(filepath.Dir(exe), HoldFile)
	for until := time.Now().Add(holdLimit); time.Now().Before(until); time.Sleep(50 * time.Millisecond) {
		if _, err := os.Stat(hold); err != nil {
			break
		}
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
