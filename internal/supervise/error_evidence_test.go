package supervise

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/evidence"
	"github.com/looptender/looptender/internal/state"
)

func TestTickPersistsSanitizedErrorEvidenceWithoutWeakeningFailover(t *testing.T) {
	now := time.Date(2026, 11, 9, 10, 0, 0, 0, time.UTC)

	for _, tc := range []struct {
		name           string
		obs            decide.Observation
		wantEvidence   bool
		wantSource     string
		wantCategory   string
		wantCode       string
		wantHTTP       *int
		wantExit       *int
		forbidSubstr   string
		wantNoFailover bool
	}{
		{
			name: "codex model_not_found unknown error persists evidence and never fails over",
			obs: decide.Observation{
				State:      decide.Error,
				ErrorClass: decide.ErrUnknown,
				Evidence: evidence.Detail{
					Source:     "codex_events",
					Category:   "invalid_request_error",
					Code:       "model_not_found",
					HTTPStatus: evidence.Number(400),
					ExitCode:   evidence.Number(1),
				},
			},
			wantEvidence:   true,
			wantSource:     "codex_events",
			wantCategory:   "invalid_request_error",
			wantCode:       "model_not_found",
			wantHTTP:       evidence.Number(400),
			wantExit:       evidence.Number(1),
			wantNoFailover: true,
		},
		{
			name: "raw secret strings in evidence are scrubbed",
			obs: decide.Observation{
				State:      decide.Error,
				ErrorClass: decide.ErrUnknown,
				Evidence: evidence.Detail{
					Source:     "codex_events",
					Category:   "SECRET_CATEGORY",
					Code:       "SECRET_TOKEN",
					HTTPStatus: evidence.Number(999),
					ExitCode:   evidence.Number(1),
				},
			},
			wantEvidence:   true,
			wantSource:     "codex_events",
			wantCategory:   "unavailable",
			wantCode:       "unavailable",
			wantExit:       evidence.Number(1),
			forbidSubstr:   "SECRET_",
			wantNoFailover: true,
		},
		{
			name: "non-error idle tick omits errorEvidence",
			obs: decide.Observation{
				State:    decide.Idle,
				Evidence: evidence.Detail{Source: "codex_events"},
			},
			wantEvidence: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t, true, true)
			w.probeOK["codex-main"] = true
			w.probeOK["claude-other"] = true
			w.adapters[state.Primary] = &fakeAdapter{name: state.Primary, obs: tc.obs}

			res, err := Tick(context.Background(), w.cfg, w.opts(now))
			if err != nil {
				t.Fatal(err)
			}
			st, err := state.Load(w.dir)
			if err != nil {
				t.Fatal(err)
			}
			stateBytes, err := os.ReadFile(filepath.Join(w.dir, state.FileName))
			if err != nil {
				t.Fatal(err)
			}
			runsBytes, err := os.ReadFile(filepath.Join(w.dir, state.LogName))
			if err != nil {
				t.Fatal(err)
			}

			if strings.Contains(string(stateBytes), "errorEvidence") {
				t.Fatalf("state.json must not include errorEvidence (format 11): %s", stateBytes)
			}
			if tc.wantNoFailover && (res.Handoff != nil || st.Target() != state.Primary) {
				t.Fatalf("unknown error unexpectedly failed over: handoff=%+v target=%q", res.Handoff, st.Target())
			}
			if tc.forbidSubstr != "" {
				sidecarBytes, _ := os.ReadFile(filepath.Join(w.dir, state.ErrorEvidenceFileName))
				if strings.Contains(string(stateBytes), tc.forbidSubstr) || strings.Contains(string(runsBytes), tc.forbidSubstr) || strings.Contains(string(sidecarBytes), tc.forbidSubstr) {
					t.Fatalf("secret leaked into persisted files:\nstate=%s\nruns=%s\nsidecar=%s", stateBytes, runsBytes, sidecarBytes)
				}
			}

			if !tc.wantEvidence {
				if res.ErrorEvidence != nil || state.LoadErrorEvidence(w.dir, st.LastCheck.At) != nil {
					t.Fatalf("non-error tick recorded errorEvidence: res=%+v", res.ErrorEvidence)
				}
				if _, err := os.Stat(filepath.Join(w.dir, state.ErrorEvidenceFileName)); !os.IsNotExist(err) {
					t.Fatalf("non-error tick left error-evidence.json behind: %v", err)
				}
				if strings.Contains(string(runsBytes), "errorEvidence") {
					t.Fatalf("non-error tick serialized errorEvidence:\nruns=%s", runsBytes)
				}
				return
			}

			checkDetail := func(label string, d *evidence.Detail) {
				t.Helper()
				if d == nil {
					t.Fatalf("%s: errorEvidence is nil", label)
				}
				if d.Source != tc.wantSource || d.Category != tc.wantCategory || d.Code != tc.wantCode {
					t.Fatalf("%s: got %+v", label, *d)
				}
				if (d.HTTPStatus == nil) != (tc.wantHTTP == nil) || (d.HTTPStatus != nil && *d.HTTPStatus != *tc.wantHTTP) {
					t.Fatalf("%s: httpStatus=%v want %v", label, d.HTTPStatus, tc.wantHTTP)
				}
				if (d.ExitCode == nil) != (tc.wantExit == nil) || (d.ExitCode != nil && *d.ExitCode != *tc.wantExit) {
					t.Fatalf("%s: exitCode=%v want %v", label, d.ExitCode, tc.wantExit)
				}
			}
			checkDetail("result", res.ErrorEvidence)
			checkDetail("sidecar", state.LoadErrorEvidence(w.dir, st.LastCheck.At))

			var ev state.Event
			if err := json.Unmarshal([]byte(strings.TrimSpace(string(runsBytes))), &ev); err != nil {
				t.Fatalf("unmarshal runs.jsonl: %v (%s)", err, runsBytes)
			}
			checkDetail("runs.jsonl", ev.ErrorEvidence)

			w.adapters[state.Primary].obs = decide.Observation{State: decide.Active}
			if _, err := Tick(context.Background(), w.cfg, w.opts(now.Add(time.Minute))); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(w.dir, state.ErrorEvidenceFileName)); !os.IsNotExist(err) {
				t.Fatalf("subsequent non-error tick did not clear error-evidence.json: %v", err)
			}
		})
	}
}
