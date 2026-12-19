package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
)

func TestParseClaudeCredentialSourceAllowlist(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "none",
			raw:  `{"type":"system","subtype":"init","apiKeySource":"none"}`,
			want: "none",
		},
		{
			name: "user",
			raw:  `{"type":"system","subtype":"init","apiKeySource":"user"}`,
			want: "user",
		},
		{
			name: "project",
			raw:  `{"type":"system","subtype":"init","apiKeySource":"project"}`,
			want: "project",
		},
		{
			name: "org",
			raw:  `{"type":"system","subtype":"init","apiKeySource":"org"}`,
			want: "org",
		},
		{
			name: "temporary",
			raw:  `{"type":"system","subtype":"init","apiKeySource":"temporary"}`,
			want: "temporary",
		},
		{
			name: "oauth",
			raw:  `{"type":"system","subtype":"init","apiKeySource":"oauth"}`,
			want: "oauth",
		},
		{
			name: "apiKeyHelper canonical",
			raw:  `{"type":"system","subtype":"init","apiKeySource":"apiKeyHelper"}`,
			want: "apiKeyHelper",
		},
		{
			name: "apiKeyHelper case normalized",
			raw:  `{"type":"system","subtype":"init","apiKeySource":"apikeyhelper"}`,
			want: "apiKeyHelper",
		},
		{
			name: "ANTHROPIC_API_KEY canonical",
			raw:  `{"type":"system","subtype":"init","apiKeySource":"ANTHROPIC_API_KEY"}`,
			want: "ANTHROPIC_API_KEY",
		},
		{
			name: "ANTHROPIC_API_KEY case normalized",
			raw:  `{"type":"system","subtype":"init","apiKeySource":"anthropic_api_key"}`,
			want: "ANTHROPIC_API_KEY",
		},
		{
			name: "env",
			raw:  `{"type":"system","subtype":"init","apiKeySource":"env"}`,
			want: "env",
		},
		{
			name: "bedrock",
			raw:  `{"type":"system","subtype":"init","apiKeySource":"bedrock"}`,
			want: "bedrock",
		},
		{
			name: "vertex",
			raw:  `{"type":"system","subtype":"init","apiKeySource":"vertex"}`,
			want: "vertex",
		},
		{
			name: "foundry",
			raw:  `{"type":"system","subtype":"init","apiKeySource":"foundry"}`,
			want: "foundry",
		},
		{
			name: "jsonl stream init followed by result",
			raw:  `{"type":"system","subtype":"init","apiKeySource":"ANTHROPIC_API_KEY"}` + "\n" + `{"type":"result","subtype":"success","is_error":false}`,
			want: "ANTHROPIC_API_KEY",
		},
		{
			name: "drops secret or email",
			raw:  `{"type":"system","subtype":"init","apiKeySource":"sk-ant-example-secret-123"}`,
			want: "",
		},
		{
			name: "drops filesystem path",
			raw:  `{"type":"system","subtype":"init","apiKeySource":"/home/example/.claude/credentials.json"}`,
			want: "",
		},
		{
			name: "drops non-string value",
			raw:  `{"type":"system","subtype":"init","apiKeySource":{"nested":"env"}}`,
			want: "",
		},
		{
			name: "ignores non-init object",
			raw:  `{"type":"result","subtype":"success","apiKeySource":"ANTHROPIC_API_KEY"}`,
			want: "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ParseClaudeCredentialSource([]byte(tc.raw)); got != tc.want {
				t.Fatalf("ParseClaudeCredentialSource() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestHeadlessClaudeCredentialSourceAndBareAuthClassification(t *testing.T) {
	writeTurn := func(t *testing.T, dir, stdout, exit string) {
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

	for _, tc := range []struct {
		name       string
		stdout     string
		exit       string
		wantState  decide.State
		wantClass  decide.ErrorClass
		wantSource string
	}{
		{
			name:       "bare-style failure with apiKeySource none classifies as auth",
			stdout:     `{"type":"system","subtype":"init","apiKeySource":"none"}` + "\n" + `{"type":"result","subtype":"error_during_execution","is_error":true,"session_id":"00000000-0000-4000-8000-000000000011"}`,
			exit:       "1",
			wantState:  decide.Error,
			wantClass:  decide.ErrAuth,
			wantSource: "none",
		},
		{
			name:       "healthy turn with apiKeySource none stays idle",
			stdout:     `{"type":"system","subtype":"init","apiKeySource":"none"}` + "\n" + `{"type":"result","subtype":"success","is_error":false,"stop_reason":"end_turn","session_id":"00000000-0000-4000-8000-000000000012"}`,
			exit:       "0",
			wantState:  decide.Idle,
			wantClass:  decide.ErrNone,
			wantSource: "none",
		},
		{
			name:       "healthy turn with apiKeySource ANTHROPIC_API_KEY exposes source",
			stdout:     `{"type":"system","subtype":"init","apiKeySource":"ANTHROPIC_API_KEY"}` + "\n" + `{"type":"result","subtype":"success","is_error":false,"stop_reason":"end_turn","session_id":"00000000-0000-4000-8000-000000000013"}`,
			exit:       "0",
			wantState:  decide.Idle,
			wantClass:  decide.ErrNone,
			wantSource: "ANTHROPIC_API_KEY",
		},
		{
			name:       "refusal with apiKeySource none preserves refused precedence",
			stdout:     `{"type":"system","subtype":"init","apiKeySource":"none"}` + "\n" + `{"type":"result","subtype":"error_during_execution","is_error":true,"stop_reason":"refusal","session_id":"00000000-0000-4000-8000-000000000014"}`,
			exit:       "1",
			wantState:  decide.Error,
			wantClass:  decide.ErrRefused,
			wantSource: "none",
		},
		{
			name:       "restricted with apiKeySource none preserves restricted precedence",
			stdout:     `{"type":"system","subtype":"init","apiKeySource":"none"}` + "\n" + `{"type":"result","subtype":"error_during_execution","is_error":true,"api_error":"account_on_hold","session_id":"00000000-0000-4000-8000-000000000015"}`,
			exit:       "1",
			wantState:  decide.Error,
			wantClass:  decide.ErrRestricted,
			wantSource: "none",
		},
		{
			name:       "rate limit with apiKeySource none preserves rate_limit",
			stdout:     `{"type":"system","subtype":"init","apiKeySource":"none"}` + "\n" + `{"type":"result","subtype":"error_during_execution","is_error":true,"api_error_status":429,"session_id":"00000000-0000-4000-8000-000000000016"}`,
			exit:       "1",
			wantState:  decide.Error,
			wantClass:  decide.ErrRateLimit,
			wantSource: "none",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeTurn(t, dir, tc.stdout, tc.exit)
			h := NewClaude(config.Claude{CLI: "claude"}, dir)
			obs, err := h.Observe(context.Background())
			if err != nil {
				t.Fatalf("Observe: %v", err)
			}
			if obs.State != tc.wantState || obs.ErrorClass != tc.wantClass {
				t.Fatalf("obs = (%q, %q), want (%q, %q)", obs.State, obs.ErrorClass, tc.wantState, tc.wantClass)
			}
			var reader adapter.CredentialSourceReader = h
			if got := reader.LastCredentialSource(); got != tc.wantSource {
				t.Fatalf("LastCredentialSource() = %q, want %q", got, tc.wantSource)
			}
		})
	}

	t.Run("cleared on subsequent observe without init", func(t *testing.T) {
		dir := t.TempDir()
		h := NewClaude(config.Claude{CLI: "claude"}, dir)
		writeTurn(t, dir, `{"type":"system","subtype":"init","apiKeySource":"apiKeyHelper"}`+"\n"+`{"type":"result","subtype":"success","is_error":false,"stop_reason":"end_turn","session_id":"00000000-0000-4000-8000-000000000017"}`, "0")
		if _, err := h.Observe(context.Background()); err != nil {
			t.Fatalf("Observe(1): %v", err)
		}
		if got := h.LastCredentialSource(); got != "apiKeyHelper" {
			t.Fatalf("LastCredentialSource(1) = %q, want apiKeyHelper", got)
		}
		writeTurn(t, dir, `{"type":"result","subtype":"success","is_error":false,"stop_reason":"end_turn","session_id":"00000000-0000-4000-8000-000000000017"}`, "0")
		if _, err := h.Observe(context.Background()); err != nil {
			t.Fatalf("Observe(2): %v", err)
		}
		if got := h.LastCredentialSource(); got != "" {
			t.Fatalf("LastCredentialSource(2) = %q, want empty", got)
		}
	})
}
