package runner

import (
	"testing"

	"github.com/looptender/looptender/internal/decide"
)

func TestClaude429WithAnUnfamiliarCodeNeedsASecondSign(t *testing.T) {
	const rejected = `{"type":"rate_limit_event","rate_limit_info":{"status":"rejected"}}` + "\n"
	const spoken = `{"type":"assistant","error":"rate_limit"}` + "\n"
	result := func(extra string) string {
		return `{"type":"result","subtype":"success","is_error":true,"terminal_reason":"example_new_reason","api_error_status":429` + extra + `}`
	}
	for name, c := range map[string]struct {
		out  string
		want decide.ErrorClass
	}{
		"no code":                      {result(""), decide.ErrRateLimit},
		"a new code":                   {result(`,"api_error":"example_new_code"`), decide.ErrUnknown},
		"a new code and a limit event": {rejected + result(`,"api_error":"example_new_code"`), decide.ErrRateLimit},
		"a new code and a limit error": {spoken + result(`,"api_error":"example_new_code"`), decide.ErrRateLimit},
	} {
		if got := claudeSpec.Read(Status{Stdout: []byte(c.out), ExitCode: 1}).Class; got != c.want {
			t.Errorf("turn, %s: %s", name, got)
		}
		if got := judgeClaudeProbe([]byte(c.out), 1); got.OK || got.Class != c.want {
			t.Errorf("check, %s: %+v", name, got)
		}
	}
}

func TestCodex429WithAnUnfamiliarCodeNeedsASecondSign(t *testing.T) {
	for name, c := range map[string]struct {
		out  string
		want decide.ErrorClass
	}{
		"no code":                {`{"type":"turn.failed","error":{"status":429}}`, decide.ErrRateLimit},
		"a new code":             {`{"type":"turn.failed","error":{"code":"example_new_code","status":429}}`, decide.ErrUnknown},
		"a new code and a type":  {`{"type":"turn.failed","error":{"code":"example_new_code","type":"usage_limit_reached","status":429}}`, decide.ErrRateLimit},
		"the known pair":         {`{"type":"turn.failed","error":{"code":"rate_limit_exceeded","type":"tokens","status":429}}`, decide.ErrRateLimit},
		"spread over two events": {`{"type":"error","status":429}` + "\n" + `{"type":"turn.failed","error":{"code":"example_new_code"}}`, decide.ErrUnknown},
		"a later limit code":     {`{"type":"error","status":429,"code":"example_new_code"}` + "\n" + `{"type":"turn.failed","error":{"type":"usage_limit_reached"}}`, decide.ErrRateLimit},
	} {
		if got := ParseCodexEvents([]byte(c.out)); got.Class != c.want || !got.Failed {
			t.Errorf("%s: %+v", name, got)
		}
	}
}
