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
		rawStateJSON   string
		detail         *evidence.Detail
		wantTextLine   string
		wantNoTextLine bool
		wantJSONCode   string
		wantNoJSON     bool
	}{
		{
			name:          "errored check with structured codex evidence",
			observedState: "error",
			detail:        &evidence.Detail{Source: "codex_events", Category: "invalid_request_error", Code: "model_not_found", HTTPStatus: evidence.Number(400), ExitCode: evidence.Number(1)},
			wantTextLine:  "error evidence: source=codex_events, category=invalid_request_error, code=model_not_found, http=400, exit=1",
			wantJSONCode:  "model_not_found",
		},
		{
			name:          "errored check with runner exit only",
			observedState: "error",
			detail:        &evidence.Detail{Source: "runner_exit", Category: "unavailable", Code: "unavailable", ExitCode: evidence.Number(2)},
			wantTextLine:  "error evidence: source=runner_exit, exit=2",
			wantJSONCode:  "unavailable",
		},
		{
			name:           "idle check omits error evidence",
			observedState:  "idle",
			wantNoTextLine: true,
			wantNoJSON:     true,
		},
		{
			name:         "unsanitized state.json errorEvidence is scrubbed",
			rawStateJSON: `{"checkedAt":"2026-11-09T10:00:00Z","lastCheck":{"at":"2026-11-09T10:00:00Z","target":"primary","observedTarget":"primary","observedState":"error","errorEvidence":{"source":"codex_events","category":"SECRET_CAT","code":"SECRET_CODE","httpStatus":999,"exitCode":1},"action":"reprompt","reason":"error: unknown","outcome":"succeeded"}}` + "\n",
			wantTextLine: "error evidence: source=codex_events, exit=1",
			wantJSONCode: "unavailable",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDoctorFixture(t)
			if err := control.Save(f.state, control.File{Enabled: true}); err != nil {
				t.Fatal(err)
			}
			if tc.rawStateJSON != "" {
				if err := os.WriteFile(filepath.Join(f.state, state.FileName), []byte(tc.rawStateJSON), 0o600); err != nil {
					t.Fatal(err)
				}
			} else {
				check := &state.Check{
					At:             now,
					Version:        "example-build",
					Target:         state.Primary,
					ObservedTarget: state.Primary,
					ObservedState:  tc.observedState,
					ErrorEvidence:  tc.detail,
					Action:         "none",
					Reason:         "error: unknown",
					Outcome:        "succeeded",
				}
				if err := state.Save(f.state, state.File{CheckedAt: now, LastCheck: check}); err != nil {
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
				State struct {
					LastCheck struct {
						ErrorEvidence *evidence.Detail `json:"errorEvidence"`
					} `json:"lastCheck"`
				} `json:"state"`
			}
			if err := json.Unmarshal(jsonOut.Bytes(), &decoded); err != nil {
				t.Fatalf("decode json status: %v\n%s", err, jsonOut.String())
			}
			if decoded.State.LastCheck.ErrorEvidence == nil || decoded.State.LastCheck.ErrorEvidence.Code != tc.wantJSONCode {
				t.Fatalf("unexpected JSON errorEvidence: %+v", decoded.State.LastCheck.ErrorEvidence)
			}
		})
	}
}
