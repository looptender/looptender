package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

func sessionpipeTwoSinks(events, limits string, limitsTier int, limitsMaxTier, limitsPaused string) string {
	one := sessionpipeStatusJSON("file:"+events, 0, "null", "null", "current")
	second := `,{"name":"looptender-limits","url":` + spQuote("file:"+limits) + `,"tier":` + spItoa(limitsTier) + `,"max_tier":` + limitsMaxTier + `,"pii":false,"tools":"all","control":false,"paused":` + limitsPaused + `,"pending_sessions":0}],`
	return strings.Replace(one, `],"timing"`, strings.TrimSuffix(second, ",")+`,"timing"`, 1)
}

func TestDoctorSessionpipeLimitsSink(t *testing.T) {
	dir := t.TempDir()
	events, limits := filepath.Join(dir, "FICTIONAL-events.jsonl"), filepath.Join(dir, "FICTIONAL-limits.jsonl")
	for _, file := range []string{events, limits} {
		if err := os.WriteFile(file, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s := &config.Sessionpipe{Session: "claude-code:8c132906-8c3f-4814-870a-afc3d05e1d2e", EventsFile: events, LimitsFile: limits, CLI: os.Args[0]}
	for name, tc := range map[string]struct {
		status      string
		want, words string
	}{
		"tier 1":                  {sessionpipeTwoSinks(events, limits, 1, "null", "null"), "ok", "tier-1 sessionpipe file sink writes the limits file"},
		"tier 2":                  {sessionpipeTwoSinks(events, limits, 2, "null", "null"), "error", "sends tier 2"},
		"tier 3":                  {sessionpipeTwoSinks(events, limits, 3, "null", "null"), "error", "sends tier 3"},
		"tier 3 capped at 1":      {sessionpipeTwoSinks(events, limits, 3, "1", "null"), "ok", "tier-1"},
		"tier 0":                  {sessionpipeTwoSinks(events, limits, 0, "null", "null"), "error", "carries no usage windows"},
		"paused":                  {sessionpipeTwoSinks(events, limits, 1, "null", `"2026-11-23T00:00:00Z"`), "warning", "paused"},
		"no sink for the file":    {sessionpipeStatusJSON("file:"+events, 0, "null", "null", "current"), "error", "No sessionpipe file sink writes the limits file"},
		"only the tier-0 sink":    {sessionpipeTwoSinks(events, filepath.Join(dir, "elsewhere.jsonl"), 1, "null", "null"), "error", "No sessionpipe file sink writes the limits file"},
		"status cannot be parsed": {`{"sinks":"text"}`, "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			c := doctorSessionpipeChecks(t, s, false, &fakeSessionpipe{version: "0.22.1", status: tc.status})
			got, present := c["agent.primary.limits_sink"]
			if tc.want == "" {
				if present {
					t.Fatalf("an unreadable status still judged the limits sink: %+v", got)
				}
				return
			}
			if got.Status != tc.want || !strings.Contains(got.Message, tc.words) {
				t.Fatalf("limits_sink: %+v, want [%s] with %q", got, tc.want, tc.words)
			}
			if sink := c["agent.primary.sink"]; sink.Status != "ok" {
				t.Errorf("the tier-0 sink check changed with the limits sink: %+v", sink)
			}
			if tc.want == "error" {
				if next := c["agent.primary.next"]; next.Status != "error" || !strings.Contains(next.Message, "(limits_sink)") {
					t.Errorf("a refused limits sink is not the next step: %+v", next)
				}
			}
		})
	}
	c := doctorSessionpipeChecks(t, s, false, &fakeSessionpipe{version: "0.22.1", status: sessionpipeTwoSinks(events, limits, 1, "null", "null")})
	if got := c["agent.primary.observed"]; !strings.Contains(got.Message, "decodes from it only the usage windows and the error class of a turn") {
		t.Errorf("the observed notice does not say what is read from the tier-1 file: %+v", got)
	}
	tierOneEvents := strings.Replace(sessionpipeTwoSinks(events, limits, 1, "null", "null"), `"tier":0`, `"tier":1`, 1)
	c = doctorSessionpipeChecks(t, s, false, &fakeSessionpipe{version: "0.22.1", status: tierOneEvents})
	if got := c["agent.primary.sink"]; got.Status != "error" || !strings.Contains(got.Message, "sends tier 1") {
		t.Errorf("with limits on, a tier-1 sink writing the events file is no longer refused: %+v", got)
	}

	off := *s
	off.LimitsFile = ""
	c = doctorSessionpipeChecks(t, &off, false, &fakeSessionpipe{version: "0.22.1", status: sessionpipeTwoSinks(events, limits, 1, "null", "null")})
	if got := c["agent.primary.limits"]; got.Status != "unavailable" || !strings.Contains(got.Message, "reads neither") {
		t.Errorf("a loop that did not opt in: %+v", got)
	}
	if _, present := c["agent.primary.limits_sink"]; present {
		t.Error("a loop that did not opt in has a limits sink check")
	}
	if got := c["agent.primary.observed"]; strings.Contains(got.Message, "tier-1") {
		t.Errorf("a loop that did not opt in is told a tier-1 file is read: %+v", got)
	}
}

func TestDoctorRefusesALimitsFileOthersCanRead(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix mode bits; Windows reports the DACL check instead")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "FICTIONAL-limits.jsonl")
	for mode, want := range map[os.FileMode]string{0o600: "ok", 0o400: "ok", 0o644: "error", 0o640: "error", 0o604: "error", 0o664: "error", 0o602: "error", 0o620: "error"} {
		if err := os.Remove(file); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(file, mode); err != nil {
			t.Fatal(err)
		}
		var r doctorReport
		doctorSessionpipeLimits(&r, "p", file)
		if len(r.Checks) != 1 || r.Checks[0].ID != "p.limits" || r.Checks[0].Status != want {
			t.Errorf("mode %o: %+v, want %s", mode, r.Checks, want)
		}
		if want == "error" && (!strings.Contains(r.Checks[0].Message, "refuses it") || !strings.Contains(r.Checks[0].Fix, "chmod 600")) {
			t.Errorf("mode %o: the refusal does not say so or how to fix it: %+v", mode, r.Checks[0])
		}
		if strings.Contains(r.Checks[0].Message+r.Checks[0].Fix, "FICTIONAL") {
			t.Errorf("mode %o: the check names the file: %+v", mode, r.Checks[0])
		}
	}
	private := filepath.Join(dir, "private")
	if err := os.Mkdir(private, 0o700); err != nil {
		t.Fatal(err)
	}
	for mode, want := range map[os.FileMode]string{0o644: "ok", 0o664: "error"} {
		inside := filepath.Join(private, "FICTIONAL-limits.jsonl")
		if err := errors.Join(os.WriteFile(inside, nil, 0o600), os.Chmod(inside, mode)); err != nil {
			t.Fatal(err)
		}
		var r doctorReport
		doctorSessionpipeLimits(&r, "p", inside)
		if r.Checks[0].Status != want || want == "ok" && !strings.Contains(r.Checks[0].Message, "its folder is open to its owner only") {
			t.Errorf("mode %o in an owner-only folder: %+v, want %s", mode, r.Checks[0], want)
		}
	}
	var events doctorReport
	if err := os.Chmod(file, 0o644); err != nil {
		t.Fatal(err)
	}
	doctorSessionpipeFile(&events, "f", file)
	if events.Checks[0].Status != "warning" {
		t.Fatalf("control: the same mode on a tier-0 events file is %s, want the warning it has always been", events.Checks[0].Status)
	}

	var r doctorReport
	doctorSessionpipeLimits(&r, "p", filepath.Join(dir, "absent.jsonl"))
	if r.Checks[0].Status != "error" || !strings.Contains(r.Checks[0].Fix, "install -m 600") || !strings.Contains(r.Checks[0].Fix, "--tier 1") {
		t.Errorf("a missing limits file: %+v", r.Checks[0])
	}
	r = doctorReport{}
	r.add("p.limits_sink", "ok", "", "")
	doctorSessionpipeLimits(&r, "p", filepath.Join(dir, "absent.jsonl"))
	if got := r.Checks[1]; got.Status != "warning" || !strings.Contains(got.Fix, "install -m 600") {
		t.Errorf("a sink with no file yet: %+v", got)
	}
	r = doctorReport{}
	doctorSessionpipeLimits(&r, "p", dir)
	if r.Checks[0].Status != "error" || !strings.Contains(r.Checks[0].Message, "not a regular file") {
		t.Errorf("a folder as the limits file: %+v", r.Checks[0])
	}
}
