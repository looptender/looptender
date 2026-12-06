//go:build darwin || linux

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A target that no longer holds the validated bytes is left alone: no
// replacement and no temporary file.
func TestReplaceCortexRecordFileRefusesChangedTarget(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "feedback.md")
	current := []byte("# Fictional feedback, current\n")
	for name, before := range map[string][]byte{
		"same length, other bytes": []byte("# Fictional feedback, earlier\n"[:len(current)]),
		"file grown by one byte":   current[:len(current)-1],
	} {
		t.Run(name, func(t *testing.T) {
			if len(before) == len(current) && string(before) == string(current) {
				t.Fatal("control needs differing bytes")
			}
			if err := os.WriteFile(target, current, 0600); err != nil {
				t.Fatal(err)
			}
			err := replaceCortexRecordFile(target, before, []byte("replacement\n"))
			if err == nil || err.Error() != "file_changed" {
				t.Fatalf("want file_changed, got %v", err)
			}
			if got, _ := os.ReadFile(target); string(got) != string(current) {
				t.Fatalf("target changed: %q", got)
			}
			entries, _ := os.ReadDir(dir)
			for _, e := range entries {
				if strings.HasPrefix(e.Name(), ".feedback.md.append-") {
					t.Fatalf("temporary file left: %s", e.Name())
				}
			}
		})
	}
	// Nearby permitted case: matching bytes are replaced.
	if err := os.WriteFile(target, current, 0600); err != nil {
		t.Fatal(err)
	}
	if err := replaceCortexRecordFile(target, current, []byte("replacement\n")); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(target); string(got) != "replacement\n" {
		t.Fatalf("not replaced: %q", got)
	}
}
