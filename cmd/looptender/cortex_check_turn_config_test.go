//go:build darwin || linux

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCortexCheckTurnUsesTheLoopsMemoryDirectory(t *testing.T) {
	f, memDir, _ := recallFixture(t)
	since := checkTurnStart.Format(time.RFC3339)
	if code, _, errOut := f.run("cortex", "check-turn", "--text", checkTurnCommitted, "--since", since); code != exitFailed || !strings.Contains(errOut, "names no memory directory") {
		t.Fatalf("unnamed: %d %q", code, errOut)
	}
	if code, _, errs := f.run("memory-dir", "set", "--path", memDir); code != exitOK {
		t.Fatalf("set: %s", errs)
	}
	code, out, _ := f.run("cortex", "check-turn", "--text", checkTurnCommitted, "--since", since, "--json")
	if code != exitUnrecordedCommitment || !strings.Contains(out, `"checkedPaths":["`+memDir+`"]`) {
		t.Fatalf("unrecorded: %d %q", code, out)
	}
	note := filepath.Join(memDir, "coordinator", "DECISIONS.md")
	at := checkTurnStart.Add(time.Minute)
	if err := os.Chtimes(note, at, at); err != nil {
		t.Fatal(err)
	}
	if code, out, _ = f.run("cortex", "check-turn", "--text", checkTurnCommitted, "--since", since, "--json"); code != exitOK || !strings.Contains(out, "DECISIONS.md") {
		t.Fatalf("recorded: %d %q", code, out)
	}
}
