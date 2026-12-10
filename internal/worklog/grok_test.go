package worklog

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestGrokBuildLookupAndRegistration(t *testing.T) {
	for _, alias := range []string{"cursor", "CURSOR", " cursor-cli ", "cursor-agent", "grok", "grok-build", "grok_build", "grokbuild"} {
		got := Lookup(alias)
		if got.Name() != "grok-build" || got.Provider() != "cursor" {
			t.Errorf("Lookup(%q) = %s/%s, want grok-build/cursor", alias, got.Name(), got.Provider())
		}
	}
	found := false
	for _, a := range Registered() {
		if a.Name() == "grok-build" && a.Provider() == "cursor" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("GrokBuildAdapter not present in Registered()")
	}
}

func TestGrokBuildDecodeTable(t *testing.T) {
	now := time.Date(2026, 12, 10, 1, 45, 0, 0, time.UTC)
	adapter := GrokBuildAdapter{}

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
		wantToolKind   string
		wantDecision   string
	}{
		{
			name:      "empty line",
			line:      "   ",
			wantCount: 0,
		},
		{
			name:      "system init starts turn",
			line:      `{"type":"system","subtype":"init","session_id":"00000000-0000-4000-8000-0000000000g1","model":"example-model"}`,
			wantCount: 1,
			wantKind:  KindTurnStarted,
		},
		{
			name:      "system non init ignored",
			line:      `{"type":"system","subtype":"notice","session_id":"00000000-0000-4000-8000-0000000000g1"}`,
			wantCount: 0,
		},
		{
			name:      "turn started",
			line:      `{"type":"turn.started","session_id":"00000000-0000-4000-8000-0000000000g1","turn_id":"turn_g1"}`,
			wantCount: 1,
			wantKind:  KindTurnStarted,
		},
		{
			name:        "user message array content",
			line:        `{"type":"user","session_id":"s1","message":{"role":"user","content":[{"type":"text","text":"Check the package."}]}}`,
			wantCount:   1,
			wantKind:    KindUserMessage,
			wantTextSub: "Check the package.",
		},
		{
			name:        "user message string content",
			line:        `{"type":"user","session_id":"s1","message":{"role":"user","content":"Run unit tests."}}`,
			wantCount:   1,
			wantKind:    KindUserMessage,
			wantTextSub: "Run unit tests.",
		},
		{
			name:        "assistant message content blocks",
			line:        `{"type":"assistant","session_id":"s1","message":{"role":"assistant","content":[{"type":"text","text":"Inspecting worklog."}]}}`,
			wantCount:   1,
			wantKind:    KindAssistantMessage,
			wantTextSub: "Inspecting worklog.",
		},
		{
			name:        "assistant partial delta",
			line:        `{"type":"assistant","subtype":"delta","session_id":"s1","message":{"role":"assistant","content":[{"type":"text","text":"chunk-1"}]}}`,
			wantCount:   1,
			wantKind:    KindAssistantDelta,
			wantTextSub: "chunk-1",
		},
		{
			name:        "explicit text delta",
			line:        `{"type":"assistant.delta","session_id":"s1","delta":"streaming text"}`,
			wantCount:   1,
			wantKind:    KindAssistantDelta,
			wantTextSub: "streaming text",
		},
		{
			name:           "shell tool call started",
			line:           `{"type":"tool_call","subtype":"started","call_id":"tc-1","session_id":"s1","tool_call":{"shellToolCall":{"args":{"command":"go test ./internal/worklog"}}}}`,
			wantCount:      1,
			wantKind:       KindToolCall,
			wantToolName:   "shell",
			wantToolKind:   "execute",
			wantSummarySub: "shell: go test ./internal/worklog",
		},
		{
			name:           "shell tool call completed success",
			line:           `{"type":"tool_call","subtype":"completed","call_id":"tc-1","session_id":"s1","tool_call":{"shellToolCall":{"args":{"command":"go test ./internal/worklog"},"result":{"success":{"stdout":"ok\n","exitCode":0}}}}}`,
			wantCount:      1,
			wantKind:       KindToolResult,
			wantToolName:   "shell",
			wantToolKind:   "execute",
			wantSummarySub: "exit 0",
		},
		{
			name:           "shell tool call completed error",
			line:           `{"type":"tool_call","subtype":"completed","call_id":"tc-2","session_id":"s1","tool_call":{"shellToolCall":{"args":{"command":"go test ./..."},"result":{"error":{"message":"failed","exitCode":1}}}}}`,
			wantCount:      1,
			wantKind:       KindToolResult,
			wantIsErr:      true,
			wantToolName:   "shell",
			wantToolKind:   "execute",
			wantSummarySub: "exit 1",
		},
		{
			name:           "shell tool call rejected",
			line:           `{"type":"tool_call","subtype":"completed","call_id":"tc-3","session_id":"s1","tool_call":{"shellToolCall":{"args":{"command":"rm -rf build"},"result":{"rejected":{"reason":"permission denied"}}}}}`,
			wantCount:      1,
			wantKind:       KindToolResult,
			wantIsErr:      true,
			wantToolName:   "shell",
			wantToolKind:   "execute",
			wantSummarySub: "rejected",
		},
		{
			name:           "read tool call started",
			line:           `{"type":"tool_call","subtype":"started","call_id":"tc-4","session_id":"s1","tool_call":{"readToolCall":{"args":{"path":"internal/worklog/adapter.go"}}}}`,
			wantCount:      1,
			wantKind:       KindToolCall,
			wantToolName:   "read",
			wantToolKind:   "read",
			wantSummarySub: "read: internal/worklog/adapter.go",
		},
		{
			name:           "write tool call completed",
			line:           `{"type":"tool_call","subtype":"completed","call_id":"tc-5","session_id":"s1","tool_call":{"writeToolCall":{"args":{"path":"internal/worklog/grok.go"},"result":{"success":{"bytes":120}}}}}`,
			wantCount:      1,
			wantKind:       KindToolResult,
			wantToolName:   "write",
			wantToolKind:   "edit",
			wantSummarySub: "write: internal/worklog/grok.go",
		},
		{
			name:           "mcp tool call started",
			line:           `{"type":"tool_call","subtype":"started","call_id":"tc-6","session_id":"s1","tool_call":{"mcpToolCall":{"args":{"server":"docs","tool":"search","query":"worklog"}}}}`,
			wantCount:      1,
			wantKind:       KindToolCall,
			wantToolName:   "docs/search",
			wantToolKind:   "mcp",
			wantSummarySub: "docs/search: worklog",
		},
		{
			name:           "function tool call started",
			line:           `{"type":"tool_call","subtype":"started","call_id":"tc-7","session_id":"s1","tool_call":{"function":{"name":"grep","arguments":"{\"pattern\":\"Lookup\"}"}}}`,
			wantCount:      1,
			wantKind:       KindToolCall,
			wantToolName:   "grep",
			wantToolKind:   "search",
			wantSummarySub: "grep: Lookup",
		},
		{
			name:           "flat tool call completed",
			line:           `{"type":"tool_call","subtype":"completed","call_id":"tc-8","session_id":"s1","tool_name":"edit","args":{"path":"docs/studio-api.md"},"result":{"ok":true}}`,
			wantCount:      1,
			wantKind:       KindToolResult,
			wantToolName:   "edit",
			wantToolKind:   "edit",
			wantSummarySub: "edit: docs/studio-api.md",
		},
		{
			name:          "invalid tool call falls back",
			line:          `{"type":"tool_call","subtype":"started","session_id":"s1"}`,
			wantCount:     1,
			wantKind:      KindRawFallback,
			wantReasonSub: "invalid_grok_tool_call",
		},
		{
			name:           "permission request read tool standard risk",
			line:           `{"type":"permission_request","session_id":"s1","request_id":"req-1","call_id":"tc-9","tool_name":"read","path":"README.md"}`,
			wantCount:      1,
			wantKind:       KindPermissionRequested,
			wantRisk:       RiskStandard,
			wantToolName:   "read",
			wantSummarySub: "read: README.md",
		},
		{
			name:           "permission request shell elevated risk",
			line:           `{"type":"permission_request","session_id":"s1","request_id":"req-2","call_id":"tc-10","tool_name":"shell","command":["rm","-rf","tmp"]}`,
			wantCount:      1,
			wantKind:       KindPermissionRequested,
			wantRisk:       RiskElevated,
			wantToolName:   "shell",
			wantSummarySub: "shell: rm -rf tmp",
		},
		{
			name:         "permission request unknown tool fails closed elevated",
			line:         `{"type":"approval.requested","session_id":"s1","request_id":"req-3","tool_name":"custom_mystery_op","reason":"unknown action"}`,
			wantCount:    1,
			wantKind:     KindPermissionRequested,
			wantRisk:     RiskElevated,
			wantToolName: "custom_mystery_op",
		},
		{
			name:         "permission request empty tool fails closed elevated",
			line:         `{"type":"permission.requested","session_id":"s1","request_id":"req-4","reason":"unspecified"}`,
			wantCount:    1,
			wantKind:     KindPermissionRequested,
			wantRisk:     RiskElevated,
			wantToolName: "approval",
		},
		{
			name:         "control request can_use_tool",
			line:         `{"type":"control_request","session_id":"s1","request_id":"cr-1","request":{"subtype":"can_use_tool","tool_name":"write","input":{"path":"a.go"}}}`,
			wantCount:    1,
			wantKind:     KindPermissionRequested,
			wantRisk:     RiskElevated,
			wantToolName: "write",
		},
		{
			name:          "permission request without id falls back",
			line:          `{"type":"permission_request","session_id":"s1","tool_name":"shell"}`,
			wantCount:     1,
			wantKind:      KindRawFallback,
			wantReasonSub: "invalid_approval_request",
		},
		{
			name:         "permission resolved approve",
			line:         `{"type":"permission_resolved","session_id":"s1","request_id":"req-2","decision":"approve","option_id":"approve","by":"local"}`,
			wantCount:    1,
			wantKind:     KindPermissionResolved,
			wantDecision: DecisionApprove,
		},
		{
			name:         "permission resolved unknown decision fails closed to deny",
			line:         `{"type":"approval.resolved","session_id":"s1","request_id":"req-2","decision":"maybe"}`,
			wantCount:    1,
			wantKind:     KindPermissionResolved,
			wantDecision: DecisionDeny,
		},
		{
			name:           "result success with snake_case usage",
			line:           `{"type":"result","subtype":"success","is_error":false,"session_id":"s1","usage":{"input_tokens":500,"cached_input_tokens":120,"output_tokens":75}}`,
			wantCount:      1,
			wantKind:       KindTurnEnded,
			wantStopReason: "success",
			wantSummarySub: "usage: in=500 cached=120 out=75",
		},
		{
			name:           "result success with camelCase usage",
			line:           `{"type":"result","subtype":"success","is_error":false,"session_id":"s1","usage":{"inputTokens":240,"cacheReadTokens":60,"outputTokens":40,"reasoningTokens":10}}`,
			wantCount:      1,
			wantKind:       KindTurnEnded,
			wantStopReason: "success",
			wantSummarySub: "usage: in=240 cached=60 out=40 reasoning=10",
		},
		{
			name:           "result with is_error true",
			line:           `{"type":"result","subtype":"error","is_error":true,"session_id":"s1","result":"turn failed"}`,
			wantCount:      1,
			wantKind:       KindTurnEnded,
			wantIsErr:      true,
			wantStopReason: "error",
			wantReasonSub:  "turn failed",
		},
		{
			name:           "top level error with structured object",
			line:           `{"type":"error","session_id":"s1","error":{"code":"stream_error","status":503,"message":"upstream unavailable"}}`,
			wantCount:      1,
			wantKind:       KindTurnEnded,
			wantIsErr:      true,
			wantStopReason: "stream_error",
			wantReasonSub:  "http 503",
		},
		{
			name:           "top level turn failed with string error",
			line:           `{"type":"turn.failed","session_id":"s1","code":"aborted","error":"interrupted by operator"}`,
			wantCount:      1,
			wantKind:       KindTurnEnded,
			wantIsErr:      true,
			wantStopReason: "aborted",
			wantReasonSub:  "interrupted by operator",
		},
		{
			name:      "thinking ignored",
			line:      `{"type":"thinking","subtype":"delta","session_id":"s1","text":"internal reasoning"}`,
			wantCount: 0,
		},
		{
			name:      "connection reconnecting ignored",
			line:      `{"type":"connection","subtype":"reconnecting","session_id":"s1","attempt":1}`,
			wantCount: 0,
		},
		{
			name:      "retry resuming ignored",
			line:      `{"type":"retry","subtype":"resuming","session_id":"s1"}`,
			wantCount: 0,
		},
		{
			name:          "unknown connection subtype falls back",
			line:          `{"type":"connection","subtype":"unexpected_state","session_id":"s1"}`,
			wantCount:     1,
			wantKind:      KindRawFallback,
			wantReasonSub: "unknown_grok_event",
		},
		{
			name:          "unknown event type falls back",
			line:          `{"type":"future.grok.v2","session_id":"s1","data":{"x":1}}`,
			wantCount:     1,
			wantKind:      KindRawFallback,
			wantReasonSub: "unknown_grok_event",
		},
		{
			name:          "malformed json falls back",
			line:          `{not valid json`,
			wantCount:     1,
			wantKind:      KindRawFallback,
			wantReasonSub: "invalid_json",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			evs, err := adapter.DecodeLine([]byte(tc.line), now)
			if err != nil {
				t.Fatalf("DecodeLine error: %v", err)
			}
			if len(evs) != tc.wantCount {
				t.Fatalf("event count = %d, want %d; evs=%+v", len(evs), tc.wantCount, evs)
			}
			if tc.wantCount == 0 {
				return
			}
			ev := evs[0]
			if ev.Provider != "cursor" {
				t.Errorf("provider = %q, want cursor", ev.Provider)
			}
			if tc.wantKind != "" && ev.Kind != tc.wantKind {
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
			if tc.wantToolKind != "" && ev.ToolKind != tc.wantToolKind {
				t.Errorf("toolKind = %q, want %q", ev.ToolKind, tc.wantToolKind)
			}
			if tc.wantDecision != "" && ev.Decision != tc.wantDecision {
				t.Errorf("decision = %q, want %q", ev.Decision, tc.wantDecision)
			}
		})
	}
}

