package conformance

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/runner"
)

func standInGenericACP(dir string, situation Situation, args []string, generation string) int {
	if situation == Crashed {
		work(dir, generation)
		return 0
	}
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 0, 64*1024), 2<<20)
	writeFrame := func(v any) {
		b, _ := json.Marshal(v)
		_, _ = os.Stdout.Write(append(b, '\n'))
	}
	resumedSession := ""
	currentSession := standInSession
	capabilities := map[string]any{"quota": map[string]any{}}
	if os.Getenv(envACPSessions) == "load" {
		capabilities["loadSession"] = true
	} else {
		capabilities["sessionCapabilities"] = map[string]any{"resume": map[string]any{}}
	}
	for sc.Scan() {
		var msg struct {
			ID     any             `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(sc.Bytes(), &msg) != nil {
			continue
		}
		switch msg.Method {
		case "initialize":
			writeFrame(map[string]any{
				"jsonrpc": "2.0",
				"id":      msg.ID,
				"result": map[string]any{
					"protocolVersion":   1,
					"agentCapabilities": capabilities,
				},
			})
		case "session/new":
			writeFrame(map[string]any{
				"jsonrpc": "2.0",
				"id":      msg.ID,
				"result":  map[string]any{"sessionId": standInSession},
			})
		case "session/resume":
			var p struct {
				SessionID string `json:"sessionId"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			resumedSession = p.SessionID
			currentSession = p.SessionID
			writeFrame(map[string]any{
				"jsonrpc": "2.0",
				"id":      msg.ID,
				"result":  map[string]any{},
			})
		case "session/load":
			var p struct {
				SessionID string `json:"sessionId"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			resumedSession = p.SessionID
			currentSession = p.SessionID
			for _, kind := range []string{"user_message_chunk", "agent_message_chunk"} {
				writeFrame(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": p.SessionID,
						"update":    map[string]any{"sessionUpdate": kind, "content": map[string]any{"type": "text", "text": "fictional earlier message"}},
					},
				})
			}
			writeFrame(map[string]any{
				"jsonrpc": "2.0",
				"id":      msg.ID,
				"result":  nil,
			})
		case "session/prompt":
			var p struct {
				Prompt []struct {
					Text string `json:"text"`
				} `json:"prompt"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			text := ""
			if len(p.Prompt) > 0 {
				text = p.Prompt[0].Text
			}
			if situation == Active {
				for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
					if _, err := os.Stat(filepath.Join(dir, "prompt-gate")); os.IsNotExist(err) {
						break
					}
					if err := os.WriteFile(filepath.Join(dir, "prompt-blocked"), nil, 0600); err != nil || time.Now().After(deadline) {
						return 93
					}
				}
			}
			record(dir, Sent{Prompt: text, Argv: args, Session: resumedSession})
			switch situation {
			case Idle:
				writeFrame(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"stopReason": "end_turn"}})
				return 0
			case Active:
				work(dir, generation)
				writeFrame(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"stopReason": "end_turn"}})
				return 0
			case Waiting:
				writeFrame(map[string]any{
					"jsonrpc": "2.0",
					"id":      "perm-example-1",
					"method":  "session/request_permission",
					"params": map[string]any{
						"sessionId": currentSession,
						"toolCall":  map[string]any{"toolCallId": "tool-example-1"},
						"options": []any{
							map[string]any{"optionId": "allow", "name": "Allow once", "kind": "allow_once"},
						},
					},
				})
				for sc.Scan() {
					var reply map[string]json.RawMessage
					if json.Unmarshal(sc.Bytes(), &reply) == nil && string(reply["id"]) == `"perm-example-1"` {
						writeFrame(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"stopReason": "cancelled"}})
						return 0
					}
				}
				return 0
			case Crashed:
				work(dir, generation)
				return 0
			case Hanging:
				time.Sleep(10 * time.Minute)
				return 0
			case FailedCoded:
				writeFrame(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "error": map[string]any{"code": -32003, "message": "quota exceeded"}})
				return 1
			case FailedProse:
				writeFrame(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "error": map[string]any{"code": -32603, "message": "You have hit your usage limit, try again later"}})
				return 1
			case Garbage:
				fmt.Println("the agent is doing fine, probably idle")
				return 0
			case Oversized:
				fmt.Print(`{"jsonrpc":"2.0","id":`)
				idBytes, _ := json.Marshal(msg.ID)
				_, _ = os.Stdout.Write(idBytes)
				fmt.Print(`,"result":{"stopReason":"end_turn","padding":"`)
				w := bufio.NewWriter(os.Stdout)
				chunk := strings.Repeat("x", 1024)
				for written := 0; written < 2<<20; written += len(chunk) {
					_, _ = w.WriteString(chunk)
				}
				_ = w.Flush()
				fmt.Println(`"}}`)
				return 0
			case ExitNonZero:
				writeFrame(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"stopReason": "end_turn"}})
				return 3
			case FailedUnmapped:
				writeFrame(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "error": map[string]any{"code": -32099, "message": "unmapped provider error"}})
				return 1
			case FailedStderr:
				fmt.Fprintln(os.Stderr, "rate limit exceeded (429), try again later")
				return 1
			}
			return 0
		}
	}
	if situation == Crashed {
		work(dir, generation)
	}
	return 0
}

