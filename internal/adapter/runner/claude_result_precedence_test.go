package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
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
	p = judgeClaudeProbe([]byte(`{"type":"result","subtype":"success","is_error":true,"api_error":"fictional_code"}`), 1)
	if p.OK || p.Class != decide.ErrUnknown || p.Detail != "subtype=success api_error=fictional_code" {
		t.Errorf("unknown code: %+v", p)
	}
}

func TestClaudeExitZeroStreamRejection(t *testing.T) {
	successResult := `{"type":"result","subtype":"success","is_error":false,"session_id":"00000000-0000-4000-8000-0000000000c1","stop_reason":"end_turn"}`
	refusalResult := `{"type":"result","subtype":"success","is_error":false,"session_id":"00000000-0000-4000-8000-0000000000c1","stop_reason":"refusal"}`
	restrictedResult := `{"type":"result","subtype":"success","is_error":false,"session_id":"00000000-0000-4000-8000-0000000000c1","api_error_status":403}`

	for _, tc := range []struct {
		name           string
		stdout         string
		stderr         string
		wantCompleted  bool
		wantState      decide.State
		wantClass      decide.ErrorClass
		wantProbeOK    bool
		wantEvidence   string
		wantResetsUnix int64
	}{
		{
			name:           "top-level rate_limit_event rejected with exit 0 success",
			stdout:         `{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":1900000000}}` + "\n" + successResult,
			wantCompleted:  false,
			wantState:      decide.Error,
			wantClass:      decide.ErrRateLimit,
			wantProbeOK:    false,
			wantEvidence:   "rate_limit",
			wantResetsUnix: 1900000000,
		},
		{
			name:           "unifiedWindows rate_limit_event rejected with exit 0 success",
			stdout:         `{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","unifiedWindows":{"five_hour":{"utilization":1.0,"resetsAt":1900003600,"status":"rejected"}}}}` + "\n" + successResult,
			wantCompleted:  false,
			wantState:      decide.Error,
			wantClass:      decide.ErrRateLimit,
			wantProbeOK:    false,
			wantEvidence:   "rate_limit",
			wantResetsUnix: 1900003600,
		},
		{
			name:          "assistant structured rate_limit error with exit 0 success",
			stdout:        `{"type":"assistant","error":"rate_limit","message":{"content":[{"type":"text","text":"ok"}]}}` + "\n" + successResult,
			wantCompleted: false,
			wantState:     decide.Error,
			wantClass:     decide.ErrRateLimit,
			wantProbeOK:   false,
			wantEvidence:  "rate_limit",
		},
		{
			name:          "assistant structured authentication_failed error with exit 0 success",
			stdout:        `{"type":"assistant","error":"authentication_failed"}` + "\n" + successResult,
			wantCompleted: false,
			wantState:     decide.Error,
			wantClass:     decide.ErrAuth,
			wantProbeOK:   false,
			wantEvidence:  "authentication_failed",
		},
		{
			name:          "assistant structured billing_error maps to restricted",
			stdout:        `{"type":"assistant","error":"billing_error"}` + "\n" + successResult,
			wantCompleted: false,
			wantState:     decide.Error,
			wantClass:     decide.ErrRestricted,
			wantProbeOK:   false,
			wantEvidence:  "billing_error",
		},
		{
			name:          "rate_limit_event allowed stays healthy",
			stdout:        `{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","resetsAt":1900000000,"unifiedWindows":{"seven_day":{"utilization":0.22,"resetsAt":1900000000,"status":"allowed"}}}}` + "\n" + successResult,
			wantCompleted: true,
			wantState:     decide.Idle,
			wantClass:     decide.ErrUnknown,
			wantProbeOK:   true,
			wantEvidence:  "unavailable",
		},
		{
			name:          "rate_limit_event allowed_warning stays healthy",
			stdout:        `{"type":"rate_limit_event","rate_limit_info":{"status":"allowed_warning","unifiedWindows":{"seven_day":{"utilization":0.85,"resetsAt":1900000000,"status":"allowed_warning"}}}}` + "\n" + successResult,
			wantCompleted: true,
			wantState:     decide.Idle,
			wantClass:     decide.ErrUnknown,
			wantProbeOK:   true,
			wantEvidence:  "unavailable",
		},
		{
			name:          "prose rate limit in assistant text and stderr stays healthy",
			stdout:        `{"type":"assistant","message":{"content":[{"type":"text","text":"rate limit exceeded 429, try again later"}]}}` + "\n" + successResult,
			stderr:        "rate limit exceeded 429",
			wantCompleted: true,
			wantState:     decide.Idle,
			wantClass:     decide.ErrUnknown,
			wantProbeOK:   true,
			wantEvidence:  "unavailable",
		},
		{
			name:           "P8 refusal wins over rate_limit_event rejected",
			stdout:         `{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":1900000000}}` + "\n" + refusalResult,
			wantCompleted:  false,
			wantState:      decide.Error,
			wantClass:      decide.ErrRefused,
			wantProbeOK:    false,
			wantEvidence:   "refusal",
			wantResetsUnix: 1900000000,
		},
		{
			name:           "P8 restricted wins over rate_limit_event rejected",
			stdout:         `{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":1900000000}}` + "\n" + restrictedResult,
			wantCompleted:  false,
			wantState:      decide.Error,
			wantClass:      decide.ErrRestricted,
			wantProbeOK:    false,
			wantEvidence:   "unavailable",
			wantResetsUnix: 1900000000,
		},
		{
			name:          "missing terminal result stays fail-closed unknown",
			stdout:        `{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":1900000000}}`,
			wantCompleted: false,
			wantState:     decide.Error,
			wantClass:     decide.ErrUnknown,
			wantProbeOK:   false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := []byte(tc.stdout)
			reading := claudeSpec.Read(Status{Phase: Finished, ExitCodeKnown: true, ExitCode: 0, Stdout: raw})
			if reading.Completed != tc.wantCompleted || reading.Class != tc.wantClass {
				t.Fatalf("Read: completed=%v class=%q, want completed=%v class=%q", reading.Completed, reading.Class, tc.wantCompleted, tc.wantClass)
			}
			if tc.wantEvidence != "" && (reading.Evidence.Source != "claude_result" || reading.Evidence.Code != tc.wantEvidence) {
				t.Fatalf("Read evidence: %+v, want source=claude_result code=%q", reading.Evidence, tc.wantEvidence)
			}
			wantPropagatedResets := !tc.wantCompleted && tc.wantClass == decide.ErrRateLimit && tc.wantResetsUnix > 0
			wantTime := time.Unix(tc.wantResetsUnix, 0).UTC()
			if wantPropagatedResets {
				if reading.ResetsAt == nil || !reading.ResetsAt.Equal(wantTime) || reading.ResetsAt.Location() != time.UTC {
					t.Fatalf("Read ResetsAt=%v, want %v (UTC)", reading.ResetsAt, wantTime)
				}
			} else if reading.ResetsAt != nil {
				t.Fatalf("Read ResetsAt=%v, want nil", reading.ResetsAt)
			}

			dir := t.TempDir()
			for name, value := range map[string]string{
				"run.json": `{"pid":0}`,
				"exit":     "0",
				"stdout":   tc.stdout,
				"stderr":   tc.stderr,
			} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			obs, err := NewClaude(config.Claude{}, dir).Observe(context.Background())
			if err != nil {
				t.Fatalf("Observe: %v", err)
			}
			wantObsClass := tc.wantClass
			if tc.wantState == decide.Idle {
				wantObsClass = decide.ErrNone
			}
			if obs.State != tc.wantState || obs.ErrorClass != wantObsClass {
				t.Fatalf("Observe: state=%q class=%q, want state=%q class=%q", obs.State, obs.ErrorClass, tc.wantState, wantObsClass)
			}
			if wantPropagatedResets {
				if !obs.ResetsAt.Equal(wantTime) || obs.ResetsAt.Location() != time.UTC {
					t.Fatalf("Observe ResetsAt=%v, want %v (UTC)", obs.ResetsAt, wantTime)
				}
			} else if !obs.ResetsAt.IsZero() {
				t.Fatalf("Observe ResetsAt=%v, want zero", obs.ResetsAt)
			}

			probe := judgeClaudeProbe(raw, 0)
			if probe.OK != tc.wantProbeOK {
				t.Fatalf("judgeClaudeProbe: OK=%v (verdict=%+v), want OK=%v", probe.OK, probe, tc.wantProbeOK)
			}
			if !tc.wantProbeOK && probe.Class != tc.wantClass {
				t.Fatalf("judgeClaudeProbe: class=%q (verdict=%+v), want class=%q", probe.Class, probe, tc.wantClass)
			}
			if wantPropagatedResets {
				if probe.ResetsAt == nil || !probe.ResetsAt.Equal(wantTime) || probe.ResetsAt.Location() != time.UTC {
					t.Fatalf("judgeClaudeProbe ResetsAt=%v, want %v (UTC)", probe.ResetsAt, wantTime)
				}
			} else if probe.ResetsAt != nil {
				t.Fatalf("judgeClaudeProbe ResetsAt=%v, want nil", probe.ResetsAt)
			}

			if tc.wantResetsUnix > 0 {
				stream := parseClaudeStreamError(raw)
				if stream.resetsAt == nil || !stream.resetsAt.Equal(wantTime) {
					t.Fatalf("parseClaudeStreamError resetsAt=%v, want %v", stream.resetsAt, wantTime)
				}
			}
		})
	}
}
