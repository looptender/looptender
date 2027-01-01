package runner

import (
	"testing"

	"github.com/looptender/looptender/internal/decide"
)

func TestClaudeRestrictionScope(t *testing.T) {
	result := func(fields string) string {
		return `{"type":"result","subtype":"error_during_execution","is_error":true,"session_id":"00000000-0000-4000-8000-000000000001"` + fields + `}`
	}
	assistant := func(code string) string { return `{"type":"assistant","error":"` + code + `"}` }
	for name, tc := range map[string]struct {
		out  string
		want decide.HoldScope
	}{
		"billing in the result":            {result(`,"api_error":"billing_error","api_error_status":402`), decide.HoldAccount},
		"billing in the stream":            {assistant("billing_error") + "\n" + result(""), decide.HoldAccount},
		"billing with a 403":               {result(`,"api_error":"billing_error","api_error_status":403`), decide.HoldProvider},
		"on hold beside billing":           {result(`,"terminal_reason":"billing_error","api_error":"account_on_hold"`), decide.HoldProvider},
		"on hold after billing, streamed":  {assistant("billing_error") + "\n" + assistant("account_on_hold") + "\n" + result(""), decide.HoldProvider},
		"on hold streamed, billing result": {assistant("account_on_hold") + "\n" + result(`,"api_error":"billing_error"`), decide.HoldProvider},
	} {
		r := claudeSpec.Read(Status{Phase: Finished, ExitCodeKnown: true, ExitCode: 1, Stdout: []byte(tc.out)})
		if got := decide.RestrictionScope(r.Class, r.Evidence, true); r.Class != decide.ErrRestricted || got != tc.want {
			t.Errorf("%s: class %s scope %q, want %q; evidence %+v", name, r.Class, got, tc.want, r.Evidence)
		}
	}
}

func TestCodexRestrictionScope(t *testing.T) {
	for name, tc := range map[string]struct {
		events string
		want   decide.HoldScope
	}{
		"billing":                {`{"type":"turn.failed","error":{"code":"billing_error","status":402}}`, decide.HoldAccount},
		"on hold beside it":      {`{"type":"turn.failed","code":"billing_error","error":{"code":"account_on_hold"}}`, decide.HoldProvider},
		"on hold in a later one": {`{"type":"error","code":"billing_error"}` + "\n" + `{"type":"turn.failed","error":{"code":"account_on_hold"}}`, decide.HoldProvider},
		"on hold in an earlier":  {`{"type":"error","code":"account_on_hold"}` + "\n" + `{"type":"turn.failed","error":{"code":"billing_error"}}`, decide.HoldProvider},
	} {
		o := ParseCodexEvents([]byte(tc.events))
		if got := decide.RestrictionScope(o.Class, o.Evidence, true); o.Class != decide.ErrRestricted || got != tc.want {
			t.Errorf("%s: class %s scope %q, want %q; evidence %+v", name, o.Class, got, tc.want, o.Evidence)
		}
	}
}

func TestAnAccountOnHoldIsKeptOverAnAmbiguousRefusal(t *testing.T) {
	for name, events := range map[string]string{
		"beside it":     `{"type":"turn.failed","code":"permission_error","error":{"code":"account_on_hold"}}`,
		"in a later":    `{"type":"error","code":"permission_error"}` + "\n" + `{"type":"turn.failed","error":{"code":"account_on_hold"}}`,
		"in an earlier": `{"type":"error","code":"account_on_hold"}` + "\n" + `{"type":"turn.failed","error":{"code":"permission_error"}}`,
	} {
		if o := ParseCodexEvents([]byte(events)); decide.NarrowRestriction(o.Evidence, true, false) != decide.NarrowRealRestriction {
			t.Errorf("codex, %s: evidence %+v", name, o.Evidence)
		}
	}
	for name, fields := range map[string]string{
		"beside a permission code": `"terminal_reason":"permission_error","api_error":"account_on_hold","api_error_status":403`,
		"beside a general code":    `"terminal_reason":"api_error","api_error":"account_on_hold","api_error_status":403`,
	} {
		out := `{"type":"result","subtype":"error_during_execution","is_error":true,"session_id":"00000000-0000-4000-8000-000000000001",` + fields + `}`
		r := claudeSpec.Read(Status{Phase: Finished, ExitCodeKnown: true, ExitCode: 1, Stdout: []byte(out)})
		if r.Class != decide.ErrRestricted || decide.NarrowRestriction(r.Evidence, true, false) != decide.NarrowRealRestriction {
			t.Errorf("claude, %s: %s evidence %+v", name, r.Class, r.Evidence)
		}
	}
}
