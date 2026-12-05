package runner

import (
	"github.com/looptender/looptender/internal/decide"
	"testing"
)

func TestClaudeStructuredFailureOverridesExitZero(t *testing.T) {
	for _, tc := range []struct {
		name, fields string
		class        decide.ErrorClass
	}{
		{"limit", `"api_error_status":429`, decide.ErrRateLimit},
		{"authentication", `"api_error_status":401`, decide.ErrAuth},
		{"restriction", `"api_error_status":403`, decide.ErrRestricted},
		{"overload", `"api_error_status":529`, decide.ErrOverloaded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := []byte(`{"type":"result","subtype":"success","is_error":false,` + tc.fields + `}`)
			r := claudeSpec.Read(Status{Phase: Finished, ExitCodeKnown: true, ExitCode: 0, Stdout: out})
			if r.Completed || r.Class != tc.class {
				t.Errorf("reading: %+v", r)
			}
			p := judgeClaudeProbe(out, 0)
			if p.OK || p.Class != tc.class {
				t.Errorf("probe: %+v", p)
			}
		})
	}
}

// A CLI that is not logged in never reaches the API: the result has subtype
// "success", no status, and names the failure in api_error.
func TestClaudeNotLoggedInIsAnAuthFailure(t *testing.T) {
	out := []byte(`{"type":"result","subtype":"success","is_error":true,"api_error_status":null,"api_error":"no_credential","terminal_reason":"api_error","stop_reason":"stop_sequence"}`)
	p := judgeClaudeProbe(out, 1)
	if p.OK || p.Class != decide.ErrAuth || p.Detail != "subtype=success api_error=no_credential" {
		t.Errorf("probe: %+v", p)
	}
	r := claudeSpec.Read(Status{Phase: Finished, ExitCodeKnown: true, ExitCode: 1, Stdout: out})
	if r.Completed || r.Class != decide.ErrAuth {
		t.Errorf("reading: %+v", r)
	}
	// A code this build does not know stays unknown and is still shown.
	p = judgeClaudeProbe([]byte(`{"type":"result","subtype":"success","is_error":true,"api_error":"fictional_code"}`), 1)
	if p.OK || p.Class != decide.ErrUnknown || p.Detail != "subtype=success api_error=fictional_code" {
		t.Errorf("unknown code: %+v", p)
	}
}
