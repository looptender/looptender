package runner

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
)

func turnEndOf(t *testing.T, build func(dir string) *Headless, out, exit string) (decide.Observation, bool) {
	t.Helper()
	dir := t.TempDir()
	for name, content := range map[string]string{"run.json": `{"pid":1,"stopKey":"k","startedAt":"2026-01-01T00:00:00Z","argv0":"absent"}`, "exit": exit + "\n", "stdout": out} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	h := build(dir)
	obs, err := h.Observe(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return obs, h.TellsTurnEnd()
}

func TestOnlyAPlainClaudeSuccessIsANormalEnd(t *testing.T) {
	const id = `"session_id":"00000000-0000-4000-8000-000000000001"`
	claude := func(dir string) *Headless { return NewClaude(config.Claude{CLI: "absent"}, dir) }
	for name, tc := range map[string]struct {
		fields, exit string
		want         bool
	}{
		"a plain success":                      {`"subtype":"success","is_error":false,"stop_reason":"end_turn","terminal_reason":"completed"`, "0", true},
		"a plain success with no reason given": {`"subtype":"success","is_error":false,"stop_reason":"end_turn"`, "0", true},
		"an error during execution":            {`"subtype":"error_during_execution","is_error":false,"stop_reason":"end_turn"`, "0", false},
		"a turn limit":                         {`"subtype":"error_max_turns","is_error":false,"stop_reason":"end_turn"`, "0", false},
		"a budget limit":                       {`"subtype":"error_max_budget_usd","is_error":false,"stop_reason":"end_turn"`, "0", false},
		"an aborted stream":                    {`"subtype":"success","is_error":false,"stop_reason":"end_turn","terminal_reason":"aborted_streaming"`, "0", false},
		"aborted tools":                        {`"subtype":"success","is_error":false,"stop_reason":"end_turn","terminal_reason":"aborted_tools"`, "0", false},
		"a token limit":                        {`"subtype":"success","is_error":false,"stop_reason":"max_tokens"`, "0", false},
		"a refusal":                            {`"subtype":"success","is_error":false,"stop_reason":"refusal"`, "0", false},
		"a stop sequence":                      {`"subtype":"success","is_error":false,"stop_reason":"stop_sequence"`, "0", false},
		"no stop reason":                       {`"subtype":"success","is_error":false,"stop_reason":null`, "0", false},
		"a value not known here":               {`"subtype":"success","is_error":false,"stop_reason":"end_turn","terminal_reason":"example_reason"`, "0", false},
		"no subtype":                           {`"is_error":false,"stop_reason":"end_turn"`, "0", false},
		"an API status":                        {`"subtype":"success","is_error":false,"stop_reason":"end_turn","api_error_status":418`, "0", false},
		"an API error code":                    {`"subtype":"success","is_error":false,"stop_reason":"end_turn","api_error":"example_error"`, "0", false},
		"a marked error":                       {`"subtype":"success","is_error":true,"stop_reason":"end_turn"`, "0", false},
		"a nonzero exit":                       {`"subtype":"success","is_error":false,"stop_reason":"end_turn"`, "1", false},
	} {
		obs, tells := turnEndOf(t, claude, `{"type":"result",`+id+`,`+tc.fields+`}`, tc.exit)
		if !tells || obs.TurnCompletedAt.IsZero() == tc.want {
			t.Errorf("%s: normal end = %v, want %v (%s)", name, !obs.TurnCompletedAt.IsZero(), tc.want, obs.State)
		}
	}
}

func TestOnlyACompletedCodexTurnIsANormalEnd(t *testing.T) {
	const start = `{"type":"thread.started","thread_id":"00000000-0000-4000-8000-0000000000aa"}` + "\n"
	codex := func(dir string) *Headless { return NewCodex(config.Codex{CLI: "absent"}, dir) }
	for name, tc := range map[string]struct {
		out, exit string
		want      bool
	}{
		"completed":                     {start + `{"type":"turn.completed"}`, "0", true},
		"completed, exit 1":             {start + `{"type":"turn.completed"}`, "1", false},
		"completed, then failed":        {start + `{"type":"turn.completed"}` + "\n" + `{"type":"turn.failed","error":{"code":"example"}}`, "0", false},
		"a policy block, then complete": {start + `{"type":"error","code":"cyberPolicy"}` + "\n" + `{"type":"turn.completed"}`, "0", false},
		"no ending":                     {start, "0", false},
	} {
		if obs, tells := turnEndOf(t, codex, tc.out, tc.exit); !tells || obs.TurnCompletedAt.IsZero() == tc.want {
			t.Errorf("%s: normal end = %v, want %v (%s)", name, !obs.TurnCompletedAt.IsZero(), tc.want, obs.State)
		}
	}
}

func TestACustomAgentTellsOnlyWhenItsFinishedRuleReadsAField(t *testing.T) {
	for name, tc := range map[string]struct {
		finished config.Match
		out      string
		tells    bool
		want     bool
	}{
		"a field that matches":        {config.Match{Field: "status", Equals: []string{"ok"}}, `{"status":"ok"}`, true, true},
		"a field that does not match": {config.Match{Field: "status", Equals: []string{"ok"}}, `{"status":"stopped"}`, true, false},
		"an exit code alone":          {config.Match{ExitCodes: []int{0}}, `{"status":"ok"}`, false, false},
	} {
		build := func(dir string) *Headless {
			c := config.Custom{Name: "example-agent", Definition: config.Definition{Finished: tc.finished}}
			c.Definition.Output.Format, c.Definition.Output.MaxBytes = "json", 1<<20
			spec, set := specFromDefinition(c)
			return &Headless{dir: Dir(dir), spec: spec, set: set}
		}
		obs, tells := turnEndOf(t, build, tc.out, "0")
		if tells != tc.tells || obs.TurnCompletedAt.IsZero() == tc.want {
			t.Errorf("%s: tells = %v, normal end = %v; want %v and %v (%s)", name, tells, !obs.TurnCompletedAt.IsZero(), tc.tells, tc.want, obs.State)
		}
	}
}
