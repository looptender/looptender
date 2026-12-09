package worklog

import (
	"strings"
	"testing"
	"time"
)

type adapterContractCase struct {
	name           string
	adapter        EventAdapter
	turnStartLine  string
	assistantLine  string
	toolCallLine   string
	toolResultLine string
	permissionLine string
	expectPermRisk string
	turnEndLine    string
	unknownLine    string
	secretLine     string
	expectFallback bool
}

func TestAdapterContracts(t *testing.T) {
	now := time.Date(2026, 12, 8, 4, 15, 0, 0, time.UTC)
	cases := []adapterContractCase{
		{
			name:           "acp",
			adapter:        ACPAdapter{},
			turnStartLine:  `{"jsonrpc":"2.0","id":"open-1","result":{"sessionId":"sess-example-1"}}`,
			assistantLine:  `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"sess-example-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Working on slice 1."}}}}`,
			toolCallLine:   `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"sess-example-1","update":{"sessionUpdate":"tool_call","toolCallId":"tc-1","title":"Read config","kind":"read","status":"in_progress","locations":[{"path":"internal/config/config.go"}],"rawInput":{"path":"internal/config/config.go"}}}}`,
			toolResultLine: `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"sess-example-1","update":{"sessionUpdate":"tool_call_update","toolCallId":"tc-1","title":"Read config","kind":"read","status":"completed","rawOutput":{"ok":true}}}}`,
			permissionLine: `{"jsonrpc":"2.0","id":"perm-7","method":"session/request_permission","params":{"sessionId":"sess-example-1","toolCall":{"toolCallId":"tc-2","title":"Run go test","kind":"execute","rawInput":{"command":"go test ./..."}},"options":[{"optionId":"allow_once","name":"Allow once","kind":"allow_once"},{"optionId":"reject_once","name":"Reject","kind":"reject_once"}]}}`,
			expectPermRisk: RiskElevated,
			turnEndLine:    `{"jsonrpc":"2.0","id":"prompt-1","result":{"stopReason":"end_turn"}}`,
			unknownLine:    `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"sess-example-1","update":{"sessionUpdate":"future_acp_event_v2","detail":"new"}}}`,
			secretLine:     `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"sess-example-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Key ghp_abcdefghijklmnopqrstuvwxyz123456"}}}}`,
		},
		{
			name:           "claude-code",
			adapter:        ClaudeAdapter{},
			turnStartLine:  `{"type":"system","subtype":"init","session_id":"sess-claude-1"}`,
			assistantLine:  `{"type":"assistant","session_id":"sess-claude-1","message":{"content":[{"type":"text","text":"Checked the files."}]}}`,
			toolCallLine:   `{"type":"assistant","session_id":"sess-claude-1","message":{"content":[{"type":"tool_use","id":"tu-1","name":"Bash","input":{"command":"go test ./internal/worklog"}}]}}`,
			toolResultLine: `{"type":"user","session_id":"sess-claude-1","message":{"content":[{"type":"tool_result","tool_use_id":"tu-1","content":"PASS\nok","is_error":false}]}}`,
			permissionLine: `{"type":"control_request","session_id":"sess-claude-1","request_id":"cr-9","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"rm -rf build"}}}`,
			expectPermRisk: RiskElevated,
			turnEndLine:    `{"type":"result","subtype":"success","session_id":"sess-claude-1","is_error":false,"stop_reason":"end_turn"}`,
			unknownLine:    `{"type":"future_claude_frame","payload":{"x":1}}`,
			secretLine:     `{"type":"assistant","session_id":"sess-claude-1","message":{"content":[{"type":"text","text":"Token sk-ant-abcdefghijklmnop1234"}]}}`,
		},
		{
			name:           "codex",
			adapter:        CodexAdapter{},
			turnStartLine:  `{"type":"turn.started","thread_id":"thr_example_codex_1","turn_id":"turn_1"}`,
			assistantLine:  `{"type":"item.completed","turn_id":"turn_1","item":{"id":"item_1","type":"agent_message","text":"Checked the codex fixtures."}}`,
			toolCallLine:   `{"type":"item.started","turn_id":"turn_1","item":{"id":"item_2","type":"command_execution","command":"go test ./internal/worklog","status":"in_progress"}}`,
			toolResultLine: `{"type":"item.completed","turn_id":"turn_1","item":{"id":"item_2","type":"command_execution","command":"go test ./internal/worklog","aggregated_output":"PASS\n","exit_code":0,"status":"completed"}}`,
			permissionLine: `{"type":"exec_approval_request","turn_id":"turn_1","request_id":"ap-4","call_id":"item_3","command":["rm","-rf","tmp"],"reason":"clean temporary files"}`,
			expectPermRisk: RiskElevated,
			turnEndLine:    `{"type":"turn.completed","turn_id":"turn_1","usage":{"input_tokens":120,"cached_input_tokens":40,"output_tokens":35}}`,
			unknownLine:    `{"type":"future.codex.event","detail":{"v":2}}`,
			secretLine:     `{"type":"item.completed","turn_id":"turn_1","item":{"id":"item_4","type":"agent_message","text":"Key sk-abcdefghijklmnop123456"}}`,
		},
		{
			name:           "grok-build",
			adapter:        GrokBuildAdapter{},
			turnStartLine:  `{"type":"system","subtype":"init","session_id":"00000000-0000-4000-8000-0000000000g1"}`,
			assistantLine:  `{"type":"assistant","session_id":"00000000-0000-4000-8000-0000000000g1","message":{"role":"assistant","content":[{"type":"text","text":"Checked the grok build fixtures."}]}}`,
			toolCallLine:   `{"type":"tool_call","subtype":"started","call_id":"gc-1","session_id":"00000000-0000-4000-8000-0000000000g1","tool_call":{"shellToolCall":{"args":{"command":"go test ./internal/worklog"}}}}`,
			toolResultLine: `{"type":"tool_call","subtype":"completed","call_id":"gc-1","session_id":"00000000-0000-4000-8000-0000000000g1","tool_call":{"shellToolCall":{"args":{"command":"go test ./internal/worklog"},"result":{"success":{"stdout":"PASS\n","exitCode":0}}}}}`,
			permissionLine: `{"type":"permission_request","session_id":"00000000-0000-4000-8000-0000000000g1","request_id":"gp-4","call_id":"gc-2","tool_name":"shell","command":"rm -rf build","reason":"clean build output"}`,
			expectPermRisk: RiskElevated,
			turnEndLine:    `{"type":"result","subtype":"success","is_error":false,"session_id":"00000000-0000-4000-8000-0000000000g1","usage":{"input_tokens":180,"output_tokens":45}}`,
			unknownLine:    `{"type":"future.grok.event","detail":{"v":2}}`,
			secretLine:     `{"type":"assistant","session_id":"00000000-0000-4000-8000-0000000000g1","message":{"role":"assistant","content":[{"type":"text","text":"Key sk-abcdefghijklmnop123456"}]}}`,
		},
		{
			name:           "raw-fallback",
			adapter:        NewFallbackAdapter("other-harness"),
			unknownLine:    `{"event":"anything","secret":"AIzaSyDummyKeyValue1234567890abcd"}`,
			expectFallback: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.expectFallback {
				evs, err := tc.adapter.DecodeLine([]byte(tc.unknownLine), now)
				if err != nil || len(evs) != 1 || evs[0].Kind != KindRawFallback {
					t.Fatalf("fallback decode: err=%v evs=%+v", err, evs)
				}
				if strings.Contains(evs[0].Raw, "AIzaSy") {
					t.Fatalf("fallback did not redact secret: %q", evs[0].Raw)
				}
				return
			}

			evs, err := tc.adapter.DecodeLine([]byte(tc.turnStartLine), now)
			if err != nil || len(evs) != 1 || evs[0].Kind != KindTurnStarted {
				t.Fatalf("turn start: err=%v evs=%+v", err, evs)
			}

			evs, err = tc.adapter.DecodeLine([]byte(tc.assistantLine), now)
			if err != nil || len(evs) != 1 || (evs[0].Kind != KindAssistantMessage && evs[0].Kind != KindAssistantDelta) || evs[0].Text == "" {
				t.Fatalf("assistant: err=%v evs=%+v", err, evs)
			}

			evs, err = tc.adapter.DecodeLine([]byte(tc.toolCallLine), now)
			if err != nil || len(evs) != 1 || evs[0].Kind != KindToolCall || evs[0].Summary == "" || strings.Contains(evs[0].Summary, "\n") {
				t.Fatalf("tool call: err=%v evs=%+v", err, evs)
			}

			evs, err = tc.adapter.DecodeLine([]byte(tc.toolResultLine), now)
			if err != nil || len(evs) != 1 || evs[0].Kind != KindToolResult || evs[0].Summary == "" || strings.Contains(evs[0].Summary, "\n") {
				t.Fatalf("tool result: err=%v evs=%+v", err, evs)
			}

			evs, err = tc.adapter.DecodeLine([]byte(tc.permissionLine), now)
			if err != nil || len(evs) != 1 || evs[0].Kind != KindPermissionRequested {
				t.Fatalf("permission: err=%v evs=%+v", err, evs)
			}
			if evs[0].RequestID == "" || evs[0].Digest == "" || evs[0].Risk != tc.expectPermRisk || len(evs[0].Options) == 0 {
				t.Fatalf("permission fields: %+v", evs[0])
			}

			evs, err = tc.adapter.DecodeLine([]byte(tc.turnEndLine), now)
			if err != nil || len(evs) != 1 || evs[0].Kind != KindTurnEnded || evs[0].IsError {
				t.Fatalf("turn end: err=%v evs=%+v", err, evs)
			}

			evs, err = tc.adapter.DecodeLine([]byte(tc.unknownLine), now)
			if err != nil || len(evs) != 1 || evs[0].Kind != KindRawFallback || evs[0].Reason == "" || evs[0].Raw == "" {
				t.Fatalf("unknown degradation: err=%v evs=%+v", err, evs)
			}

			evs, err = tc.adapter.DecodeLine([]byte("not json at all"), now)
			if err != nil || len(evs) != 1 || evs[0].Kind != KindRawFallback {
				t.Fatalf("malformed degradation: err=%v evs=%+v", err, evs)
			}

			evs, err = tc.adapter.DecodeLine([]byte(tc.secretLine), now)
			if err != nil || len(evs) != 1 || strings.Contains(evs[0].Text, "ghp_") || strings.Contains(evs[0].Text, "sk-ant-") || strings.Contains(evs[0].Text, "sk-abcd") {
				t.Fatalf("secret redaction failed: %+v", evs)
			}

			oversized := strings.Repeat("x", MaxLineBytes+128)
			evs, err = tc.adapter.DecodeLine([]byte(oversized), now)
			if err != nil || len(evs) != 1 || evs[0].Kind != KindRawFallback || len(evs[0].Raw) > MaxRawBytes {
				t.Fatalf("oversized bounding failed: err=%v evs=%+v", err, evs)
			}
		})
	}
}

func TestACPPermissionRiskDefaultsElevated(t *testing.T) {
	now := time.Date(2026, 12, 8, 4, 20, 0, 0, time.UTC)
	readPerm := `{"jsonrpc":"2.0","id":1,"method":"session/request_permission","params":{"sessionId":"s1","toolCall":{"toolCallId":"tc-1","title":"Read README","kind":"read"},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"}]}}`
	unknownPerm := `{"jsonrpc":"2.0","id":2,"method":"session/request_permission","params":{"sessionId":"s1","toolCall":{"toolCallId":"tc-2","title":"Custom op","kind":"mystery_kind"},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"}]}}`

	evs, err := (ACPAdapter{}).DecodeLine([]byte(readPerm), now)
	if err != nil || len(evs) != 1 || evs[0].Risk != RiskStandard {
		t.Fatalf("read permission risk: %+v %v", evs, err)
	}
	evs, err = (ACPAdapter{}).DecodeLine([]byte(unknownPerm), now)
	if err != nil || len(evs) != 1 || evs[0].Risk != RiskElevated {
		t.Fatalf("unknown permission risk must default elevated: %+v %v", evs, err)
	}
}
