package runner

import (
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
)

func TestHeadlessTurnsCarryAnUnfamiliarError(t *testing.T) {
	code := decide.UnfamiliarError{Code: "example_new_code"}
	for name, c := range map[string]struct {
		out  string
		want decide.UnfamiliarError
	}{
		"a new code":             {`{"type":"result","subtype":"success","is_error":true,"api_error":"example_new_code"}`, code},
		"a new code in the turn": {`{"type":"assistant","error":"example_new_code"}` + "\n" + `{"type":"result","subtype":"error_during_execution","is_error":true}`, code},
		"a known end":            {`{"type":"result","subtype":"error_max_turns","is_error":true,"terminal_reason":"max_turns"}`, decide.UnfamiliarError{}},
		"a server error":         {`{"type":"result","subtype":"success","is_error":true,"api_error":"example_new_code","api_error_status":500}`, decide.UnfamiliarError{}},
	} {
		if got := claudeSpec.Read(Status{Stdout: []byte(c.out), ExitCode: 1}); got.Class != decide.ErrUnknown || got.Unfamiliar != c.want {
			t.Errorf("claude, %s: %s %+v", name, got.Class, got.Unfamiliar)
		}
	}
	for name, c := range map[string]struct {
		out  string
		want decide.UnfamiliarError
	}{
		"a new code":              {`{"type":"turn.failed","error":{"code":"example_new_code","status":400}}`, code},
		"a new code, then a bare": {`{"type":"error","code":"example_new_code"}` + "\n" + `{"type":"turn.failed","error":{}}`, code},
		"a server error":          {`{"type":"turn.failed","error":{"code":"example_new_code","status":503}}`, decide.UnfamiliarError{}},
		"no code":                 {`{"type":"turn.failed","error":{}}`, decide.UnfamiliarError{}},
	} {
		if got := ParseCodexEvents([]byte(c.out)); got.Unfamiliar != c.want {
			t.Errorf("codex, %s: %+v", name, got.Unfamiliar)
		}
	}
	d := config.Definition{Capabilities: config.CustomCapabilities{StructuredErrors: true}, Errors: &config.CustomErrors{Field: "code", Classes: map[string]string{"example_known": "unknown"}}}
	for value, want := range map[string]decide.UnfamiliarError{"example_new_code": code, "example_known": {}} {
		result := map[string]any{"code": value}
		class, detail, ok := definedErrorClass(d, result, 1, true)
		if got := definedUnfamiliar(d, result, class, detail); !ok || got != want {
			t.Errorf("custom, %s: %+v", value, got)
		}
	}
}
