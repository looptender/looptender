package worklog

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func TestCodexLookupAndRegistration(t *testing.T) {
	for _, alias := range []string{"codex", "CODEX", " codex-cli ", "openai-codex"} {
		got := Lookup(alias)
		if got.Name() != "codex" || got.Provider() != "codex" {
			t.Errorf("Lookup(%q) = %s/%s, want codex/codex", alias, got.Name(), got.Provider())
		}
	}
	found := false
	for _, a := range Registered() {
		if a.Name() == "codex" && a.Provider() == "codex" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("CodexAdapter not present in Registered()")
	}
}

func TestCodexDecodeTable(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	adapter := CodexAdapter{}

	cases := []struct {
		name           string
		line           string
		wantCount      int
		wantKind       string
		wantIsErr      bool
		wantRisk       string
		wantStopReason string
		wantReasonSub  string
		wantSummarySub string
		wantTextSub    string
		wantToolName   string
		wantDecision   string
	}{
		{
			name:      "empty line",
			line:      "   ",
			wantCount: 0,
		},
		{
			name:      "thread started ignored",
			line:      `{"type":"thread.started","thread_id":"thr_example_1"}`,
			wantCount: 0,
		},
		{
			name:      "turn started",
			line:      `{"type":"turn.started","thread_id":"thr_example_1","turn_id":"turn_1"}`,
			wantCount: 1,
			wantKind:  KindTurnStarted,
		},
		{
			name:           "turn completed with usage",
			line:           `{"type":"turn.completed","turn_id":"turn_1","usage":{"input_tokens":500,"cached_input_tokens":100,"output_tokens":75,"reasoning_output_tokens":20}}`,
			wantCount:      1,
			wantKind:       KindTurnEnded,
			wantStopReason: "completed",
			wantSummarySub: "usage: in=500 cached=100 out=75 reasoning=20",
		},
		{
			name:           "turn completed ignores invalid usage fields",
			line:           `{"type":"turn.completed","turn_id":"turn_1","usage":{"input_tokens":"bad","output_tokens":-1}}`,
			wantCount:      1,
			wantKind:       KindTurnEnded,
			wantStopReason: "completed",
		},
		{
			name:           "turn failed with structured error",
			line:           `{"type":"turn.failed","turn_id":"turn_1","error":{"code":"rate_limit_exceeded","type":"tokens","status":429,"message":"quota window full"}}`,
			wantCount:      1,
			wantKind:       KindTurnEnded,
			wantIsErr:      true,
			wantStopReason: "rate_limit_exceeded",
			wantReasonSub:  "http 429",
		},
		{
			name:           "top level error event",
			line:           `{"type":"error","code":"stream_disconnected","message":"upstream reset"}`,
			wantCount:      1,
			wantKind:       KindTurnEnded,
			wantIsErr:      true,
			wantStopReason: "stream_disconnected",
			wantReasonSub:  "upstream reset",
		},
		{
			name:        "agent message delta via item.updated",
			line:        `{"type":"item.updated","turn_id":"turn_1","item":{"id":"m1","type":"agent_message","text":"Drafting patch"}}`,
			wantCount:   1,
			wantKind:    KindAssistantDelta,
			wantTextSub: "Drafting patch",
		},
		{
			name:        "agent message completed with content blocks",
			line:        `{"type":"item.completed","turn_id":"turn_1","item":{"id":"m1","type":"agent_message","content":[{"type":"output_text","text":"First line"},{"type":"output_text","text":"Second line"}]}}`,
			wantCount:   1,
			wantKind:    KindAssistantMessage,
			wantTextSub: "First line\nSecond line",
		},
		{
			name:        "explicit delta event",
			line:        `{"type":"item.agent_message.delta","turn_id":"turn_1","delta":"chunk-1"}`,
			wantCount:   1,
			wantKind:    KindAssistantDelta,
			wantTextSub: "chunk-1",
		},
		{
			name:        "response output text delta",
			line:        `{"type":"response.output_text.delta","turn_id":"turn_1","delta":"chunk-2"}`,
			wantCount:   1,
			wantKind:    KindAssistantDelta,
			wantTextSub: "chunk-2",
		},
		{
			name:        "user message item",
			line:        `{"type":"item.completed","turn_id":"turn_1","item":{"id":"u1","type":"user_message","text":"Run the tests"}}`,
			wantCount:   1,
			wantKind:    KindUserMessage,
			wantTextSub: "Run the tests",
		},
		{
			name:           "command execution started",
			line:           `{"type":"item.started","turn_id":"turn_1","item":{"id":"c1","type":"command_execution","command":["go","test","./..."],"status":"in_progress"}}`,
			wantCount:      1,
			wantKind:       KindToolCall,
			wantToolName:   "command_execution",
			wantSummarySub: "command_execution: go test ./...",
		},
		{
			name:           "command execution completed non-zero exit",
			line:           `{"type":"item.completed","turn_id":"turn_1","item":{"id":"c1","type":"command_execution","command":"go test ./...","aggregated_output":"FAIL","exit_code":1,"status":"completed"}}`,
			wantCount:      1,
			wantKind:       KindToolResult,
			wantIsErr:      true,
			wantToolName:   "command_execution",
			wantSummarySub: "(exit 1)",
		},
		{
			name:           "file change started multiple paths",
			line:           `{"type":"item.started","turn_id":"turn_1","item":{"id":"f1","type":"file_change","status":"in_progress","changes":[{"path":"a.go","kind":"update"},{"path":"b.go","kind":"add"}]}}`,
			wantCount:      1,
			wantKind:       KindToolCall,
			wantToolName:   "file_change",
			wantSummarySub: "file_change: update a.go (+1 more)",
		},
		{
			name:           "file change failed",
			line:           `{"type":"item.completed","turn_id":"turn_1","item":{"id":"f1","type":"file_change","status":"failed","changes":[{"path":"a.go","kind":"update"}]}}`,
			wantCount:      1,
			wantKind:       KindToolResult,
			wantIsErr:      true,
			wantToolName:   "file_change",
			wantSummarySub: "(failed)",
		},
		{
			name:           "mcp tool call started",
			line:           `{"type":"item.started","turn_id":"turn_1","item":{"id":"mcp1","type":"mcp_tool_call","server":"docs","tool":"search","arguments":{"q":"worklog"},"status":"in_progress"}}`,
			wantCount:      1,
			wantKind:       KindToolCall,
			wantToolName:   "docs/search",
			wantSummarySub: "docs/search (in_progress)",
		},
		{
			name:           "mcp tool call completed with error",
			line:           `{"type":"item.completed","turn_id":"turn_1","item":{"id":"mcp1","type":"mcp_tool_call","server":"docs","tool":"search","error":{"message":"timeout"},"status":"failed"}}`,
			wantCount:      1,
			wantKind:       KindToolResult,
			wantIsErr:      true,
			wantToolName:   "docs/search",
			wantSummarySub: "docs/search (failed)",
		},
		{
			name:           "web search item",
			line:           `{"type":"item.completed","turn_id":"turn_1","item":{"id":"ws1","type":"web_search","query":"example query","status":"completed"}}`,
			wantCount:      1,
			wantKind:       KindToolResult,
			wantToolName:   "web_search",
			wantSummarySub: "web_search: example query",
		},
		{
			name:      "reasoning item ignored",
			line:      `{"type":"item.completed","turn_id":"turn_1","item":{"id":"r1","type":"reasoning","text":"internal"}}`,
			wantCount: 0,
		},
		{
			name:      "todo list item ignored",
			line:      `{"type":"item.updated","turn_id":"turn_1","item":{"id":"t1","type":"todo_list"}}`,
			wantCount: 0,
		},
		{
			name:           "item error emits tool result error",
			line:           `{"type":"item.completed","turn_id":"turn_1","item":{"id":"e1","type":"error","message":"example hook warning"}}`,
			wantCount:      1,
			wantKind:       KindToolResult,
			wantIsErr:      true,
			wantToolName:   "error",
			wantSummarySub: "example hook warning",
		},
		{
			name:          "unknown item type falls back",
			line:          `{"type":"item.completed","turn_id":"turn_1","item":{"id":"x1","type":"future_item_v9","data":true}}`,
			wantCount:     1,
			wantKind:      KindRawFallback,
			wantReasonSub: "unknown_codex_item",
		},
		{
			name:          "missing item falls back",
			line:          `{"type":"item.completed","turn_id":"turn_1"}`,
			wantCount:     1,
			wantKind:      KindRawFallback,
			wantReasonSub: "invalid_codex_item",
		},
		{
			name:           "patch approval request elevated",
			line:           `{"type":"apply_patch_approval_request","turn_id":"turn_1","request_id":42,"call_id":"call_42","changes":[{"path":"README.md","kind":"update"}]}`,
			wantCount:      1,
			wantKind:       KindPermissionRequested,
			wantRisk:       RiskElevated,
			wantToolName:   "file_change",
			wantSummarySub: "file_change: update README.md",
		},
		{
			name:           "read approval request standard risk",
			line:           `{"type":"approval.requested","turn_id":"turn_1","request_id":"req-r1","tool_name":"read","tool_kind":"read","summary":"Read docs/studio-api.md"}`,
			wantCount:      1,
			wantKind:       KindPermissionRequested,
			wantRisk:       RiskStandard,
			wantToolName:   "read",
			wantSummarySub: "Read docs/studio-api.md",
		},
		{
			name:         "execute kind with read name stays elevated",
			line:         `{"type":"approval.requested","turn_id":"turn_1","request_id":"req-e1","tool_name":"read","tool_kind":"execute","command":"cat /etc/hosts"}`,
			wantCount:    1,
			wantKind:     KindPermissionRequested,
			wantRisk:     RiskElevated,
			wantToolName: "read",
		},
		{
			name:          "approval request without id falls back",
			line:          `{"type":"exec_approval_request","command":"ls"}`,
			wantCount:     1,
			wantKind:      KindRawFallback,
			wantReasonSub: "invalid_approval_request",
		},
		{
			name:         "approval resolved approve",
			line:         `{"type":"approval.resolved","turn_id":"turn_1","request_id":"req-r1","decision":"approved","option_id":"approve","by":"remote"}`,
			wantCount:    1,
			wantKind:     KindPermissionResolved,
			wantDecision: DecisionApprove,
		},
		{
			name:         "approval resolved deny",
			line:         `{"type":"approval.resolved","turn_id":"turn_1","request_id":"req-r1","decision":"declined","by":"local"}`,
			wantCount:    1,
			wantKind:     KindPermissionResolved,
			wantDecision: DecisionDeny,
		},
		{
			name:          "unknown event type falls back",
			line:          `{"type":"codex.v99.experimental","payload":{"k":"v"}}`,
			wantCount:     1,
			wantKind:      KindRawFallback,
			wantReasonSub: "unknown_codex_event",
		},
		{
			name:          "invalid json falls back",
			line:          `{broken`,
			wantCount:     1,
			wantKind:      KindRawFallback,
			wantReasonSub: "invalid_json",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			evs, err := adapter.DecodeLine([]byte(tc.line), now)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(evs) != tc.wantCount {
				t.Fatalf("event count = %d, want %d: %+v", len(evs), tc.wantCount, evs)
			}
			if tc.wantCount == 0 {
				return
			}
			ev := evs[0]
			if ev.Provider != "codex" {
				t.Errorf("provider = %q, want codex", ev.Provider)
			}
			if ev.Kind != tc.wantKind {
				t.Errorf("kind = %q, want %q", ev.Kind, tc.wantKind)
			}
			if ev.IsError != tc.wantIsErr {
				t.Errorf("isError = %v, want %v", ev.IsError, tc.wantIsErr)
			}
			if tc.wantRisk != "" && ev.Risk != tc.wantRisk {
				t.Errorf("risk = %q, want %q", ev.Risk, tc.wantRisk)
			}
			if tc.wantStopReason != "" && ev.StopReason != tc.wantStopReason {
				t.Errorf("stopReason = %q, want %q", ev.StopReason, tc.wantStopReason)
			}
			if tc.wantReasonSub != "" && !strings.Contains(ev.Reason, tc.wantReasonSub) {
				t.Errorf("reason = %q, want substring %q", ev.Reason, tc.wantReasonSub)
			}
			if tc.wantSummarySub != "" && !strings.Contains(ev.Summary, tc.wantSummarySub) {
				t.Errorf("summary = %q, want substring %q", ev.Summary, tc.wantSummarySub)
			}
			if tc.wantTextSub != "" && !strings.Contains(ev.Text, tc.wantTextSub) {
				t.Errorf("text = %q, want substring %q", ev.Text, tc.wantTextSub)
			}
			if tc.wantToolName != "" && ev.ToolName != tc.wantToolName {
				t.Errorf("toolName = %q, want %q", ev.ToolName, tc.wantToolName)
			}
			if tc.wantDecision != "" && ev.Decision != tc.wantDecision {
				t.Errorf("decision = %q, want %q", ev.Decision, tc.wantDecision)
			}
			if strings.Contains(ev.Summary, "\n") {
				t.Errorf("summary must be single-line: %q", ev.Summary)
			}
		})
	}
}

