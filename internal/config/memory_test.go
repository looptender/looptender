package config

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const memoryYAML = "  memory: {version: 1, work_file: notes/WORK.md, work_id: example_scope}\n"

func TestCapturedConfigMemoryPureShape(t *testing.T) {
	for _, suffix := range []string{"", "  memory: null\n", memoryYAML, strings.TrimSuffix(memoryYAML, "}\n") + ", previous_file: null}\n"} {
		cfg, err := Parse([]byte(valid + suffix))
		if err != nil {
			t.Fatal(err)
		}
		if suffix == "" || strings.Contains(suffix, "memory: null") {
			if cfg.Loop.Memory != nil {
				t.Fatal("absent binding became supplied")
			}
		} else if cfg.Loop.Memory == nil || cfg.Loop.Memory.WorkFile != "notes/WORK.md" || cfg.Loop.Memory.PreviousFile != nil {
			t.Fatal("pure parsing resolved or lost binding")
		}
	}
	for _, body := range []string{
		"{}", "{version: 2, work_file: WORK.md, work_id: example}",
		"{version: 1, work_file: '', work_id: example}",
		"{version: 1, work_file: WORK.md, work_id: ''}",
		"{version: 1, work_file: WORK.md, work_id: example, previous_file: ''}",
		"{version: 1, work_file: WORK.md, work_id: example, extra: true}",
		"{version: 1, work_file: WORK.md, work_id: bad.id}",
		"{version: 1, work_file: WORK.md}",
		"{version: 1, work_file: WORK.md, work_id: example, work_id: other}",
	} {
		t.Run(body, func(t *testing.T) {
			if _, err := Parse([]byte(valid + "  memory: " + body + "\n")); err == nil {
				t.Fatal("invalid binding admitted")
			}
		})
	}
	// No acquisition: both original configuration and every resource are absent.
	base := filepath.Join(t.TempDir(), "not-created", "loop.yaml")
	got, err := parseResolvedConfig(base, []byte(valid+memoryYAML))
	if err != nil || got.Loop.Memory.WorkFile != filepath.Join(filepath.Dir(base), "notes", "WORK.md") {
		t.Fatalf("pure resolution: %v", err)
	}
	if _, err = os.Stat(filepath.Dir(base)); !os.IsNotExist(err) {
		t.Fatal("pure parser touched resources")
	}
}

func TestCapturedConfigMemoryPathAndIDBounds(t *testing.T) {
	for _, n := range []int{4095, 4096, 4097} {
		for _, prefix := range []string{"", "é"} {
			p := prefix + strings.Repeat("x", n-len(prefix))
			m := &Memory{Version: 1, WorkFile: p, WorkID: "Example_1"}
			if (m.Validate() == nil) != (n <= 4096) {
				t.Fatalf("byte bound %d", n)
			}
			m.WorkFile = "WORK.md"
			m.PreviousFile = &p
			if (m.Validate() == nil) != (n <= 4096) {
				t.Fatalf("previous byte bound %d", n)
			}
		}
	}
	for _, p := range []string{"", "a\x00b", "a\rb", "a\nb", string([]byte{0xff})} {
		if (&Memory{Version: 1, WorkFile: p, WorkID: "Example"}).Validate() == nil {
			t.Fatal("invalid path accepted")
		}
	}
	for _, id := range []string{"", "1bad", "bad.id", strings.Repeat("a", 65), "é"} {
		if (&Memory{Version: 1, WorkFile: "WORK.md", WorkID: id}).Validate() == nil {
			t.Fatal("invalid id accepted")
		}
	}
	if (&Memory{Version: 1, WorkFile: "WORK.md", WorkID: strings.Repeat("a", 64)}).Validate() != nil {
		t.Fatal("exact id boundary refused")
	}
	// Raw path is valid, but resolution expands it beyond the same byte budget.
	raw := valid + fmt.Sprintf("  memory: {version: 1, work_file: %q, work_id: example}\n", strings.Repeat("x", 4096))
	if _, err := Parse([]byte(raw)); err != nil {
		t.Fatal(err)
	}
	if _, err := parseResolvedConfig(filepath.Join(t.TempDir(), "loop.yaml"), []byte(raw)); err == nil {
		t.Fatal("resolved over-bound path admitted")
	}
}

func TestCapturedConfigMemoryOriginalSpellingAndLoaderParity(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "loop.yaml")
	raw := valid + "  memory: {version: 1, work_file: ../WORK.md, work_id: example_scope, previous_file: notes/HANDOFF.md}\n"
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	ordinary, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	capture, err := LoadCaptured(path, CaptureOptions{})
	if err != nil || !capture.Complete {
		t.Fatal(err)
	}
	ordinary.readAt = capture.Config.readAt
	if !reflect.DeepEqual(ordinary, capture.Config) {
		t.Fatal("loader parity changed")
	}
	m := capture.Config.Loop.Memory
	if m.WorkFile != filepath.Clean(filepath.Join(dir, "..", "WORK.md")) || *m.PreviousFile != filepath.Join(dir, "notes", "HANDOFF.md") {
		t.Fatal("relative resolution changed")
	}
	// Inject a differently spelled source without creating it: resolve against
	// this spelling, never against a target or the process working directory.
	alias := filepath.Join(dir, "alias", "loop.yaml")
	aliased, err := loadCaptured(alias, CaptureOptions{}, func(SourceKind, string, int64) ([]byte, error) { return []byte(raw), nil })
	if err != nil || aliased.Config.Loop.Memory.WorkFile != filepath.Join(dir, "WORK.md") {
		t.Fatal("original spelling lost", err)
	}
}

func TestCapturedConfigMemoryConfiguredKindsRemainIndependent(t *testing.T) {
	process := strings.Replace(strings.Replace(valid, "adapter: bb", "adapter: process", 1), "  bb:\n    thread: thr_example123\n", "  process: {status_command: [fictional-status], resume_command: [fictional-resume]}\n", 1)
	for _, raw := range []string{valid, process, customLoop} {
		original, err := Parse([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		supplied, err := Parse([]byte(raw + memoryYAML))
		if err != nil || supplied.Loop.Memory == nil {
			t.Fatal("mapping restricted to init adapters", err)
		}
		supplied.Loop.Memory = nil
		if !reflect.DeepEqual(original, supplied) {
			t.Fatal("memory changed ordinary adapter/prompt/hold settings")
		}
	}
}
