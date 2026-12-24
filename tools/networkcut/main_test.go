package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/tools/networkcut/cut"
)

func TestJudgeCommandWritesTheReportAndItsVerdict(t *testing.T) {
	dir := t.TempDir()
	file := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	snapshots := file("snapshots.jsonl", `{"step":"before","at":"2030-03-04T09:00:00Z","control":"enabled"}
{"step":"during","at":"2030-03-04T09:16:00Z","control":"paused","networkDown":true}
{"step":"after","at":"2030-03-04T09:32:00Z","control":"paused","networkDown":true}
`)
	runs := file("runs.jsonl", `{"at":"2030-03-04T09:05:00Z","event":"tick","action":"none","reason":"network down; waiting for connectivity"}
{"at":"2030-03-04T09:21:00Z","event":"tick","action":"none","reason":"paused"}
{"at":"2030-03-04T09:26:00Z","event":"tick","action":"none","reason":"paused"}
`)
	cuts := file("cuts.jsonl", `{"at":"2030-03-04T09:01:00Z","event":"cut"}
{"at":"2030-03-04T09:20:00Z","event":"restored","by":"stop"}
`)
	report := filepath.Join(dir, "report.json")
	for leg, want := range map[string]int{"pause": 0, "stop": 1, "example": 2} {
		var out, errs bytes.Buffer
		if code := run(cut.Cutter{}, []string{"judge", "--leg", leg, "--snapshots", snapshots, "--runs", runs, "--cuts", cuts, "--report", report}, &out, &errs); code != want {
			t.Errorf("%s: exit %d, want %d\n%s%s", leg, code, want, &out, &errs)
		}
	}
	if b, err := os.ReadFile(report); err != nil || !strings.Contains(string(b), `"findings"`) {
		t.Fatalf("report: %v\n%s", err, b)
	}
}

func TestUnusableCommandsExitTwo(t *testing.T) {
	for _, args := range [][]string{nil, {"example"}, {"cut", "extra"}, {"snapshot"}, {"judge"}} {
		var out, errs bytes.Buffer
		if code := run(cut.Cutter{System: cut.Host()}, args, &out, &errs); code != 2 || errs.Len() == 0 {
			t.Errorf("%v: exit %d, %q", args, code, errs.String())
		}
	}
}
