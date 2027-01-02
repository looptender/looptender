//go:build darwin || linux

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCortexIndexCheckFollowsAMarkedIndexNote(t *testing.T) {
	newFixture(t)
	private, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	isolateTestUserDir(t, private)
	memDir := filepath.Join(private, "example-project-memory")
	write := func(rel, body string) {
		if err := os.MkdirAll(memDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(memDir, rel), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	note := func(name, desc, mark string) string {
		return "---\nname: " + name + "\ndescription: " + desc + "\n" + mark + "metadata:\n  type: reference\n---\n\n"
	}
	listing := "- [Queue size](queue-size.md) — ten jobs\n- [Glacier dashboard](glacier-dashboard.md) — panels\n"
	write("MEMORY.md", "- [Harbour map](harbour-map.md) — tiles\n- [Older notes](older-notes.md) — second index\n")
	write("harbour-map.md", note("harbour-map", "Where the example harbour map tiles are kept", "")+"Fictional body.\n")
	write("queue-size.md", note("queue-size", "The example queue keeps ten jobs at once", "")+"Fictional body.\n")
	write("glacier-dashboard.md", note("glacier-dashboard", "The fictional glacier dashboard and its panels", "")+"Fictional body.\n")
	write("older-notes.md", note("older-notes", "More fictional notes, by date", "memory_index: true\n")+listing)

	code, out, errs := runIndex("check", "--memory-dir", memDir)
	if code != exitOK {
		t.Fatalf("check: %d %s", code, errs)
	}
	for _, want := range []string{"findings=0", "unindexed_note=0", "files indexed from MEMORY.md=2 index_note_1=2 index_notes=1\n"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "older-notes") {
		t.Fatalf("default output names the index note:\n%s", out)
	}
	code, out, _ = runIndex("check", "--memory-dir", memDir, "--private")
	if code != exitOK || !strings.Contains(out, "files indexed from MEMORY.md=2 older-notes.md=2 index_notes=1\n") {
		t.Fatalf("private output:\n%s", out)
	}
	code, out, _ = runIndex("check", "--memory-dir", memDir, "--json")
	if code != exitOK || !strings.Contains(out, `"path": "index_note_1"`) || !strings.Contains(out, `"targets": 2`) {
		t.Fatalf("json output:\n%s", out)
	}

	write("older-notes.md", note("older-notes", "More fictional notes, by date", "")+listing)
	code, out, _ = runIndex("check", "--memory-dir", memDir)
	if code != exitOK || !strings.Contains(out, "unindexed_note=2") || !strings.Contains(out, "files indexed from MEMORY.md=2 index_notes=0\n") {
		t.Fatalf("an unmarked second index counted:\n%s", out)
	}
}