func TestCodexStreamTruncationEscapingAndLineBounds(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 30, 0, 0, time.UTC)
	heavyEscaped := strings.Repeat(`<>"`+"\n", 10<<10)
	heavyJSON, err := json.Marshal(map[string]any{
		"type":    "item.completed",
		"turn_id": "turn_heavy",
		"item": map[string]any{
			"id":                "cmd_heavy",
			"type":              "command_execution",
			"command":           "echo test",
			"aggregated_output": heavyEscaped + " Bearer supersecrettokenvalue999",
			"exit_code":         0,
			"status":            "completed",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	oversizedLine := `{"type":"item.completed","item":{"type":"agent_message","text":"` + strings.Repeat("é", MaxLineBytes) + `"}}`

	stream := strings.Join([]string{
		`{"type":"thread.started","thread_id":"thr_example_stream"}`,
		`{"type":"turn.started","turn_id":"turn_heavy"}`,
		string(heavyJSON),
		oversizedLine,
		`{"type":"future.event","secret":"sk-secretkeyvalue1234567890"}`,
		`{"type":"turn.completed","turn_id":"turn_heavy","usage":{"input_tokens":42,"output_tokens":13}}`,
	}, "\n") + "\n"

	evs, err := DecodeStream(Lookup("codex"), strings.NewReader(stream), func() time.Time { return now })
	if err != nil {
		t.Fatalf("DecodeStream: %v", err)
	}
	if len(evs) != 5 {
		t.Fatalf("expected 5 decoded events, got %d: %+v", len(evs), evs)
	}

	dir := t.TempDir()
	store := NewStore(dir, func() time.Time { return now })
	if _, err := store.AppendBatch(evs); err != nil {
		t.Fatalf("AppendBatch: %v", err)
	}

	raw, err := os.ReadFile(store.Path())
	if err != nil {
		t.Fatal(err)
	}
	for i, line := range bytes.Split(bytes.TrimRight(raw, "\n"), []byte("\n")) {
		if len(line)+1 > MaxLineBytes {
			t.Fatalf("events.jsonl line %d exceeded MaxLineBytes: %d > %d", i+1, len(line)+1, MaxLineBytes)
		}
		if bytes.Contains(line, []byte("supersecrettokenvalue999")) || bytes.Contains(line, []byte("sk-secretkeyvalue")) {
			t.Fatalf("events.jsonl line %d leaked secret", i+1)
		}
	}

	page, err := store.Read(0, 20)
	if err != nil {
		t.Fatalf("store.Read: %v", err)
	}
	if len(page.Events) != 5 {
		t.Fatalf("read back %d events, want 5", len(page.Events))
	}
	if page.Events[2].Kind != KindRawFallback || page.Events[2].Reason != "line_too_large" {
		t.Fatalf("oversized event = %+v, want raw.fallback line_too_large", page.Events[2])
	}
	if page.Events[3].Kind != KindRawFallback || page.Events[3].Reason != "unknown_codex_event" {
		t.Fatalf("unknown event = %+v, want raw.fallback unknown_codex_event", page.Events[3])
	}
	if page.Events[4].Kind != KindTurnEnded || !strings.Contains(page.Events[4].Summary, "usage: in=42 out=13") {
		t.Fatalf("turn end = %+v", page.Events[4])
	}
}
