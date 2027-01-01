package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/evidence"
	"github.com/looptender/looptender/internal/state"
)

func TestStatusSurfacesErrorEvidenceInTextAndJSON(t *testing.T) {
	now := time.Date(2026, 11, 9, 10, 0, 0, 0, time.UTC)

	for _, tc := range []struct {
		name           string
		observedState  string
		sidecarAt      time.Time
		rawSidecarJSON string
		detail         *evidence.Detail
		wantTextLine   string
		wantNoTextLine bool
		wantJSONCode   string
		wantNoJSON     bool
	}{
		{
			name:          "errored check with matching structured codex sidecar",
			observedState: "error",
			sidecarAt:     now,
			detail:        &evidence.Detail{Source: "codex_events", Category: "invalid_request_error", Code: "model_not_found", HTTPStatus: evidence.Number(400), ExitCode: evidence.Number(1)},
			wantTextLine:  "error evidence: source=codex_events, category=invalid_request_error, code=model_not_found, http=400, exit=1",
			wantJSONCode:  "model_not_found",
		},
		{
			name:          "a turn stopped by its spending cap",
			observedState: "error",
			sidecarAt:     now,
			detail:        &evidence.Detail{Source: "claude_result", Category: "error_max_budget_usd", Code: "budget_exhausted", ExitCode: evidence.Number(1)},
			wantTextLine:  "error evidence: source=claude_result, category=error_max_budget_usd, code=budget_exhausted, exit=1",
			wantJSONCode:  "budget_exhausted",
		},
		{
			name:          "errored check with runner exit only",
			observedState: "error",
			sidecarAt:     now,
			detail:        &evidence.Detail{Source: "runner_exit", Category: "unavailable", Code: "unavailable", ExitCode: evidence.Number(2)},
			wantTextLine:  "error evidence: source=runner_exit, exit=2",
			wantJSONCode:  "unavailable",
		},
		{
			name:           "stale mismatched sidecar checkAt is ignored",
			observedState:  "error",
			sidecarAt:      now.Add(-time.Minute),
			detail:         &evidence.Detail{Source: "codex_events", Code: "model_not_found", HTTPStatus: evidence.Number(400), ExitCode: evidence.Number(1)},
			wantNoTextLine: true,
			wantNoJSON:     true,
		},
		{
			name:           "idle check ignores sidecar even if present",
			observedState:  "idle",
			sidecarAt:      now,
			detail:         &evidence.Detail{Source: "codex_events", Code: "model_not_found", ExitCode: evidence.Number(1)},
			wantNoTextLine: true,
			wantNoJSON:     true,
		},
		{
			name:           "unsanitized sidecar error-evidence.json is scrubbed",
			observedState:  "error",
			rawSidecarJSON: `{"checkAt":"2026-11-09T10:00:00Z","detail":{"source":"codex_events","category":"SECRET_CAT","code":"SECRET_CODE","httpStatus":999,"exitCode":1}}` + "\n",
			wantTextLine:   "error evidence: source=codex_events, exit=1",
			wantJSONCode:   "unavailable",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDoctorFixture(t)
			if err := control.Save(f.state, control.File{Enabled: true}); err != nil {
				t.Fatal(err)
			}
			check := &state.Check{
				At:             now,
				Version:        "example-build",
				Target:         state.Primary,
				ObservedTarget: state.Primary,
				ObservedState:  tc.observedState,
				Action:         "none",
				Reason:         "error: unknown",
				Outcome:        "succeeded",
			}
			if err := state.Save(f.state, state.File{CheckedAt: now, LastCheck: check}); err != nil {
				t.Fatal(err)
			}
			if tc.rawSidecarJSON != "" {
				if err := os.WriteFile(filepath.Join(f.state, state.ErrorEvidenceFileName), []byte(tc.rawSidecarJSON), 0o600); err != nil {
					t.Fatal(err)
				}
			} else if tc.detail != nil {
				if err := state.SaveErrorEvidence(f.state, tc.sidecarAt, tc.detail); err != nil {
					t.Fatal(err)
				}
			}
			cfg, err := config.Load(f.config)
			if err != nil {
				t.Fatal(err)
			}

			var textOut, jsonOut bytes.Buffer
			if code := status(env{context.Background(), &textOut, &textOut}, cfg, now, false, defaultStaleAfter); code != exitOK {
				t.Fatalf("text status exit %d: %s", code, textOut.String())
			}
			if code := status(env{context.Background(), &jsonOut, &jsonOut}, cfg, now, true, defaultStaleAfter); code != exitOK {
				t.Fatalf("json status exit %d: %s", code, jsonOut.String())
			}
			if strings.Contains(textOut.String(), "SECRET_") || strings.Contains(jsonOut.String(), "SECRET_") {
				t.Fatalf("secret leaked in status output:\ntext=%s\njson=%s", textOut.String(), jsonOut.String())
			}

			if tc.wantNoTextLine {
				if strings.Contains(textOut.String(), "error evidence:") {
					t.Fatalf("unexpected error evidence line in:\n%s", textOut.String())
				}
			} else if !strings.Contains(textOut.String(), tc.wantTextLine+"\n") {
				t.Fatalf("missing %q in:\n%s", tc.wantTextLine, textOut.String())
			}

			if tc.wantNoJSON {
				if strings.Contains(jsonOut.String(), `"errorEvidence"`) {
					t.Fatalf("unexpected errorEvidence in JSON:\n%s", jsonOut.String())
				}
				return
			}
			var decoded struct {
				ErrorEvidence *evidence.Detail `json:"errorEvidence"`
			}
			if err := json.Unmarshal(jsonOut.Bytes(), &decoded); err != nil {
				t.Fatalf("decode json status: %v\n%s", err, jsonOut.String())
			}
			if decoded.ErrorEvidence == nil || decoded.ErrorEvidence.Code != tc.wantJSONCode {
				t.Fatalf("unexpected JSON errorEvidence: %+v", decoded.ErrorEvidence)
			}
		})
	}
}

func TestAntigravityModeResetStatus(t *testing.T) {
	line := errorEvidenceLine(&evidence.Detail{Source: "antigravity_acp", Code: "mode_reset_required"})
	if !strings.Contains(line, "Set antigravity.mode: default to reset it, or remove the saved session with looptender session reset") {
		t.Fatal(line)
	}
}
