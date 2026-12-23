//go:build darwin || linux

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/cortexindex"
	"github.com/looptender/looptender/internal/cortexjournal"
)

func sizedIndexMemory(t *testing.T, lines int) (string, string) {
	t.Helper()
	dir := cortexSafeMemory(t)
	var b strings.Builder
	b.WriteString("- [Example release](example-release.md) — fictional release plan\n")
	for i := 2; i <= lines; i++ {
		fmt.Fprintf(&b, "- [Example site %d](https://example.com/%d) — é\n", i, i)
	}
	index := filepath.Join(dir, "MEMORY.md")
	if err := os.WriteFile(index, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "example-route.md"), []byte("Fictional route.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir, index
}

func TestCortexIndexCheckReportsSize(t *testing.T) {
	for _, tc := range []struct {
		lines           int
		state, findings string
		notice          string
	}{
		{179, "state=ok", "findings=0", ""},
		{180, "state=close", "findings=0", "notice: the index is close to Claude Code's load limit"},
		{200, "state=close", "findings=0", "notice: the index is close to Claude Code's load limit"},
		{202, "state=over lines_past=2 entries_past=2 first_line_past=201", "findings=1", "2 lines (2 entries), from line 201"},
	} {
		dir, _ := sizedIndexMemory(t, tc.lines)
		before := dedupeMemoryStamp(t, dir)
		code, out, errs := runIndex("check", "--memory-dir", dir)
		if code != exitOK || !strings.Contains(out, tc.state) || !strings.Contains(out, tc.findings) || !strings.Contains(out, tc.notice) {
			t.Fatalf("%d lines: %d %s\n%s", tc.lines, code, errs, out)
		}
		if tc.notice == "" && strings.Contains(out, "notice:") {
			t.Fatalf("%d lines has a notice:\n%s", tc.lines, out)
		}
		if strings.Contains(out, "Example site") {
			t.Fatalf("default output names entries:\n%s", out)
		}
		if dedupeMemoryStamp(t, dir) != before {
			t.Fatal("memory files changed")
		}
	}
	dir, _ := sizedIndexMemory(t, 202)
	_, out, _ := runIndex("check", "--memory-dir", dir, "--private")
	if !strings.Contains(out, "index line 201: - [Example site 201]") || !strings.Contains(out, "index line 202: - [Example site 202]") || strings.Contains(out, "index line 200:") {
		t.Fatalf("private output:\n%s", out)
	}
	_, out, _ = runIndex("check", "--memory-dir", dir, "--json")
	var r struct {
		IndexSize map[string]any
		Counts    map[string]int
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"lines": 202.0, "limitBytes": 25000.0, "limitLines": 200.0, "limitSource": "claude_code", "state": "over", "firstLinePast": 201.0, "linesPast": 2.0, "entriesPast": 2.0}
	for k, v := range want {
		if r.IndexSize[k] != v {
			t.Fatalf("%s = %v, want %v", k, r.IndexSize[k], v)
		}
	}
	if r.IndexSize["bytes"] == nil || r.Counts["index_over_limit"] != 1 {
		t.Fatalf("report = %s", out)
	}
}

func TestCortexIndexWritesSucceedAndSayTheSize(t *testing.T) {
	const line = "- [Example route](example-route.md) — fictional route"
	for _, tc := range []struct {
		lines         int
		state, notice string
	}{
		{178, cortexindex.SizeOK, ""},
		{179, cortexindex.SizeClose, "notice: the index is close to"},
		{199, cortexindex.SizeClose, "notice: the index is close to"},
		{200, cortexindex.SizeOver, "notice: the index is over"},
	} {
		commands := map[string]func(index string) []string{
			"add": func(string) []string { return []string{"index", "line", "add", "--line", line} },
			"replace": func(index string) []string {
				b, err := os.ReadFile(index)
				if err != nil {
					t.Fatal(err)
				}
				grown := append(b, "- [Example site](https://example.com/last) — é\n"...)
				if err := os.WriteFile(index, grown, 0o600); err != nil {
					t.Fatal(err)
				}
				return []string{"index", "line", "replace", "--expect", cortexjournal.Digest(grown), "--old", "- [Example site](https://example.com/last) — é", "--new", line}
			},
			"decision": func(string) []string {
				return []string{"decision", "add", "--note", "example-route", "--description", "fictional route", "--text", "Use the fictional route."}
			},
		}
		for name, args := range commands {
			t.Run(fmt.Sprintf("%s from %d", name, tc.lines), func(t *testing.T) {
				dir, index := sizedIndexMemory(t, tc.lines)
				code, out, errs := cortexSafeRun(t, append(args(index), "--memory", dir)...)
				if code != exitOK || !strings.Contains(out, tc.notice) || (tc.notice == "" && strings.Contains(out, "notice:")) {
					t.Fatalf("%d %s\n%s", code, errs, out)
				}
				b, err := os.ReadFile(index)
				if err != nil || !strings.Contains(string(b), "(example-route.md)") || strings.Count(string(b), "\n") != tc.lines+1 {
					t.Fatalf("line not written: %v", err)
				}
				dir, index = sizedIndexMemory(t, tc.lines)
				_, out, _ = cortexSafeRun(t, append(args(index), "--memory", dir, "--json")...)
				var r cortexWriteResult
				if err := json.Unmarshal([]byte(out), &r); err != nil || r.IndexSize == nil || r.IndexSize.State != tc.state || r.IndexSize.Lines != tc.lines+1 {
					t.Fatalf("json = %v %s", err, out)
				}
			})
		}
	}
}

func TestCortexDecisionWithoutAnIndexWriteSaysNoSize(t *testing.T) {
	dir, _ := sizedIndexMemory(t, 202)
	code, out, errs := cortexSafeRun(t, "decision", "add", "--memory", dir, "--note", "example-release", "--text", "Keep the fictional plan.", "--json")
	if code != exitOK || strings.Contains(out, "indexSize") {
		t.Fatalf("%d %s %s", code, out, errs)
	}
}
