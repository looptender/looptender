//go:build darwin || linux

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/cortexrecall"
)

func TestCortexCheckStartupWakeAndDeferral(t *testing.T) {
	f, records, state := obligationsSetup(t)
	dir := filepath.Dir(records)
	before, beforeState := recallTreeStamp(t, dir), recallTreeStamp(t, state)
	code, out, errs := f.run("cortex", "check", "--startup")
	if code != exitOK || !strings.HasPrefix(out, "memory needs attention: 1\nObligations due at wake (1)") || strings.Contains(out, "invoice") {
		t.Fatalf("wake: %d %s %s", code, out, errs)
	}
	if code, out, _ := f.run("cortex", "check", "--startup", "--private"); code != exitOK || !strings.Contains(out, "example-run-reconcile") || strings.Contains(out, "example-owner-choice") {
		t.Fatalf("wake IDs: %d %q", code, out)
	}
	if before != recallTreeStamp(t, dir) || beforeState != recallTreeStamp(t, state) {
		t.Fatal("startup changed memory or state")
	}
	if code, _, errs := f.run("cortex", "obligation", "defer", "--id", "example-run-reconcile", "--until", "2030-01-11T00:00:00Z", "--reason", "Wait for the example data."); code != exitOK {
		t.Fatal(errs)
	}
	if code, out, errs := f.run("cortex", "check", "--startup"); code != exitOK || out != "memory ok\n" {
		t.Fatalf("deferred: %d %q %s", code, out, errs)
	}
	if code, out, _ := f.run("cortex", "check"); code != exitOK || !strings.Contains(out, "gaps=0") {
		t.Fatalf("detailed output: %d %q", code, out)
	}
	if err := os.WriteFile(records, []byte("```cortex-record\ninvalid\n```\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := f.run("cortex", "check", "--startup"); code != exitOK || !strings.Contains(out, "records_refused") {
		t.Fatalf("invalid records: %d %q", code, out)
	}
}

func TestCortexCheckStartupLimitsAndGaps(t *testing.T) {
	f, records, _ := obligationsSetup(t)
	dir := filepath.Dir(records)
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("invoices.md", "Example")
	write("MEMORY.md", "- [Missing](missing.md)\n"+strings.Repeat("line\n", 200))
	large := strings.Repeat("x", cortexrecall.MaxFileBytes+1)
	for i := 9; i >= 0; i-- {
		write(fmt.Sprintf("large-%d.md", i), large)
	}
	write(".hidden.md", large)
	write("exact.md", large[1:])
	code, out, errs := f.run("cortex", "check", "--startup", "--private", "--json")
	var report cortexCheckOutput
	if code != exitCortexGaps || json.Unmarshal([]byte(out), &report) != nil || report.Total() != 1 || report.Startup == nil {
		t.Fatalf("report: %d %s %s", code, out, errs)
	}
	r := report.Startup
	if r.IndexSize.State != "over" || len(r.OversizedPaths) != 8 || r.OversizedPaths[0] != "large-0.md" || r.OversizedPaths[7] != "large-7.md" || r.OversizedMore != 2 {
		t.Fatalf("limits: %+v", r)
	}
	code, out, errs = f.run("cortex", "check", "--startup")
	if code != exitCortexGaps || !strings.HasPrefix(out, "memory needs attention: 3\n") || !strings.Contains(out, "Repair the broken link") || strings.Contains(out, "large-") || strings.Contains(out, "missing.md") {
		t.Fatalf("public: %d %s %s", code, out, errs)
	}
}

func TestCortexCheckStartupJournalDrift(t *testing.T) {
	f, records, _ := obligationsSetup(t)
	if code, _, errs := cortexSafeRun(t, "note", "append", "-c", f.cfg, "--file", "invoices.md", "--text", "Tracked."); code != exitOK {
		t.Fatal(errs)
	}
	if err := os.WriteFile(records, []byte("Direct edit."), 0600); err != nil {
		t.Fatal(err)
	}
	code, out, errs := f.run("cortex", "check", "--startup")
	if code != exitOK || !strings.HasPrefix(out, "memory needs attention: 1\nFiles differ from the write journal") || strings.Contains(out, "Direct edit.") {
		t.Fatalf("journal: %d %s %s", code, out, errs)
	}
}

func TestCortexCheckStartupIncompleteScan(t *testing.T) {
	f, records, _ := obligationsSetup(t)
	if err := os.WriteFile(filepath.Join(filepath.Dir(records), "oversized.md"), make([]byte, cortexSafeMaxReadBytes+1), 0600); err != nil {
		t.Fatal(err)
	}
	code, out, errs := f.run("cortex", "check", "--startup", "--json", "--private")
	var report cortexCheckOutput
	if code != exitOK || json.Unmarshal([]byte(out), &report) != nil || report.Startup == nil || report.Startup.WakeDue != nil ||
		report.SkippedFiles != 1 || !strings.Contains(out, "oversized.md") || !strings.Contains(out, "could not be checked") {
		t.Fatalf("partial scan: %d %s %s", code, out, errs)
	}
}
