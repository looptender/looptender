package state

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestUnrecognizedShapesRecordAndDedupe(t *testing.T) {
	dir := t.TempDir()
	t1 := time.Date(2026, 4, 1, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(5 * time.Minute)

	shapes := []UnrecognizedShapeObservation{
		{Source: "claude_result", Kind: "enum_value", Key: "stop_reason:future_pause"},
		{Source: "codex_events", Kind: "event_type", Key: "turn.mystery"},
		{Source: "unknown_source", Kind: "event_type", Key: "ignored"},
		{Source: "claude_result", Kind: "bad_kind", Key: "ignored"},
	}

	if err := RecordUnrecognizedShapes(dir, t1, Primary, "turn-1", shapes); err != nil {
		t.Fatalf("RecordUnrecognizedShapes(t1): %v", err)
	}
	if err := RecordUnrecognizedShapes(dir, t1.Add(time.Minute), Primary, "turn-1", shapes); err != nil {
		t.Fatalf("RecordUnrecognizedShapes(dup): %v", err)
	}
	if err := RecordUnrecognizedShapes(dir, t2, Primary, "turn-2", shapes[:1]); err != nil {
		t.Fatalf("RecordUnrecognizedShapes(t2): %v", err)
	}

	got, ok := LoadUnrecognizedShapes(dir)
	if !ok {
		t.Fatalf("LoadUnrecognizedShapes returned ok=false")
	}
	if got.Version != UnrecognizedShapesVersion {
		t.Fatalf("Version = %d, want %d", got.Version, UnrecognizedShapesVersion)
	}
	if !got.Since.Equal(t1) || !got.LastAt.Equal(t2) {
		t.Fatalf("Since=%v LastAt=%v, want %v %v", got.Since, got.LastAt, t1, t2)
	}
	if got.TotalCount != 3 || got.OverflowCount != 0 {
		t.Fatalf("TotalCount=%d OverflowCount=%d, want 3, 0", got.TotalCount, got.OverflowCount)
	}
	if len(got.Shapes) != 2 {
		t.Fatalf("len(Shapes) = %d, want 2", len(got.Shapes))
	}
	if got.Shapes[0].Key != "stop_reason:future_pause" || got.Shapes[0].Count != 2 || !got.Shapes[0].FirstAt.Equal(t1) || !got.Shapes[0].LastAt.Equal(t2) {
		t.Fatalf("Shapes[0] = %+v", got.Shapes[0])
	}
	if got.Shapes[1].Key != "turn.mystery" || got.Shapes[1].Count != 1 {
		t.Fatalf("Shapes[1] = %+v", got.Shapes[1])
	}

	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dir, UnrecognizedShapesFileName))
		if err != nil {
			t.Fatalf("stat: %v", err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("file mode = %04o, want 0600", perm)
		}
	}
}

func TestUnrecognizedShapesSanitizeAndRedact(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 4, 2, 12, 0, 0, 0, time.UTC)

	unsafeInputs := []string{
		"raw prose with spaces and prompt text",
		"line1\nline2",
		"sk-ant-api03-exampleSecretValue1234567890",
		"ghp_ExampleToken1234567890abcdef",
		"eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9",
		"/Users/example/private/path",
		"https://example.com/secret?token=1",
		strings.Repeat("a", 49),
		"opaqueTokenValue1234567890abcdef",
		"redacted:000000000000",
	}

	var obs []UnrecognizedShapeObservation
	for _, raw := range unsafeInputs {
		obs = append(obs, UnrecognizedShapeObservation{
			Source: "claude_result",
			Kind:   "error_code",
			Key:    raw,
		})
	}
	if err := RecordUnrecognizedShapes(dir, now, Primary, "turn-redact", obs); err != nil {
		t.Fatalf("RecordUnrecognizedShapes: %v", err)
	}

	rawBytes, err := os.ReadFile(filepath.Join(dir, UnrecognizedShapesFileName))
	if err != nil {
		t.Fatalf("read file: %v", err)
	}
	for _, secret := range []string{
		"raw prose",
		"sk-ant-",
		"ghp_Example",
		"eyJhbGci",
		"/Users/example",
		"example.com",
		"opaqueTokenValue",
	} {
		if bytes.Contains(rawBytes, []byte(secret)) {
			t.Fatalf("file leaked unsanitized value %q", secret)
		}
	}

	got, ok := LoadUnrecognizedShapes(dir)
	if !ok {
		t.Fatalf("LoadUnrecognizedShapes failed")
	}
	if got.TotalCount != int64(len(unsafeInputs)) {
		t.Fatalf("TotalCount = %d, want %d", got.TotalCount, len(unsafeInputs))
	}
	for _, e := range got.Shapes {
		if !strings.HasPrefix(e.Key, "redacted:") || len(e.Key) != len("redacted:")+12 {
			t.Fatalf("expected redacted key, got %q", e.Key)
		}
	}
}