func genericACPSubject(t *testing.T) Subject {
	t.Helper()
	return genericACPSubjectWith(t, "")
}

func genericACPSubjectWith(t *testing.T, sessions string) Subject {
	t.Helper()
	root := t.TempDir()
	r := &rig{dir: filepath.Join(root, "stand-in"), stateDir: filepath.Join(root, "state"), turns: true}
	project, home, temp := filepath.Join(root, "project"), filepath.Join(root, "home"), filepath.Join(root, "tmp")
	r.retainAgent = trackFixtureWrappers(t, project)
	for _, dir := range []string{r.dir, r.stateDir, project, home, temp} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(project, "README.md"), []byte("fictional project\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"HOME", "USERPROFILE"} {
		t.Setenv(name, home)
	}
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, temp)
	}
	env := map[string]string{envPart: "acp", envDir: r.dir, "GORACE": "atexit_sleep_ms=0"}
	if sessions != "" {
		env[envACPSessions] = sessions
	}
	r.supports = map[Situation]bool{
		Idle: true, Active: true, Waiting: true, FailedCoded: true, FailedProse: true, Garbage: true, Hanging: true,
		Oversized: true, ExitNonZero: true, FailedUnmapped: true, FailedStderr: true, Crashed: true,
	}
	return Subject{
		Name:      "acp",
		Rig:       turnRig{r},
		Protected: []string{project, home, temp},
		CallLimit: 10 * time.Second,
		StateDir:  r.stateDir,
		Declared:  declaredBy(t, "acp"),
		New: func() (adapter.Adapter, error) {
			return runner.NewGenericACP(runner.AntigravityConfig{
				Command:          []string{os.Args[0], "--example-acp-agent"},
				Workdir:          project,
				Env:              env,
				HandshakeTimeout: 5 * time.Second,
				ExitTimeout:      3 * time.Second,
				CancelTimeout:    3 * time.Second,
				WriteTimeout:     3 * time.Second,
			}, filepath.Join(r.stateDir, "targets", "primary")), nil
		},
	}
}

const envACPSessions = "LOOPTENDER_EXAMPLE_ACP_SESSIONS"

func TestGenericACPRunnerKeepsTheContract(t *testing.T) {
	for name, sessions := range map[string]string{"session/resume": "", "session/load": "load"} {
		t.Run(name, func(t *testing.T) {
			results := Run(context.Background(), genericACPSubjectWith(t, sessions), Options{
				Fresh: func() (Subject, error) { return genericACPSubjectWith(t, sessions), nil },
			})
			seen := map[string]bool{}
			for _, r := range results {
				seen[r.ID] = true
				switch r.Outcome {
				case Fail:
					t.Errorf("acp: %s\n  contract: %s\n  %s", r.ID, r.Contract, r.Detail)
				case Skipped:
					t.Logf("skipped [acp] %s: %s", r.ID, r.Detail)
				}
			}
			for _, c := range Cases() {
				if !seen[c.ID] {
					t.Errorf("acp: case %s produced no result", c.ID)
				}
			}
		})
	}
}
