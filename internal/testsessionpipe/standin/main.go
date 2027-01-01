package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const Version = "0.170.0"

const Reply = "Fictional reply from the stand-in agent"

const ReceivedFile = "received.jsonl"

const HoldFile = "hold"

const HooksFile = "hooks.json"

const TurnID = "01b2c3d4-5e6f-7a8b-9c0d-1e2f3a4b5c6d"

const holdLimit = 2 * time.Minute

type Hooks struct {
	Node       string   `json:"node"`
	Program    string   `json:"program"`
	Harness    string   `json:"harness"`
	Transcript string   `json:"transcript"`
	Folder     string   `json:"folder"`
	Env        []string `json:"env"`
}

func (h *Hooks) fire(session, event string, extra map[string]any) error {
	if h == nil {
		return nil
	}
	payload := map[string]any{"session_id": session, "transcript_path": h.Transcript, "cwd": h.Folder, "hook_event_name": event}
	for k, v := range extra {
		payload[k] = v
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	cmd := exec.Command(h.Node, h.Program, h.Harness, event)
	cmd.Env, cmd.Dir, cmd.Stdin = h.Env, h.Folder, bytes.NewReader(body)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("hook %s: %w: %s", event, err, out)
	}
	return nil
}

func hooksBeside(dir string) (*Hooks, error) {
	b, err := os.ReadFile(filepath.Join(dir, HooksFile))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var h Hooks
	if err := json.Unmarshal(b, &h); err != nil {
		return nil, err
	}
	return &h, nil
}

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
	exe, err := os.Executable()
	if err != nil {
		return 4
	}
	hooks, err := hooksBeside(filepath.Dir(exe))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 5
	}
	mode := map[string]any{"model": "example-model", "permission_mode": "default"}
	started := []struct {
		event string
		extra map[string]any
	}{
		{"SessionStart", map[string]any{"source": "resume"}},
		{"UserPromptSubmit", map[string]any{"turn_id": TurnID, "prompt": got.Prompt}},
	}
	for _, step := range started {
		for k, v := range mode {
			step.extra[k] = v
		}
		if err := hooks.fire(got.Thread, step.event, step.extra); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 5
		}
	}
	hold := filepath.Join(filepath.Dir(exe), HoldFile)
	for until := time.Now().Add(holdLimit); time.Now().Before(until); time.Sleep(50 * time.Millisecond) {
		if _, err := os.Stat(hold); err != nil {
			break
		}
	}
	stop := map[string]any{"turn_id": TurnID, "stop_hook_active": false, "last_assistant_message": Reply}
	for k, v := range mode {
		stop[k] = v
	}
	if err := hooks.fire(got.Thread, "Stop", stop); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 5
	}
	if err := hooks.fire(got.Thread, "SessionEnd", map[string]any{"reason": "other"}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 5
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
