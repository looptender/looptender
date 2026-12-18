package state

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/evidence"
)

func TestStateAndEventErrorEvidenceCompatibilityAndPrivacy(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)

	legacy := `{"lastCheck":{"at":"2030-01-02T03:04:05Z","target":"primary","observedState":"error","action":"reprompt","reason":"error: unknown","outcome":"succeeded"}}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.LastCheck == nil || loaded.LastCheck.ErrorEvidence != nil {
		t.Fatalf("legacy state unexpectedly populated errorEvidence: %+v", loaded.LastCheck)
	}

	if err := Save(dir, File{LastCheck: &Check{At: now, Target: Primary, ObservedState: "idle", Action: "none", Reason: "idle", Outcome: "succeeded"}}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, FileName))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "errorEvidence") {
		t.Fatalf("non-error check wrote errorEvidence: %s", raw)
	}

	detail := evidence.Clean(evidence.Detail{Source: "codex_events", Category: "invalid_request_error", Code: "model_not_found", HTTPStatus: evidence.Number(400), ExitCode: evidence.Number(1)})
	if err := Save(dir, File{LastCheck: &Check{At: now, Target: Primary, ObservedState: "error", ErrorEvidence: &detail, Action: "reprompt", Reason: "error: unknown", Outcome: "succeeded"}}); err != nil {
		t.Fatal(err)
	}
	roundTrip, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := roundTrip.LastCheck.ErrorEvidence
	if got == nil || got.Source != "codex_events" || got.Category != "invalid_request_error" || got.Code != "model_not_found" || got.HTTPStatus == nil || *got.HTTPStatus != 400 || got.ExitCode == nil || *got.ExitCode != 1 {
		t.Fatalf("round-trip lost errorEvidence: %+v", got)
	}

	tampered := `{"lastCheck":{"at":"2030-01-02T03:04:05Z","target":"primary","observedState":"error","errorEvidence":{"source":"codex_events","category":"SECRET_CAT","code":"SECRET_CODE","httpStatus":999,"exitCode":-1},"action":"reprompt","reason":"error: unknown","outcome":"succeeded"}}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(tampered), 0o600); err != nil {
		t.Fatal(err)
	}
	sanitized, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if ev := sanitized.LastCheck.ErrorEvidence; ev == nil || ev.Category != "unavailable" || ev.Code != "unavailable" || ev.HTTPStatus != nil || ev.ExitCode != nil {
		t.Fatalf("tampered errorEvidence was not cleaned on load: %+v", ev)
	}

	if err := Append(dir, Event{At: now, Loop: "example-loop", Event: "tick", State: "idle", Outcome: "succeeded"}); err != nil {
		t.Fatal(err)
	}
	if err := Append(dir, Event{At: now, Loop: "example-loop", Event: "tick", State: "error", ErrorEvidence: &detail, Outcome: "succeeded"}); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(mustRead(t, filepath.Join(dir, LogName)))), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 runs.jsonl lines, got %d", len(lines))
	}
	if strings.Contains(lines[0], "errorEvidence") {
		t.Fatalf("non-error event included errorEvidence: %s", lines[0])
	}
	if !strings.Contains(lines[1], `"errorEvidence":{"source":"codex_events","category":"invalid_request_error","code":"model_not_found","httpStatus":400,"exitCode":1}`) {
		t.Fatalf("error event missing structured errorEvidence: %s", lines[1])
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
