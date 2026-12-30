package runner

import (
	"context"
	"reflect"
	"testing"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
)

const grokPrintInit = `{"type":"system","subtype":"init","session_id":"` + cursorSession + `","apiKeySource":"oauth","model":"example-model","cwd":"/example/project","permissionMode":"default","tools":[],"slash_commands":[],"mcp_servers":[],"skills":[],"uuid":"00000000-0000-4000-8000-0000000000d1"}`

const grokPrintAssistant = `{"type":"assistant","message":{"id":"msg_example","type":"message","role":"assistant","model":"example-model","content":[{"type":"text","text":"fictional reply"}],"stop_reason":"refusal","stop_sequence":null,"usage":{}},"parent_tool_use_id":null,"session_id":"` + cursorSession + `","uuid":"00000000-0000-4000-8000-0000000000d2"}`

func grokPrintResult(fields string) string {
	return `{"type":"result",` + fields + `,"duration_ms":1,"duration_api_ms":1,"num_turns":1,"total_cost_usd":0.0,"usage":{},"modelUsage":{},"session_id":"` + cursorSession + `","uuid":"00000000-0000-4000-8000-0000000000d3"}`
}

func TestGrokPrintTurnReadsARefusalOnlyFromTheResultRecord(t *testing.T) {
	refusal := grokPrintResult(`"subtype":"error_during_execution","is_error":true,"stop_reason":"refusal","errors":["fictional detail"]`)
	for _, tc := range []struct {
		name, result, exit string
		state              decide.State
		class              decide.ErrorClass
		code               string
	}{
		{"finished", grokPrintResult(`"subtype":"success","is_error":false,"result":"fictional reply","stop_reason":"end_turn"`), "0", decide.Idle, decide.ErrNone, "unavailable"},
		{"refused_as_observed", refusal, "0", decide.Error, decide.ErrRefused, "refusal"},
		{"refused_marked_success", grokPrintResult(`"subtype":"success","is_error":false,"result":"","stop_reason":"refusal"`), "0", decide.Error, decide.ErrRefused, "refusal"},
		{"refused_but_exit_1", refusal, "1", decide.Error, decide.ErrUnknown, "unavailable"},
		{"error_with_no_stop_reason", grokPrintResult(`"subtype":"error_during_execution","is_error":true,"stop_reason":null,"errors":["refusal"]`), "0", decide.Error, decide.ErrUnknown, "unavailable"},
		{"stop_reason_not_a_string", grokPrintResult(`"subtype":"error_during_execution","is_error":true,"stop_reason":["refusal"]`), "0", decide.Error, decide.ErrUnknown, "unavailable"},
		{"another_stop_reason", grokPrintResult(`"subtype":"error_during_execution","is_error":true,"stop_reason":"max_tokens"`), "0", decide.Error, decide.ErrUnknown, "unavailable"},
		{"refusal_only_in_text", grokPrintResult(`"subtype":"error_during_execution","is_error":true,"stop_reason":"cancelled","result":"refusal","errors":["stop_reason refusal"]`), "0", decide.Error, decide.ErrUnknown, "unavailable"},
		{"two_results", refusal + "\n" + refusal, "0", decide.Error, decide.ErrUnknown, "unavailable"},
		{"no_result", "", "0", decide.Error, decide.ErrUnknown, "unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			output := grokPrintInit + "\n" + grokPrintAssistant + "\n"
			if tc.result != "" {
				output += tc.result + "\n"
			}
			c, _, _ := cursorFixture(t, output, tc.exit, false)
			if err := c.Send(context.Background(), "fixture", adapter.ModeAuto); err != nil {
				t.Fatal(err)
			}
			waitFor(t, c.dir, Finished)
			obs, err := c.Observe(context.Background())
			if err != nil || obs.State != tc.state || obs.ErrorClass != tc.class || obs.Evidence.Code != tc.code {
				t.Fatalf("state=%s class=%s code=%s err=%v", obs.State, obs.ErrorClass, obs.Evidence.Code, err)
			}
			if saved, err := c.dir.InspectSession(); err != nil || saved != cursorSession {
				t.Fatalf("saved session %q %v", saved, err)
			}
		})
	}
}

func TestGrokBinaryIsAskedForTheFormatThatCarriesTheStopReason(t *testing.T) {
	for _, tc := range []struct{ name, version, format string }{
		{"grok_binary", "grok 1.2.3 (0123456789ab) [stable]", "streaming-messages-json"},
		{"agent_cli", "", "stream-json"},
		{"grok_without_build", "grok 1.2.3", "stream-json"},
		{"unreadable", "not a version", "stream-json"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, capture, _ := cursorFixture(t, cursorSuccess, "0", false)
			c.cfg.Env["KEEPGOING_CURSOR_FIXTURE_VERSION"] = tc.version
			if err := c.Send(context.Background(), "fixture", adapter.ModeAuto); err != nil {
				t.Fatal(err)
			}
			if got := readCursorCapture(t, capture).Args; !reflect.DeepEqual(got, []string{"-p", "--output-format", tc.format, "--model", "example-model"}) {
				t.Fatalf("argv %q", got)
			}
			waitFor(t, c.dir, Finished)
		})
	}
}
