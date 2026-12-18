package state

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/evidence"
)

func TestStateAndEventErrorEvidenceSidecarAndPrivacy(t *testing.T) {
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
	if loaded.LastCheck == nil || LoadErrorEvidence(dir, loaded.LastCheck.At) != nil {
		t.Fatalf("missing sidecar unexpectedly loaded error evidence")
	}

	detail := evidence.Clean(evidence.Detail{Source: "codex_events", Category: "invalid_request_error", Code: "model_not_found", HTTPStatus: evidence.Number(400), ExitCode: evidence.Number(1)})
	if err := SaveErrorEvidence(dir, now, &detail); err != nil {
		t.Fatal(err)
	}
	got := LoadErrorEvidence(dir, now)
	if got == nil || got.Source != "codex_events" || got.Category != "invalid_request_error" || got.Code != "model_not_found" || got.HTTPStatus == nil || *got.HTTPStatus != 400 || got.ExitCode == nil || *got.ExitCode != 1 {
		t.Fatalf("round-trip lost error evidence: %+v", got)
	}
	if stale := LoadErrorEvidence(dir, now.Add(time.Second)); stale != nil {
		t.Fatalf("mismatched checkAt returned stale sidecar: %+v", stale)
	}

	tampered := `{"checkAt":"2030-01-02T03:04:05Z","detail":{"source":"codex_events","category":"SECRET_CAT","code":"SECRET_CODE","httpStatus":999,"exitCode":-1}}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, ErrorEvidenceFileName), []byte(tampered), 0o600); err != nil {
		t.Fatal(err)
	}
	if ev := LoadErrorEvidence(dir, now); ev == nil || ev.Category != "unavailable" || ev.Code != "unavailable" || ev.HTTPStatus != nil || ev.ExitCode != nil {
		t.Fatalf("tampered error-evidence.json was not cleaned on load: %+v", ev)
	}

	if err := SaveErrorEvidence(dir, now.Add(time.Minute), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, ErrorEvidenceFileName)); !os.IsNotExist(err) {
		t.Fatalf("non-error save did not remove sidecar: %v", err)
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