func TestGrokBuildStreamAndBoundedStorage(t *testing.T) {
	now := time.Date(2026, 12, 10, 2, 0, 0, 0, time.UTC)
	oversized := `{"type":"assistant","session_id":"s1","message":{"content":[{"type":"text","text":"` + strings.Repeat("a", MaxLineBytes+1024) + `"}]}}`
	stream := strings.Join([]string{
		`{"type":"system","subtype":"init","session_id":"00000000-0000-4000-8000-0000000000g9"}`,
		`{"type":"assistant","session_id":"00000000-0000-4000-8000-0000000000g9","message":{"content":[{"type":"text","text":"Using token ghp_abcdefghijklmnopqrstuvwxyz123456"}]}}`,
		oversized,
		`{"type":"future.unknown","payload":"ok"}`,
		`{"type":"result","subtype":"success","is_error":false,"session_id":"00000000-0000-4000-8000-0000000000g9","usage":{"input_tokens":10,"output_tokens":5}}`,
	}, "\n") + "\n"

	evs, err := DecodeStream(Lookup("grok-build"), strings.NewReader(stream), func() time.Time { return now })
	if err != nil {
		t.Fatalf("DecodeStream: %v", err)
	}
	if len(evs) != 5 {
		t.Fatalf("decoded %d events, want 5: %+v", len(evs), evs)
	}
	if strings.Contains(evs[1].Text, "ghp_") {
		t.Fatalf("secret leaked in text: %q", evs[1].Text)
	}
	if evs[2].Kind != KindRawFallback || evs[2].Reason != "line_too_large" || len(evs[2].Raw) > MaxRawBytes {
		t.Fatalf("oversized line did not degrade safely: %+v", evs[2])
	}
	if evs[3].Kind != KindRawFallback || evs[3].Reason != "unknown_grok_event" {
		t.Fatalf("unknown frame did not degrade safely: %+v", evs[3])
	}

	store := NewStore(t.TempDir(), func() time.Time { return now })
	if _, err := store.AppendBatch(evs); err != nil {
		t.Fatalf("AppendBatch: %v", err)
	}
	info, err := os.Stat(store.Path())
	if err != nil {
		t.Fatalf("stat events.jsonl: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("events.jsonl mode = %o, want 0600", info.Mode().Perm())
	}
	raw, err := os.ReadFile(store.Path())
	if err != nil {
		t.Fatalf("read events.jsonl: %v", err)
	}
	for i, line := range bytes.Split(bytes.TrimSpace(raw), []byte("\n")) {
		if len(line)+1 > MaxLineBytes {
			t.Fatalf("line %d exceeds MaxLineBytes (%d > %d)", i, len(line)+1, MaxLineBytes)
		}
		var ev Event
		if err := json.Unmarshal(line, &ev); err != nil {
			t.Fatalf("line %d invalid json: %v", i, err)
		}
	}

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 5; j++ {
				if _, err := store.Read(0, 50); err != nil {
					t.Errorf("concurrent Read: %v", err)
				}
			}
		}()
	}
	wg.Wait()
}
