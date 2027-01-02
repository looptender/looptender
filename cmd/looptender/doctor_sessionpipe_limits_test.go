package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter/sessionpipe"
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
	if got := c["agent.primary.observed"]; !strings.Contains(got.Message, "event metadata and the turn end reason") || !strings.Contains(got.Message, "usage windows and the error class of a turn") {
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
		if r.Checks[0].Status != want || want == "ok" && !strings.Contains(r.Checks[0].Message, "folder mode excludes other accounts. Check access lists") {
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
	if r.Checks[0].Status != "error" || !strings.Contains(r.Checks[0].Fix, "sessionpipe sink list") || strings.Contains(r.Checks[0].Fix, "sink add") || !strings.Contains(r.Checks[0].Fix, "--tier 1") {
		t.Errorf("a missing limits file: %+v", r.Checks[0])
	}
	r = doctorReport{}
	r.add("p.limits_sink", "ok", "", "")
	doctorSessionpipeLimits(&r, "p", filepath.Join(dir, "absent.jsonl"))
	if got := r.Checks[1]; got.Status != "warning" || !strings.Contains(got.Fix, "Never overwrite") {
		t.Errorf("a sink with no file yet: %+v", got)
	}
	r = doctorReport{}
	doctorSessionpipeLimits(&r, "p", dir)
	if r.Checks[0].Status != "error" || !strings.Contains(r.Checks[0].Message, "not a regular file") {
		t.Errorf("a folder as the limits file: %+v", r.Checks[0])
	}
}

func TestDoctorSessionCheckSaysTheSessionIsAtALimitAndWritesNothing(t *testing.T) {
	const id = "8c132906-8c3f-4814-870a-afc3d05e1d2e"
	now := time.Now().UTC().Truncate(time.Millisecond)
	event := func(tier, seq int, typ, data string) string {
		return `{"protocol":1,"id":"01JD0000000000000000000000","type":"` + typ + `","time":"` + now.Format("2006-01-02T15:04:05.000Z") +
			`","tier":` + spItoa(tier) + `,"harness":{"name":"claude-code","version":"2.1.0"},"session":{"id":"` + id + `","seq":` + spItoa(seq) +
			`,"machine":"example-machine"},"privacy":{"rulesets":[],"pii":false},"data":` + data + "}\n"
	}
	started, stopped, failed := event(0, 1, "session.started", `{"source":"startup"}`), event(0, 2, "turn.ended", `{"reason":"stop"}`), event(0, 2, "turn.ended", `{"reason":"error"}`)
	classed := event(1, 2, "turn.ended", `{"reason":"error","error":"rate_limit"}`)
	spent := event(1, 3, "limits.observed", `{"windows":[{"id":"five_hour","used_percent":100,"window_minutes":300,"resets_at":"`+now.Add(2*time.Hour+10*time.Second).Format(time.RFC3339)+`"}]}`)
	for _, c := range []struct {
		name, events, limits string
		optedIn, held        bool
		status, words        string
	}{
		{"between turns at a spent window", started + stopped, spent, true, false, "ok", "reads at a usage limit that resets in 2h0m0s now"},
		{"the same while held", started + stopped, spent, true, true, "warning", "reads at a usage limit that resets in 2h0m0s now, but the loop is held"},
		{"a turn that ended at a limit", started + failed, classed + spent, true, false, "ok", "reads at a usage limit that resets in 2h0m0s now"},
		{"a limit with no reset reported", started + failed, classed, true, false, "ok", "reads at a usage limit with no reported reset time now"},
		{"the same files without limits_file", started + stopped, spent, false, false, "ok", "reads between turns now"},
	} {
		for _, checked := range []bool{false, true} {
			t.Run(c.name+map[bool]string{false: ", never checked", true: ", checked before"}[checked], func(t *testing.T) {
				dir := t.TempDir()
				events, limits := filepath.Join(dir, "events.jsonl"), filepath.Join(dir, "limits.jsonl")
				target := config.Sessionpipe{Session: "claude-code:" + id, EventsFile: events}
				if c.optedIn {
					target.LimitsFile = limits
				}
				write := func(first, second string) {
					t.Helper()
					if err := errors.Join(os.WriteFile(events, []byte(first), 0o600), os.WriteFile(limits, []byte(second), 0o600)); err != nil {
						t.Fatal(err)
					}
				}
				if checked {
					write(started, "")
					if _, err := sessionpipe.New(target, filepath.Join(dir, "state", "targets", "primary")).Observe(t.Context()); err != nil {
						t.Fatal(err)
					}
				}
				write(c.events, c.limits)
				contents := func() string {
					t.Helper()
					var all strings.Builder
					if err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
						if err != nil {
							return err
						}
						all.WriteString(path + "\n")
						if d.IsDir() {
							return nil
						}
						b, err := os.ReadFile(path)
						all.Write(b)
						return err
					}); err != nil {
						t.Fatal(err)
					}
					return all.String()
				}
				before := contents()
				r := doctorReport{ControlState: "enabled"}
				if c.held {
					r.ControlState = "awaiting user"
				}
				doctorSessionpipeSession(t.Context(), &r, "agent.primary.session", filepath.Join(dir, "state"), target)
				if len(r.Checks) != 1 || r.Checks[0].Status != c.status || !strings.Contains(r.Checks[0].Message, c.words) {
					t.Errorf("checks %+v, want one [%s] with %q", r.Checks, c.status, c.words)
				}
				if after := contents(); after != before {
					t.Errorf("doctor changed the folder from\n%s\nto\n%s", before, after)
				}
			})
		}
	}
}

func TestDoctorDisclosesResetWakeOnlyWithBothOptions(t *testing.T) {
	for _, limits := range []string{"", "limits.jsonl"} {
		for _, send := range []string{"", config.SessionpipeSendWakeOnly} {
			s := &config.Sessionpipe{Session: "claude-code:8c132906-8c3f-4814-870a-afc3d05e1d2e", EventsFile: "events.jsonl", LimitsFile: limits, Send: send}
			checks := doctorSessionpipeChecks(t, s, true, &fakeSessionpipe{})
			got := checks["agent.primary.observed"].Message
			if strings.Contains(got, "one wake after a known usage limit resets") != (limits != "" && send != "") {
				t.Errorf("limits %q send %q: %s", limits, send, got)
			}
		}
	}
}
