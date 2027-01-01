package runner

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
)

func TestClaudeUnrecognizedShapes(t *testing.T) {
	known, ok := ParseClaudeResult([]byte(`{"type":"result","subtype":"success","is_error":false,"session_id":"00000000-0000-4000-8000-000000000001","stop_reason":"end_turn","terminal_reason":"completed"}`))
	if !ok {
		t.Fatalf("ParseClaudeResult(known) failed")
	}
	if shapes := known.UnrecognizedShapes(); len(shapes) != 0 {
		t.Fatalf("known Claude result produced unrecognized shapes: %+v", shapes)
	}

	raw := `{"type":"result","subtype":"future_subtype","is_error":true,"session_id":"00000000-0000-4000-8000-000000000002","stop_reason":"future_stop","terminal_reason":"future_terminal","api_error":"future_api_code"}`
	r, ok := ParseClaudeResult([]byte(raw))
	if !ok {
		t.Fatalf("ParseClaudeResult(unknown) failed")
	}
	if r.Class() != decide.ErrUnknown {
		t.Fatalf("Class() = %q, want %q", r.Class(), decide.ErrUnknown)
	}
	want := []adapter.UnrecognizedShape{
		{Source: "claude_result", Kind: "enum_value", Key: "subtype:future_subtype"},
		{Source: "claude_result", Kind: "enum_value", Key: "stop_reason:future_stop"},
		{Source: "claude_result", Kind: "enum_value", Key: "terminal_reason:future_terminal"},
		{Source: "claude_result", Kind: "error_code", Key: "api_error:future_api_code"},
	}
	if got := r.UnrecognizedShapes(); !reflect.DeepEqual(got, want) {
		t.Fatalf("UnrecognizedShapes() = %+v, want %+v", got, want)
	}
}

func TestATurnStoppedByItsSpendingCapIsRecognized(t *testing.T) {
	stopped := func(reason string) ClaudeResult {
		t.Helper()
		r, ok := ParseClaudeResult([]byte(`{"type":"result","subtype":"error_max_budget_usd","is_error":true,"api_error_status":null,"session_id":"00000000-0000-4000-8000-000000000001","stop_reason":"tool_use","terminal_reason":"` + reason + `"}`))
		if !ok {
			t.Fatalf("ParseClaudeResult(%s) failed", reason)
		}
		return r
	}
	r := stopped("budget_exhausted")
	if shapes := r.UnrecognizedShapes(); len(shapes) != 0 {
		t.Errorf("a turn stopped by its cap produced unrecognized shapes: %+v", shapes)
	}
	if r.Class() != decide.ErrUnknown {
		t.Errorf("a turn stopped by its cap is classed %q, want %q", r.Class(), decide.ErrUnknown)
	}
	want := []adapter.UnrecognizedShape{{Source: "claude_result", Kind: "enum_value", Key: "terminal_reason:budget_example"}}
	if got := stopped("budget_example").UnrecognizedShapes(); !reflect.DeepEqual(got, want) {
		t.Errorf("an unknown reason beside a known subtype: %+v, want %+v", got, want)
	}
}

func TestCodexUnrecognizedShapes(t *testing.T) {
	known := ParseCodexEvents([]byte(
		`{"type":"thread.started","thread_id":"00000000-0000-4000-8000-0000000000c1"}` + "\n" +
			`{"type":"turn.started"}` + "\n" +
			`{"type":"item.completed","item":{"id":"item_0","type":"agent_message","text":"done"}}` + "\n" +
			`{"type":"turn.completed","usage":{"input_tokens":1,"output_tokens":1}}`,
	))
	if len(known.UnrecognizedShapes) != 0 {
		t.Fatalf("known Codex events produced unrecognized shapes: %+v", known.UnrecognizedShapes)
	}

	raw := `{"type":"thread.started","thread_id":"00000000-0000-4000-8000-0000000000c2"}` + "\n" +
		`{"type":"future.stream_delta","seq":1}` + "\n" +
		`{"type":"future.stream_delta","seq":2}` + "\n" +
		`{"type":"turn.failed","code":"future_top_code","error":{"code":"future_err_code","type":"future_err_type"}}`
	o := ParseCodexEvents([]byte(raw))
	if o.Class != decide.ErrUnknown {
		t.Fatalf("Class = %q, want %q", o.Class, decide.ErrUnknown)
	}
	want := []adapter.UnrecognizedShape{
		{Source: "codex_events", Kind: "event_type", Key: "future.stream_delta"},
		{Source: "codex_events", Kind: "error_code", Key: "code:future_top_code"},
		{Source: "codex_events", Kind: "error_code", Key: "code:future_err_code"},
		{Source: "codex_events", Kind: "error_code", Key: "type:future_err_type"},
	}
	if !reflect.DeepEqual(o.UnrecognizedShapes, want) {
		t.Fatalf("UnrecognizedShapes = %+v, want %+v", o.UnrecognizedShapes, want)
	}
}

func TestHeadlessObserveExposesUnrecognizedShapes(t *testing.T) {
	dir := t.TempDir()
	writeTurn := func(stdout, exit string) {
		t.Helper()
		rec := `{"pid":1,"stopKey":"k","startedAt":"` + time.Date(2026, 4, 1, 10, 0, 0, 0, time.UTC).Format(time.RFC3339) + `","argv0":"absent"}`
		if err := os.WriteFile(filepath.Join(dir, "run.json"), []byte(rec), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "stdout"), []byte(stdout), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "exit"), []byte(exit+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	h := NewClaude(config.Claude{CLI: "claude"}, dir)
	writeTurn(`{"type":"result","subtype":"future_mode","is_error":true,"session_id":"00000000-0000-4000-8000-000000000003","api_error":"future_code"}`, "1")

	obs, err := h.Observe(context.Background())
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if obs.State != decide.Error || obs.ErrorClass != decide.ErrUnknown {
		t.Fatalf("obs = (%q, %q), want (error, unknown)", obs.State, obs.ErrorClass)
	}
	want := []adapter.UnrecognizedShape{
		{Source: "claude_result", Kind: "enum_value", Key: "subtype:future_mode"},
		{Source: "claude_result", Kind: "error_code", Key: "api_error:future_code"},
	}
	if got := h.UnrecognizedShapes(); !reflect.DeepEqual(got, want) {
		t.Fatalf("UnrecognizedShapes() = %+v, want %+v", got, want)
	}

	writeTurn(`{"type":"result","subtype":"success","is_error":false,"session_id":"00000000-0000-4000-8000-000000000003","stop_reason":"end_turn","terminal_reason":"completed","total_cost_usd":0,"usage":{"input_tokens":1,"output_tokens":1}}`, "0")
	if _, err := h.Observe(context.Background()); err != nil {
		t.Fatalf("Observe(clean): %v", err)
	}
	if got := h.UnrecognizedShapes(); len(got) != 0 {
		t.Fatalf("UnrecognizedShapes() after clean turn = %+v, want empty", got)
	}
}
