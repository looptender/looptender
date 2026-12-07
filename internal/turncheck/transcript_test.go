package turncheck

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func transcriptLine(t *testing.T, v map[string]any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func writeTranscript(t *testing.T, lines ...string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "example.jsonl")
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestClaudeCodeTurnFindsLastRealPrompt(t *testing.T) {
	big := strings.Repeat("z", 3*readChunkBytes)
	text := func(s string) map[string]any {
		return map[string]any{"type": "assistant", "message": map[string]any{"content": []any{map[string]any{"type": "text", "text": s}}}}
	}
	p := writeTranscript(t,
		transcriptLine(t, map[string]any{"type": "user", "timestamp": "2030-01-02T03:00:00Z", "message": map[string]any{"content": "first fictional prompt"}}),
		transcriptLine(t, text("old turn text")),
		transcriptLine(t, map[string]any{"type": "user", "timestamp": "2030-01-02T04:00:00.5Z", "message": map[string]any{"content": "second fictional prompt"}}),
		transcriptLine(t, text("first part")),
		transcriptLine(t, map[string]any{"type": "user", "timestamp": "2030-01-02T04:01:00Z", "message": map[string]any{"content": []any{map[string]any{"type": "tool_result", "content": big}}}}),
		transcriptLine(t, map[string]any{"type": "user", "isMeta": true, "timestamp": "2030-01-02T04:02:00Z", "message": map[string]any{"content": "meta"}}),
		transcriptLine(t, map[string]any{"type": "user", "isCompactSummary": true, "timestamp": "2030-01-02T04:03:00Z", "message": map[string]any{"content": "summary"}}),
		transcriptLine(t, map[string]any{"type": "user", "isSidechain": true, "timestamp": "2030-01-02T04:04:00Z", "message": map[string]any{"content": "sidechain"}}),
		`{"type":"user","message":`,
		transcriptLine(t, map[string]any{"type": "assistant", "message": map[string]any{"content": []any{map[string]any{"type": "tool_use", "name": "Bash", "input": map[string]any{"command": big}}}}}),
		transcriptLine(t, text("second part")),
	)
	turn, err := ClaudeCodeTurn(p, 0)
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2030, 1, 2, 4, 0, 0, 5e8, time.UTC); !turn.Start.Equal(want) {
		t.Fatalf("start %v, want %v", turn.Start, want)
	}
	if turn.Text != "first part\n\nsecond part" {
		t.Fatalf("text %q", turn.Text)
	}
}

func TestClaudeCodeTurnLimits(t *testing.T) {
	noPrompt := writeTranscript(t, `{"type":"assistant","message":{"content":[{"type":"text","text":"x"}]}}`)
	if _, err := ClaudeCodeTurn(noPrompt, 0); !errors.Is(err, ErrTurnStartNotFound) {
		t.Fatalf("want not found, got %v", err)
	}
	long := writeTranscript(t,
		`{"type":"user","timestamp":"2030-01-02T03:00:00Z","message":{"content":"prompt"}}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"`+strings.Repeat("w", 2*readChunkBytes)+`"}]}}`,
	)
	if _, err := ClaudeCodeTurn(long, readChunkBytes); !errors.Is(err, ErrScanLimit) {
		t.Fatalf("want scan limit, got %v", err)
	}
	if _, err := ClaudeCodeTurn(filepath.Join(t.TempDir(), "absent.jsonl"), 0); err == nil {
		t.Fatal("want error for a missing file")
	}
}

func TestCheckCountsOnlyChangesAtOrAfterTurnStart(t *testing.T) {
	dir := t.TempDir()
	note := filepath.Join(dir, "sub", "example-note.md")
	if err := os.MkdirAll(filepath.Dir(note), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(note, []byte("fictional"), 0o600); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2030, 1, 2, 4, 0, 0, 0, time.UTC)
	set := func(p string, at time.Time) {
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{dir, filepath.Dir(note), note} {
		set(p, start.Add(-time.Second))
	}
	text := "From now on I'll keep the example notes short."
	if r := Check(text, "", start, []string{dir}); r.Status != StatusUnrecorded {
		t.Fatalf("before start: %+v", r)
	}
	set(note, start)
	if r := Check(text, "", start, []string{dir}); r.Status != StatusOK || r.ChangedPath != note {
		t.Fatalf("at start: %+v", r)
	}
	if r := Check("The example build passed.", "", start.Add(time.Hour), []string{dir}); r.Status != StatusOK || len(r.Phrases) != 0 {
		t.Fatalf("no commitment: %+v", r)
	}
	correction := "why did you push to the example branch without asking"
	if r := Check("Pushed it.", correction, start.Add(time.Hour), []string{dir}); r.Status != StatusUnrecordedCorrection || len(r.Corrections) != 1 || r.Corrections[0] != "why did you" {
		t.Fatalf("correction: %+v", r)
	}
	if r := Check(text, correction, start.Add(time.Hour), []string{dir}); r.Status != StatusUnrecorded || len(r.Corrections) != 1 {
		t.Fatalf("commitment and correction: %+v", r)
	}
	if r := Check("Pushed it.", correction, start, []string{dir}); r.Status != StatusOK || r.ChangedPath != note {
		t.Fatalf("correction with a memory change: %+v", r)
	}
}
