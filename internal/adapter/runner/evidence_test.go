package runner

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
)

func TestHeadlessResultEvidence(t *testing.T) {
	for _, kind := range []string{"claude", "codex"} {
		for _, exit := range []string{"1", "invalid"} {
			dir := t.TempDir()
			body := `{"type":"result","is_error":true,"api_error_status":503,"subtype":"connection_error","result":"SECRET_BODY"}`
			if kind == "codex" {
				body = `{"type":"turn.failed","error":{"code":"connection_error","status":503,"message":"SECRET_BODY"}}`
			}
			for name, value := range map[string]string{"run.json": `{"pid":0}`, "exit": exit, "stdout": body} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0600); err != nil {
					t.Fatal(err)
				}
			}
			var o decide.Observation
			var err error
			if kind == "claude" {
				o, err = NewClaude(config.Claude{}, dir).Observe(context.Background())
			} else {
				o, err = NewCodex(config.Codex{}, dir).Observe(context.Background())
			}
			if err != nil || o.Evidence.HTTPStatus == nil || *o.Evidence.HTTPStatus != 503 || o.Evidence.Code != "connection_error" {
				t.Fatal(kind, o, err)
			}
			if (o.Evidence.ExitCode != nil) != (exit == "1") {
				t.Fatal("invented exit status", o)
			}
		}
	}
}

func TestClaudeInvalidStatusIsNotRecordedAsHTTP(t *testing.T) {
	for _, v := range []any{429.5, "SECRET_BODY", 999.0} {
		d := (ClaudeResult{APIErrorStatus: v}).evidence(Status{})
		if d.HTTPStatus != nil || d.Code != "unavailable" {
			t.Fatal(d)
		}
	}
}

func TestCodexUnknownErrorPreservesStructuredEvidenceAndNeverFailsOver(t *testing.T) {
	for _, code := range []string{
		"model_not_found", "unsupported_model", "invalid_model",
		"invalid_request_error", "not_found_error", "bad_request",
		"billing_error", "context_length_exceeded", "api_error",
		"server_error", "internal_server_error",
	} {
		if got := adapter.ClassifyCode(code); got != decide.ErrUnknown {
			t.Fatalf("ClassifyCode(%q) = %q, want %q", code, got, decide.ErrUnknown)
		}
	}

	for _, tc := range []struct {
		name         string
		stdout       string
		exit         string
		wantSource   string
		wantCategory string
		wantCode     string
		wantHTTP     *int
		wantExit     *int
	}{
		{
			name:         "turn failed with model_not_found and status",
			stdout:       `{"type":"thread.started","thread_id":"thr_example_1"}` + "\n" + `{"type":"turn.failed","error":{"type":"invalid_request_error","code":"model_not_found","status":400,"message":"SECRET_MODEL_MSG"}}`,
			exit:         "1",
			wantSource:   "codex_events",
			wantCategory: "invalid_request_error",
			wantCode:     "model_not_found",
			wantHTTP:     intPtr(400),
			wantExit:     intPtr(1),
		},
		{
			name:         "earlier structured error preserved past prose-only turn.failed",
			stdout:       `{"type":"thread.started","thread_id":"thr_example_2"}` + "\n" + `{"type":"error","code":"unsupported_model","status":400,"message":"SECRET_ERR"}` + "\n" + `{"type":"turn.failed","error":{"message":"SECRET_FOLLOWUP"}}`,
			exit:         "1",
			wantSource:   "codex_events",
			wantCategory: "unavailable",
			wantCode:     "unsupported_model",
			wantHTTP:     intPtr(400),
			wantExit:     intPtr(1),
		},
		{
			name:         "raw secrets scrubbed to unavailable",
			stdout:       `{"type":"turn.failed","error":{"type":"SECRET_TYPE","code":"SECRET_CODE","message":"SECRET_MSG"}}`,
			exit:         "1",
			wantSource:   "codex_events",
			wantCategory: "unavailable",
			wantCode:     "unavailable",
			wantExit:     intPtr(1),
		},
		{
			name:         "non-zero exit with no recognized stdout events",
			stdout:       "plain stderr or unrecognized line",
			exit:         "2",
			wantSource:   "runner_exit",
			wantCategory: "unavailable",
			wantCode:     "unavailable",
			wantExit:     intPtr(2),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, value := range map[string]string{"run.json": `{"pid":0}`, "exit": tc.exit, "stdout": tc.stdout} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0600); err != nil {
					t.Fatal(err)
				}
			}
			o, err := NewCodex(config.Codex{}, dir).Observe(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if o.State != decide.Error || o.ErrorClass != decide.ErrUnknown {
				t.Fatalf("got state=%q class=%q, want error/unknown", o.State, o.ErrorClass)
			}
			if o.Evidence.Source != tc.wantSource || o.Evidence.Category != tc.wantCategory || o.Evidence.Code != tc.wantCode {
				t.Fatalf("evidence=%+v", o.Evidence)
			}
			if !sameIntPtr(o.Evidence.HTTPStatus, tc.wantHTTP) || !sameIntPtr(o.Evidence.ExitCode, tc.wantExit) {
				t.Fatalf("numeric evidence=%+v want http=%v exit=%v", o.Evidence, tc.wantHTTP, tc.wantExit)
			}
			b, _ := json.Marshal(o.Evidence)
			if strings.Contains(string(b), "SECRET") {
				t.Fatalf("secret leaked in evidence: %s", b)
			}
		})
	}
}

func TestClaudeAPIErrorCodePreservedInEvidence(t *testing.T) {
	d := (ClaudeResult{Subtype: "error_during_execution", APIError: "model_not_found"}).evidence(Status{Phase: Finished, ExitCodeKnown: true, ExitCode: 1})
	if d.Source != "claude_result" || d.Code != "model_not_found" || d.ExitCode == nil || *d.ExitCode != 1 {
		t.Fatalf("got %+v", d)
	}
}

func intPtr(n int) *int { return &n }

func sameIntPtr(a, b *int) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
