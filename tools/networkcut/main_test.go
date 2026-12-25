package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

type ordinaryMachine struct{}

func (ordinaryMachine) Virtual() (bool, error)                        { return false, nil }
func (ordinaryMachine) MachineID() (string, error)                    { return "", nil }
func (ordinaryMachine) Superuser() bool                               { return false }
func (ordinaryMachine) RootOwned(string) error                        { return nil }
func (ordinaryMachine) Run(string, ...string) (string, string, error) { return "", "", nil }
func (ordinaryMachine) CopySelf(string) error                         { return nil }
func (ordinaryMachine) Now() time.Time                                { return time.Time{} }
func (ordinaryMachine) Sleep(time.Duration)                           {}

func TestRunRefusesBeforeItStartsAnything(t *testing.T) {
	out := filepath.Join(t.TempDir(), "run")
	for want, args := range map[string][]string{
		"run needs --model":             {"run", "--out", out},
		`"example" is none of them`:     {"run", "--model", "example-model", "--legs", "idle,example", "--out", out},
		"each run needs a new folder":   {"run", "--model", "example-model", "--out", t.TempDir()},
		"unexpected argument":           {"run", "--model", "example-model", "extra"},
		"refused: ":                     {"run", "--model", "example-model", "--out", out},
		"flag provided but not defined": {"run", "--model", "example-model", "--provider", "example"},
		"not a virtual machine":         {"allowed"},
	} {
		var stdout, stderr bytes.Buffer
		if code := run(cut.Cutter{System: ordinaryMachine{}}, args, &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), want) {
			t.Errorf("%v: exit %d, want 2 and %q\n%s%s", args, code, want, &stdout, &stderr)
		}
		if _, err := os.Stat(out); err == nil {
			t.Fatalf("%v left an evidence folder", args)
		}
	}
}
