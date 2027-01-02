package nativelane

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
)

func exampleAntigravity(t *testing.T) config.Agent {
	return config.Agent{Adapter: "antigravity", Provider: "antigravity", Antigravity: &config.Antigravity{
		CLI: "example-agy", Workdir: t.TempDir(), Model: "gemini-4-neon", Effort: "medium", Mode: "accept-edits", Sandbox: true, AddDirs: []string{"earlier"}, Env: map[string]string{"EXAMPLE": "1"},
	}}
}

func TestAntigravityLaneRoute(t *testing.T) {
	a := exampleAntigravity(t)
	handoff := HandoffPath(t.TempDir(), "docs")
	worktree := t.TempDir()
	for _, mode := range []string{"", "default", "plan", "auto", "accept-edits"} {
		a.Antigravity.Mode = mode
		err := CheckRoute(a, "antigravity")
		lane, buildErr := LaneAgent(a, worktree, handoff, "docs")
		if mode != "accept-edits" {
			if err == nil || !strings.Contains(err.Error(), "accept-edits") || buildErr == nil {
				t.Fatalf("%q: %v %v", mode, err, buildErr)
			}
			continue
		}
		if err != nil || buildErr != nil {
			t.Fatalf("%v %v", err, buildErr)
		}
		c := lane.Antigravity
		if c == a.Antigravity || c.Workdir != worktree || c.Mode != mode || c.Model != a.Model() || c.Effort != "medium" || !c.Sandbox || !slices.Equal(c.AddDirs, []string{filepath.Dir(handoff)}) || c.Env[EnvHandoff] != handoff || c.Env[EnvLaneID] != "docs" || c.Env["EXAMPLE"] != "1" || a.Antigravity.Env[EnvLaneID] != "" || a.Antigravity.AddDirs[0] != "earlier" {
			t.Fatal(c)
		}
	}
	if CheckRoute(a, "codex") == nil {
		t.Fatal("provider changed")
	}
	a.Antigravity.Model = "claude-opus-5-5"
	if CheckRoute(a, "antigravity") == nil {
		t.Fatal("Opus accepted")
	}
}

func TestAntigravityLaneStaysClosed(t *testing.T) {
	dir := t.TempDir()
	r := spawnRequest(t, dir, "docs")
	r.Agent = exampleAntigravity(t)
	fake := &fakeSpawn{}
	if err := Enable(dir, 1, 1, "antigravity"); err != nil {
		t.Fatal(err)
	}
	if _, err := Spawn(context.Background(), r, fake.deps(time.Now())); err == nil || !strings.Contains(err.Error(), "live turn") {
		t.Fatal(err)
	}
	if _, err := os.Stat(LaneDir(dir, r.ID)); !errors.Is(err, os.ErrNotExist) || len(fake.started) != 0 || len(fake.gitCalls) != 0 {
		t.Fatal("started before acceptance")
	}
}

const exampleLaneSession = "00000000-0000-4000-8000-000000000001"

