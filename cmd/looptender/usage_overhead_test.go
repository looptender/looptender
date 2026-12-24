package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestUsageOverheadCommand(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("documented in docs/windows.md: usage-overhead reads no files on Windows")
	}
	base := filepath.Join("testdata", "laneoverhead", "baseline.json")
	cand := filepath.Join("testdata", "laneoverhead", "candidate.json")
	var out, errout bytes.Buffer
	if code := run(context.Background(), []string{"usage-overhead", "--evidence", base}, &out, &errout); code != 0 {
		t.Fatalf("code %d %s", code, &errout)
	}
	var r usageOverheadReport
	if err := json.Unmarshal(out.Bytes(), &r); err != nil || r.Report == nil || r.Report.Status != "attributed" || r.Report.Accepted != 2 || r.Comparison != nil {
		t.Fatalf("%v %s", err, &out)
	}
	if !strings.Contains(out.String(), `"category":"redundant retry of accepted work","repeatedOrMisassigned":true,"attempts":1,"attemptsWithTokens":1,"recordedTokens":330`) ||
		!strings.Contains(out.String(), `"category":"duplicate assignment","repeatedOrMisassigned":true,"attempts":1,"attemptsWithTokens":1,"recordedTokens":1210`) {
		t.Fatalf("categories: %s", &out)
	}

	out.Reset()
	if code := run(context.Background(), []string{"usage-overhead", "--baseline", base, "--candidate", cand}, &out, &errout); code != 0 {
		t.Fatalf("code %d %s", code, &errout)
	}
	r = usageOverheadReport{}
	if err := json.Unmarshal(out.Bytes(), &r); err != nil || r.Comparison == nil || r.Comparison.Status != "difference recorded" || r.Comparison.RecordedTokenDelta == nil || *r.Comparison.RecordedTokenDelta != -(330+1210) {
		t.Fatalf("%v %s", err, &out)
	}
	if strings.Contains(strings.ToLower(out.String()), "saved") {
		t.Fatalf("saving wording: %s", &out)
	}
}

func TestUsageOverheadWordingMakesNoSavingClaim(t *testing.T) {
	for _, text := range []string{usageOverheadLimits, usageOverheadHelp} {
		if clause := unsupportedSavingClaim(text); clause != "" {
			t.Fatalf("unsupported saving claim: %q", clause)
		}
	}
}

func TestUsageOverheadRefusesAmbiguousInput(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "laneoverhead", "baseline.json"))
	if err != nil {
		t.Fatal(err)
	}
	if parseLaneWorkExport(raw).Version != 1 {
		t.Fatal("fixture refused")
	}
	for name, mutated := range map[string][]byte{
		"repeated key":  bytes.Replace(raw, []byte(`"assignedLane": "lane-preview"`), []byte(`"assignedLane": "lane-preview", "assignedLane": "lane-stray"`), 1),
		"alias":         bytes.Replace(raw, []byte(`"retryOf"`), []byte(`"RetryOf"`), 1),
		"unknown field": bytes.Replace(raw, []byte(`"lane": "lane-docs"`), []byte(`"lane": "lane-docs", "transcript": "x"`), 1),
		"trailing":      append(append([]byte{}, raw...), []byte(`{}`)...),
	} {
		if bytes.Equal(mutated, raw) {
			t.Fatalf("%s: fixture edit did not apply", name)
		}
		if parseLaneWorkExport(mutated).Version != 0 {
			t.Fatalf("%s accepted", name)
		}
	}

	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.json")
	for _, args := range [][]string{
		{"usage-overhead", "--evidence", missing},
		{"usage-overhead", "--baseline", missing, "--candidate", missing},
		{"usage-overhead", "--wrong", missing},
		{"usage-overhead", "--help"},
	} {
		var out, errout bytes.Buffer
		run(context.Background(), args, &out, &errout)
		if strings.Contains(out.String()+errout.String(), dir) {
			t.Fatalf("path leaked: %v", args)
		}
	}
	var out, errout bytes.Buffer
	if code := run(context.Background(), []string{"usage-overhead", "--evidence", missing}, &out, &errout); code != 0 || !strings.Contains(out.String(), `"status":"invalid: missing or unreadable export"`) {
		t.Fatalf("missing file: %d %s", code, &out)
	}
	if code := run(context.Background(), []string{"usage-overhead"}, &out, &errout); code != exitUsage {
		t.Fatalf("no args: %d", code)
	}
}
