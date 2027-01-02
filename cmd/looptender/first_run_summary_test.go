package main

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/diskspace"
	"github.com/looptender/looptender/internal/state"
)

func TestStatusSummaryComesFirstAndSaysTheNextStep(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		control, daemon string
		hold            control.File
		archived        bool
		check           *state.Check
		want            []string
	}{
		{"disabled", "not_recorded", control.File{}, false, nil, []string{"summary:   disabled; idle", "last check: none recorded yet", "next step: start turns supervision on"}},
		{"disabled", "not_recorded", control.File{Stop: true, Paused: true}, false, nil, []string{"next step: the loop is also held (stop requested, paused): resume clears the hold and start turns supervision on"}},
		{"enabled", "responsive", control.File{}, false, &state.Check{At: at, Action: "wake", Outcome: "succeeded"}, []string{"last check: 2026-12-01T09:00:00Z, wake, outcome succeeded", "supervisor: responsive"}},
		{"enabled", "not_recorded", control.File{}, false, nil, []string{"next step: no supervisor answers; run start"}},
		{"completed", "responsive", control.File{}, false, nil, []string{"next step: the task is marked complete; stop and archive"}},
		{"stop requested", "responsive", control.File{}, false, nil, []string{"archive the loop when you are done with it, which also ends its daemon"}},
		{"awaiting user", "responsive", control.File{}, false, nil, []string{"a person is needed"}},
		{"stop requested", "not_recorded", control.File{}, true, nil, []string{"none; the loop is archived"}},
	} {
		out := statusOut{ControlState: c.control, Control: c.hold, Runtime: runtimeStatus{Reason: "idle", NextCheck: "normally due soon"}, Daemon: daemonStatus{State: c.daemon}}
		if c.archived {
			out.Archived = &archiveView{}
		}
		var b bytes.Buffer
		printStatusSummary(&b, out, state.File{LastCheck: c.check})
		text := b.String()
		if !strings.HasPrefix(text, "summary:   ") || !strings.HasSuffix(text, "details:\n") {
			t.Fatalf("%s: shape:\n%s", c.control, text)
		}
		for _, w := range c.want {
			if !strings.Contains(text, w) {
				t.Fatalf("%s: missing %q:\n%s", c.control, w, text)
			}
		}
		if c.control == "enabled" && c.daemon == "responsive" && strings.Contains(text, "next step:") {
			t.Fatalf("a running loop got a next step:\n%s", text)
		}
	}
}

func TestDoctorVerdict(t *testing.T) {
	checks := func(s ...string) []doctorCheck {
		var out []doctorCheck
		for i := 0; i < len(s); i += 2 {
			out = append(out, doctorCheck{ID: s[i], Status: s[i+1]})
		}
		return out
	}
	for _, c := range []struct {
		control string
		holds   []string
		offline bool
		checks  []doctorCheck
		want    string
	}{
		{"paused", []string{"paused"}, false, checks("config", "ok"), "verdict: held (paused); it sends nothing until resume; no errors or warnings"},
		{"disabled", []string{"stop requested"}, false, checks("config", "ok"), "verdict: held (stop requested) and disabled; it sends nothing until resume and start"},
		{"disabled", nil, true, checks("config", "ok", "agent.codex.login", "unavailable"), "verdict: ready to start; no errors or warnings; 1 not checked or not recorded yet ([unavailable] below; --offline skips"},
		{"disabled", nil, false, checks("config", "ok", "heartbeat", "unavailable", "probes", "unknown"), "verdict: ready to start; no errors or warnings; 2 not checked or not recorded yet"},
		{"enabled", nil, false, checks("config", "ok"), "verdict: no problems found; no errors or warnings"},
		{"disabled", nil, false, checks("routes.single", "warning", "config", "ok"), "verdict: ready to start; 1 warning to read first (routes.single)"},
		{"disabled", nil, false, checks("config", "error", "task", "error", "routes.single", "warning"), "verdict: 2 to fix first (config, task); 1 warning (routes.single)"},
	} {
		if got := doctorVerdict(doctorReport{ControlState: c.control, holds: c.holds, offline: c.offline, Checks: c.checks}); !strings.HasPrefix(got, c.want) {
			t.Fatalf("got %q, want prefix %q", got, c.want)
		}
	}
}

func TestInitPrintsASummaryBeforeTheDetails(t *testing.T) {
	f := newSetupFixture(t)
	code, out, errOut := f.run(t, f.args(), "")
	if code != 0 {
		t.Fatalf("%d %s", code, errOut)
	}
	summary, loop := strings.Index(out, "Summary: loop example-loop will keep a new headless codex session going on "), strings.Index(out, "\nLoop: example-loop\n")
	if summary != 0 || loop < summary || !strings.Contains(out[:loop], "Supervision stays off until you run start") || !strings.Contains(out[:loop], "Next, once setup writes it: run doctor, then start") || !strings.Contains(out, "Details:\nLoop: ") {
		t.Fatalf("summary not first:\n%s", out)
	}
}

func TestInitDryRunSummaryPromisesNoCommands(t *testing.T) {
	f := newSetupFixture(t)
	code, out, errOut := f.run(t, append(f.args(), "--dry-run"), "")
	if code != 0 {
		t.Fatalf("%d %s", code, errOut)
	}
	if !strings.Contains(out, "Dry run: nothing is written, so no doctor or start command is printed.") || strings.Contains(out, "run doctor, then start") {
		t.Fatalf("dry run summary:\n%s", out)
	}
}

func TestStatusSummaryNamesANearlyFullDiskOnlyAtTheCriticalLevel(t *testing.T) {
	for level, want := range map[string]string{
		diskspace.Critical: "summary:   enabled; active; disk nearly full\n",
		diskspace.Low:      "summary:   enabled; active\n",
		diskspace.OK:       "summary:   enabled; active\n",
	} {
		var b bytes.Buffer
		printStatusSummary(&b, statusOut{ControlState: "enabled", Runtime: runtimeStatus{Reason: "active"}, DiskSpace: diskSpaceStatus{Level: level}}, state.File{})
		if !strings.HasPrefix(b.String(), want) {
			t.Errorf("%s: %s", level, b.String())
		}
	}
}
