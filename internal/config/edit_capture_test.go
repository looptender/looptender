package config

import (
	"bytes"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestCapturedConfigEditImmutableReplay(t *testing.T) {
	path := filepath.Join(t.TempDir(), "loop.yaml")
	primary := []byte(valid + "  fallbacks: fallbacks.yaml\n")
	dependency := []byte(validFallbacks)
	original := append([]byte(nil), primary...)
	calls := 0
	edit, err := captureForEdit(path, CaptureOptions{PrivateNoFollow: true}, func(kind SourceKind, p string, limit int64) ([]byte, error) {
		calls++
		if limit != CaptureMaxBytes {
			t.Fatal(limit)
		}
		if kind == SourceConfig {
			return primary, nil
		}
		if p != filepath.Join(filepath.Dir(path), "fallbacks.yaml") {
			t.Fatal(p)
		}
		return dependency, nil
	})
	if err != nil || calls != 2 {
		t.Fatalf("capture %d %v", calls, err)
	}
	clear(primary)
	clear(dependency)
	copy := edit.Primary()
	copy[0] = 'x'
	if !bytes.Equal(edit.Primary(), original) {
		t.Fatal("raw capture aliased caller or returned copy")
	}
	facts, err := edit.Capture()
	if err != nil || !facts.Complete || facts.Config.Loop.StateDir != filepath.Join(filepath.Dir(path), "state") {
		t.Fatalf("capture facts %v", err)
	}
	facts.Config.Loop.Name = "mutated"
	facts.Sources[0].Path = "mutated"
	proposed := bytes.Replace(original, []byte("loop:\n"), []byte("loop:\n  memory:\n    version: 1\n    work_file: WORK.md\n    work_id: work_example\n"), 1)
	replay, err := edit.Replay(proposed)
	if err != nil || calls != 2 || replay.Config.Loop.Memory.WorkFile != filepath.Join(filepath.Dir(path), "WORK.md") || replay.Config.Loop.Name == "mutated" {
		t.Fatalf("mutable/reread replay %v", err)
	}
	// Changing the primary dependency selector cannot supply an arbitrary table
	// or reread the filesystem, even when the alternate source exists elsewhere.
	if _, err := edit.Replay(bytes.Replace(proposed, []byte("fallbacks.yaml"), []byte("other.yaml"), 1)); err == nil {
		t.Fatal("dependency substitution accepted")
	}
	if _, err := edit.Replay(bytes.Replace(proposed, []byte("  fallbacks: fallbacks.yaml\n"), nil, 1)); err == nil {
		t.Fatal("unused retained dependency accepted")
	}
	if _, err := edit.Replay(bytes.Repeat([]byte{' '}, int(CaptureMaxBytes)+1)); err == nil {
		t.Fatal("oversize primary accepted")
	}
	if calls != 2 {
		t.Fatal("hidden content reread")
	}
}
func TestCapturedConfigEditFailureAndOptions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "loop.yaml")
	for _, o := range []CaptureOptions{{MaxBytes: -1}, {MaxBytes: CaptureMaxBytes + 1}, {StandardRoutesPath: "relative"}} {
		calls := 0
		_, err := captureForEdit(path, o, func(SourceKind, string, int64) ([]byte, error) { calls++; return []byte(valid), nil })
		if err == nil || calls != 0 {
			t.Fatal("invalid options acquired data")
		}
	}
	_, err := captureForEdit(path, CaptureOptions{}, func(SourceKind, string, int64) ([]byte, error) {
		return []byte(valid), errors.New("fictional private detail")
	})
	if err == nil || strings.Contains(err.Error(), "fictional") {
		t.Fatal("partial/error bytes accepted or exposed")
	}
	standard := strings.Replace(valid, "  prompt:", "  routes: standard\n  prompt:", 1)
	if _, err := captureForEdit(path, CaptureOptions{}, func(SourceKind, string, int64) ([]byte, error) { return []byte(standard), nil }); err == nil {
		t.Fatal("incomplete standard capture became edit authority")
	}
	var nilCapture *EditCapture
	if nilCapture.Primary() != nil {
		t.Fatal("nil capture bytes")
	}
	if _, err := nilCapture.Replay([]byte(valid)); err == nil {
		t.Fatal("nil replay accepted")
	}
}