func TestUnrecognizedShapesCapAndOverflow(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 4, 3, 8, 0, 0, 0, time.UTC)

	var obs []UnrecognizedShapeObservation
	for i := 0; i < UnrecognizedShapesMaxEntries+10; i++ {
		obs = append(obs, UnrecognizedShapeObservation{
			Source: "codex_events",
			Kind:   "event_type",
			Key:    fmt.Sprintf("custom.event_%03d", i),
		})
	}
	if err := RecordUnrecognizedShapes(dir, now, Primary, "turn-cap", obs); err != nil {
		t.Fatalf("RecordUnrecognizedShapes: %v", err)
	}

	got, ok := LoadUnrecognizedShapes(dir)
	if !ok {
		t.Fatalf("LoadUnrecognizedShapes failed")
	}
	if len(got.Shapes) != UnrecognizedShapesMaxEntries {
		t.Fatalf("len(Shapes) = %d, want %d", len(got.Shapes), UnrecognizedShapesMaxEntries)
	}
	if got.OverflowCount != 10 {
		t.Fatalf("OverflowCount = %d, want 10", got.OverflowCount)
	}
	if got.TotalCount != UnrecognizedShapesMaxEntries+10 {
		t.Fatalf("TotalCount = %d, want %d", got.TotalCount, UnrecognizedShapesMaxEntries+10)
	}

	if err := RecordUnrecognizedShapes(dir, now.Add(time.Minute), Primary, "turn-existing", []UnrecognizedShapeObservation{
		{Source: "codex_events", Kind: "event_type", Key: "custom.event_000"},
	}); err != nil {
		t.Fatalf("RecordUnrecognizedShapes(existing): %v", err)
	}
	got, ok = LoadUnrecognizedShapes(dir)
	if !ok {
		t.Fatalf("LoadUnrecognizedShapes(2) failed")
	}
	if got.Shapes[0].Count != 2 || got.OverflowCount != 10 || got.TotalCount != UnrecognizedShapesMaxEntries+11 {
		t.Fatalf("unexpected counts after incrementing existing entry: shape0=%d overflow=%d total=%d",
			got.Shapes[0].Count, got.OverflowCount, got.TotalCount)
	}
}

func TestUnrecognizedShapesCorruptAndOversized(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, UnrecognizedShapesFileName)
	now := time.Date(2026, 4, 4, 9, 0, 0, 0, time.UTC)

	cases := []struct {
		name string
		data []byte
	}{
		{"corrupt json", []byte("{bad json")},
		{"unknown field", []byte(`{"version":1,"since":"2026-04-04T09:00:00Z","totalCount":0,"shapes":[],"extra":true}`)},
		{"trailing data", []byte(`{"version":1,"since":"2026-04-04T09:00:00Z","totalCount":0,"shapes":[]} {}`)},
		{"oversized", bytes.Repeat([]byte(" "), maxUnrecognizedShapesBytes+1)},
		{"mismatched total", []byte(`{"version":1,"since":"2026-04-04T09:00:00Z","totalCount":5,"shapes":[]}`)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(path, tc.data, 0o600); err != nil {
				t.Fatalf("write: %v", err)
			}
			if _, ok := LoadUnrecognizedShapes(dir); ok {
				t.Fatalf("LoadUnrecognizedShapes unexpectedly succeeded")
			}
			if err := RecordUnrecognizedShapes(dir, now, Primary, "turn-err", []UnrecognizedShapeObservation{
				{Source: "claude_result", Kind: "enum_value", Key: "subtype:weird"},
			}); err == nil {
				t.Fatalf("RecordUnrecognizedShapes unexpectedly succeeded on %s", tc.name)
			}
		})
	}
}
