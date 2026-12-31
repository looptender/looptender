package runner

import (
	"bytes"
	"encoding/json"

	"github.com/looptender/looptender/internal/adapter"
)

func claudeFormat(turn Status) []adapter.UnrecognizedShape {
	const source = "claude_result"
	line, found := lastClaudeResultLine(turn.Stdout)
	if !found {
		if turn.ExitCode != 0 || len(bytes.TrimSpace(turn.Stdout)) == 0 {
			return nil
		}
		return []adapter.UnrecognizedShape{adapter.MissingField(source, "result")}
	}
	var said struct {
		IsError json.RawMessage `json:"is_error"`
		Usage   json.RawMessage `json:"usage"`
	}
	_ = json.Unmarshal(line, &said)
	finished := turn.ExitCode == 0 && string(said.IsError) == "false"
	out := adapter.CheckFields(source, "", line,
		adapter.Field{Name: "subtype", Types: "string", Required: true},
		adapter.Field{Name: "is_error", Types: "boolean", Required: true},
		adapter.Field{Name: "session_id", Types: "string", Required: true},
		adapter.Field{Name: "api_error_status", Types: "number string"},
		adapter.Field{Name: "api_error", Types: "string"},
		adapter.Field{Name: "terminal_reason", Types: "string"},
		adapter.Field{Name: "stop_reason", Types: "string"},
		adapter.Field{Name: "modelUsage", Types: "object"},
		adapter.Field{Name: "total_cost_usd", Types: "number", Required: finished},
		adapter.Field{Name: "usage", Types: "object", Required: finished})
	return append(out, adapter.CheckFields(source, "usage", said.Usage,
		adapter.Field{Name: "input_tokens", Types: "number", Required: finished},
		adapter.Field{Name: "output_tokens", Types: "number", Required: finished},
		adapter.Field{Name: "cache_read_input_tokens", Types: "number"},
		adapter.Field{Name: "cache_creation_input_tokens", Types: "number"})...)
}

func lastClaudeResultLine(stdout []byte) ([]byte, bool) {
	whole := bytes.TrimSpace(stdout)
	lines := bytes.Split(whole, []byte("\n"))
	for i := len(lines) - 1; i >= 0; i-- {
		if isClaudeResult(lines[i]) {
			return lines[i], true
		}
	}
	return whole, len(lines) > 1 && isClaudeResult(whole)
}

func isClaudeResult(raw []byte) bool {
	var line struct {
		Type json.RawMessage `json:"type"`
	}
	return bytes.Contains(raw, []byte(`"result"`)) && json.Unmarshal(raw, &line) == nil && string(line.Type) == `"result"`
}

func codexFormat(eventType string, line []byte) []adapter.UnrecognizedShape {
	const source = "codex_events"
	var said struct {
		Error json.RawMessage `json:"error"`
		Usage json.RawMessage `json:"usage"`
	}
	switch eventType {
	case "thread.started":
		return adapter.CheckFields(source, eventType, line, adapter.Field{Name: "thread_id", Types: "string", Required: true})
	case "turn.completed":
		_ = json.Unmarshal(line, &said)
		return append(adapter.CheckFields(source, eventType, line, adapter.Field{Name: "usage", Types: "object", Required: true}),
			adapter.CheckFields(source, "usage", said.Usage,
				adapter.Field{Name: "input_tokens", Types: "number", Required: true},
				adapter.Field{Name: "output_tokens", Types: "number", Required: true},
				adapter.Field{Name: "cached_input_tokens", Types: "number"},
				adapter.Field{Name: "cache_write_input_tokens", Types: "number"},
				adapter.Field{Name: "reasoning_output_tokens", Types: "number"})...)
	case "turn.failed", "error":
		_ = json.Unmarshal(line, &said)
		return append(adapter.CheckFields(source, eventType, line,
			adapter.Field{Name: "error", Types: "object"},
			adapter.Field{Name: "code", Types: "string"},
			adapter.Field{Name: "status", Types: "number"}),
			adapter.CheckFields(source, eventType+".error", said.Error,
				adapter.Field{Name: "code", Types: "string"},
				adapter.Field{Name: "type", Types: "string"},
				adapter.Field{Name: "status", Types: "number"})...)
	}
	return nil
}

func codexEndMissing(turn Status, o CodexOutcome) []adapter.UnrecognizedShape {
	if turn.ExitCode != 0 || o.Completed || o.Failed || len(bytes.TrimSpace(turn.Stdout)) == 0 {
		return nil
	}
	return []adapter.UnrecognizedShape{adapter.MissingField("codex_events", "turn.completed")}
}