func exampleLaneACP(mode string) int {
	handoff := os.Getenv(EnvHandoff)
	switch os.Args[1] {
	case "--version":
		fmt.Println("1.6.5")
		return 0
	case "--help":
		fmt.Println("--disable-slash-commands --print --mode --output-format")
		return 0
	case "--print":
		if mode == "unavailable" {
			return 1
		}
		remaining := 1
		if mode == "spent" {
			remaining = 0
		}
		fmt.Printf(`{"status":"SUCCESS","num_turns":0,"command":{"name":"usage","data":{"groups":[{"buckets":[{"id":"gemini-5h","window":"5h","remaining_fraction":%d,"reset_time":%q},{"id":"gemini-weekly","window":"weekly","remaining_fraction":1}]}]}}}`, remaining, time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
		return 0
	case "acp":
		if os.Getenv(EnvLaneID) != "docs" || !slices.Equal(os.Args[1:], []string{"acp", "--stdio", "--sandbox", "--add-dir", filepath.Dir(handoff)}) {
			return 1
		}
	default:
		return 2
	}
	in := bufio.NewScanner(os.Stdin)
	configured := false
	for in.Scan() {
		var req struct {
			ID     json.RawMessage
			Method string
			Params struct {
				ConfigID, Value, SessionID string
				Prompt                     []struct{ Text string }
			}
		}
		if json.Unmarshal(in.Bytes(), &req) != nil {
			return 3
		}
		reply := func(result string) { fmt.Printf("{\"jsonrpc\":\"2.0\",\"id\":%s,\"result\":%s}\n", req.ID, result) }
		switch req.Method {
		case "initialize":
			reply(`{"protocolVersion":1,"agentCapabilities":{"sessionCapabilities":{"resume":{}},"quota":{}}}`)
		case "session/new":
			reply(`{"sessionId":"` + exampleLaneSession + `","configOptions":[{"id":"model","currentValue":"gemini-4-neon"},{"id":"thought_level","currentValue":"medium"},{"id":"mode","currentValue":"default","options":[{"value":"accept-edits"}]}]}`)
		case "session/set_config_option":
			if req.Params.ConfigID != "mode" || req.Params.Value != "accept-edits" {
				return 4
			}
			configured = true
			reply(`{"configOptions":[{"id":"mode","currentValue":"accept-edits"}]}`)
		case "session/prompt":
			if !configured || req.Params.SessionID != exampleLaneSession || len(req.Params.Prompt) != 1 {
				return 5
			}
			prompt := req.Params.Prompt[0].Text
			if !strings.Contains(prompt, "Fictional brief") || !strings.Contains(prompt, fmt.Sprintf("%q", handoff)) || strings.Contains(prompt, "assignment handoff --draft") {
				return 9
			}
			const complete = `{"assignment":"docs","assignmentRevision":1,"declaredBy":"docs","declaredAt":"2030-01-02T03:04:05Z","outcome":"complete","availability":"available","blocker":"none","evidenceRefs":["marker.txt"],"remainingRefs":[],"dependencyRefs":[],"nextOwner":"coordinator"}`
			if os.WriteFile("marker.txt", []byte("example"), 0600) != nil || os.WriteFile(handoff, []byte(complete), 0600) != nil {
				return 6
			}
			switch mode {
			case "permission", "question":
				if mode == "permission" {
					fmt.Println(`{"jsonrpc":"2.0","id":7,"method":"session/request_permission","params":{"sessionId":"` + exampleLaneSession + `","toolCall":{"toolCallId":"example"},"options":[{"optionId":"allow","name":"Allow once","kind":"allow_once"}]}}`)
				} else {
					fmt.Println(`{"jsonrpc":"2.0","id":7,"method":"elicitation/create","params":{"sessionId":"` + exampleLaneSession + `","mode":"form","message":"example","requestedSchema":{"type":"object","properties":{"answer":{"type":"string"}}}}}`)
				}
				if !in.Scan() || !in.Scan() {
					return 7
				}
				reply(`{"stopReason":"cancelled"}`)
			case "limit":
				fmt.Println(`{"jsonrpc":"2.0","id":"keepgoing-prompt","error":{"code":-32003,"message":"example","data":{"poolId":"plan","meterId":"five_hour","resetsAt":"2099-01-01T00:00:00Z"}}}`)
			case "refusal":
				reply(`{"stopReason":"refusal"}`)
			default:
				reply(`{"stopReason":"end_turn"}`)
			}
		default:
			return 8
		}
	}
	return 0
}

func TestAntigravityLaneTurn(t *testing.T) {
	for _, tc := range []struct{ mode, state, outcome, class string }{
		{"spent", "", "", ""},
		{"unavailable", "", "", ""},
		{"complete", Settled, "complete", ""},
		{"permission", Settled, "waiting", ""},
		{"question", Settled, "waiting", ""},
		{"limit", Errored, "", string(decide.ErrRateLimit)},
		{"refusal", Errored, "", string(decide.ErrRefused)},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			dir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if err := Enable(dir, 1, 1, "antigravity"); err != nil {
				t.Fatal(err)
			}
			r := spawnRequest(t, dir, "docs")
			r.Agent = exampleAntigravity(t)
			cli, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			r.Agent.Antigravity.CLI = cli
			r.Agent.Antigravity.Env["EXAMPLE_LANE_ACP"] = tc.mode
			d := (&fakeSpawn{}).deps(time.Now())
			d.Git = func(_ context.Context, _ string, args ...string) error { return os.Mkdir(args[len(args)-2], 0700) }
			d.Start = StartHeadless
			ctx := context.Background()
			lane, err := spawn(ctx, r, d, true)
			if tc.mode == "unavailable" {
				if err == nil || !strings.Contains(err.Error(), "usage reading is unavailable") || errors.Is(err, ErrWindowSpent) {
					t.Fatal(err)
				}
				return
			}
			if tc.mode == "spent" {
				if !errors.Is(err, ErrWindowSpent) {
					t.Fatal(err)
				}
				if _, err := os.Stat(LaneDir(dir, r.ID)); !errors.Is(err, os.ErrNotExist) {
					t.Fatal(err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			for deadline := time.Now().Add(15 * time.Second); ; {
				st, err := runner.Dir(TurnDir(dir, r.ID)).Status()
				if err != nil || time.Now().After(deadline) {
					t.Fatalf("status %v %v", st, err)
				}
				if st.Phase == runner.Finished {
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			removed := func(string) (config.Agent, bool) { return config.Agent{}, false }
			s, err := SettleWithLimitEvidence(ctx, dir, removed, time.Now(), true, true)
			if err != nil || len(s.Unannounced) != 1 {
				t.Fatalf("%+v %v", s, err)
			}
			l := s.Unannounced[0]
			if l.State != tc.state || l.Outcome != tc.outcome || l.ErrorClass != tc.class || l.SessionID != exampleLaneSession || l.MoveSettings != "" || l.Limit != nil || l.ProviderRule != nil {
				t.Fatalf("%+v", l)
			}
			if _, err := os.Stat(filepath.Join(lane.Worktree, "marker.txt")); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(NoticeLine(l, "example.yaml", dir), "waiting for a person") != (tc.outcome == "waiting") {
				t.Fatal(NoticeLine(l, "example.yaml", dir))
			}
			if err := NoticeSent(dir, s.IDs(), nil, time.Now()); err != nil {
				t.Fatal(err)
			}
			if s, err := Settle(ctx, dir, removed, time.Now(), true); err != nil || len(s.Unannounced) != 0 {
				t.Fatal(s, err)
			}
		})
	}
}
