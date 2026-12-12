package ask

import (
	"strings"
	"testing"
)

func TestExplainGivesAShortReasonForEveryFailure(t *testing.T) {
	cases := []struct {
		outcome Outcome
		class   string
		reason  string
		detail  string
	}{
		{Answered, "", "", ""},
		{Unavailable, "program", "Program not found", "~/.local/bin"},
		{Unavailable, "start", "Could not start", "not counted"},
		{Unavailable, "account", "Account not configured", "not counted"},
		{Unavailable, "provider", "Provider not supported", "not counted"},
		{Unknown, "tools", "Could not prepare", "not counted"},
		{Unknown, "tool_restriction", "Stopped: other tools loaded", "read-only"},
		{Unknown, "auth", "Sign-in failed", "Accounts"},
		{Unknown, "network", "Network error", "not retried"},
		{Unknown, "example_class", "Unknown error", "(example_class)"},
		{Unknown, "", "Unknown error", "never retried"},
		{TimeCap, "", "Timed out", "time cap"},
		{AtLimit, "", "At its limit", "resets"},
		{Refused, "", "Refused", "not tried on another route"},
		{ToolCap, "", "Read limit reached", "reads"},
		{Stopped, "", "Stopped", "stopped"},
	}
	for _, c := range cases {
		reason, detail := Explain(c.outcome, c.class)
		if reason != c.reason || !strings.Contains(detail, c.detail) {
			t.Errorf("Explain(%q, %q) = %q, %q; want %q and a detail containing %q", c.outcome, c.class, reason, detail, c.reason, c.detail)
		}
	}
}

func TestAStartFailureIsNotCounted(t *testing.T) {
	f := newFixture(t, []Route{haiku, sonnet},
		stubTurn{result: EngineResult{Outcome: Unavailable, ErrorClass: "start", NotStarted: true}},
		stubTurn{result: answered(`{"parts":[{"t":"fictional"}]}`)})
	ex := f.ask(t, "what needs me?", "", "")
	if ex.Outcome != Unavailable || ex.ErrorClass != "start" || ex.Reason != "Could not start" || ex.Detail == "" {
		t.Fatalf("exchange = %+v", ex)
	}
	if n := len(f.engine.seen); n != 1 {
		t.Fatalf("a start failure moved to the next route: %d turns", n)
	}
	if st := f.svc.Status(); st.Today != 0 || len(st.ByAccount) != 0 {
		t.Fatalf("a start failure was counted: today %d, by account %+v", st.Today, st.ByAccount)
	}
	if u, _ := LoadUsage(f.dir); len(u.Limits) != 0 {
		t.Fatalf("a start failure was recorded as a limit: %+v", u.Limits)
	}
}

func TestAMissingProgramIsNotCountedAndNeverRuns(t *testing.T) {
	f := newFixture(t, []Route{haiku}, stubTurn{result: answered(`{"parts":[{"t":"fictional"}]}`)})
	f.svc.accounts = func(id string) (Account, error) {
		return Account{ID: id, Label: "Example " + id, Provider: "claude-code", NoProgram: true}, nil
	}
	ex := f.ask(t, "what needs me?", "", "")
	if ex.Outcome != Unavailable || ex.ErrorClass != "program" || ex.Reason != "Program not found" {
		t.Fatalf("exchange = %+v", ex)
	}
	if len(f.engine.seen) != 0 {
		t.Fatal("the engine ran without a program")
	}
	if st := f.svc.Status(); st.Today != 0 {
		t.Fatalf("counted: %d", st.Today)
	}
}

func TestAStartedTurnThatFailsIsCounted(t *testing.T) {
	f := newFixture(t, []Route{haiku}, stubTurn{result: EngineResult{Outcome: Unknown, ErrorClass: "network"}})
	ex := f.ask(t, "what needs me?", "", "")
	if ex.Reason != "Network error" {
		t.Fatalf("exchange = %+v", ex)
	}
	if st := f.svc.Status(); st.Today != 1 || len(st.ByAccount) != 1 || st.ByAccount[0].Questions != 1 {
		t.Fatalf("a turn that reached the provider was not counted: %+v", st)
	}
}
