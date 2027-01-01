package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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
