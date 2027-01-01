//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/testexec"
)

type carryOnFixture struct {
	t                            *testing.T
	cfg, limits, stateDir, brief string
	repo, fake                   string
}

func carryOnLine(typ string, seq, tier int, at time.Time, data map[string]any) string {
	var e map[string]any
	if err := json.Unmarshal([]byte(observedEvent(typ, seq, at, data)), &e); err != nil {
		panic(err)
	}
	e["tier"] = tier
	b, err := json.Marshal(e)
	if err != nil {
		panic(err)
	}
	return string(b) + "\n"
}

func (f carryOnFixture) run(args ...string) (int, string) {
	var out bytes.Buffer
	code := run(context.Background(), args, &out, &out)
	return code, out.String()
}

func (f carryOnFixture) must(args ...string) string {
	f.t.Helper()
	code, out := f.run(args...)
	if code != exitOK {
		f.t.Fatalf("%v: %d %s", args, code, out)
	}
	return out
}

func (f carryOnFixture) status(now time.Time) statusOut {
	f.t.Helper()
	cfg, err := config.Load(f.cfg)
	if err != nil {
		f.t.Fatal(err)
	}
	st, err := readStatus(f.t.Context(), cfg, now, time.Hour, func(context.Context, string, string, bool) daemonStatus { return daemonStatus{State: "responsive"} })
	if err != nil {
		f.t.Fatal(err)
	}
	return st
}

func newCarryOnFixture(t *testing.T, class string, resetsAt time.Time, routes, enableLanes bool) carryOnFixture {
	t.Helper()
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv(claudeCodeSessionVar, "")
	base := newFixture(t)
	f := carryOnFixture{t: t, cfg: filepath.Join(base.dir, "observed.yaml"), limits: filepath.Join(base.dir, "limits.jsonl"), stateDir: filepath.Join(base.dir, "observed-state"),
		brief: filepath.Join(base.dir, "example-observed-carry-on.md"), repo: filepath.Join(base.dir, "repo"), fake: filepath.Join(base.dir, "fake")}
	if err := os.Mkdir(f.fake, 0o700); err != nil {
		t.Fatal(err)
	}
	claude := filepath.Join(base.dir, "bin", "claude-lanes")
	testexec.Script(t, claude, fmt.Sprintf(fakeLaneClaude, f.fake))
	gitInit(t, f.repo)
	now := time.Now().UTC().Truncate(time.Millisecond)
	ended := now.Add(-30 * time.Second)
	events := filepath.Join(base.dir, "events.jsonl")
	write(t, events, observedEvent("session.started", 1, now.Add(-2*time.Minute), nil)+observedEvent("turn.started", 2, now.Add(-time.Minute), nil)+
		observedEvent("turn.ended", 3, ended, map[string]any{"reason": "error"}), 0o600)
	limits := ""
	if !resetsAt.IsZero() {
		limits = carryOnLine("limits.observed", 2, 1, now.Add(-time.Minute), map[string]any{"windows": []map[string]any{{"id": "five_hour", "used_percent": 100, "resets_at": resetsAt.Format(time.RFC3339), "window_minutes": 300}}})
	}
	write(t, f.limits, limits+carryOnLine("turn.ended", 3, 1, ended, map[string]any{"reason": "error", "error": class}), 0o600)
	body := fmt.Sprintf("version: 1\nloop:\n  name: example-observed\n  state_dir: observed-state\n  adapter: sessionpipe\n  sessionpipe: {session: %q, events_file: %s, limits_file: %s}\n  progress: {repositories: [%s]}\n", "claude-code:"+observedOwnSession, events, f.limits, f.repo)
	if routes {
		body += fmt.Sprintf("  lane_routes:\n    - id: lane-docs\n      adapter: claude\n      claude: {workdir: %s, cli: %s}\n", f.repo, claude)
	}
	write(t, f.cfg, body, 0o600)
	prevPerson, prevAdmit := lanesEnableByPerson, lanesAdmitted
	t.Cleanup(func() { lanesEnableByPerson, lanesAdmitted = prevPerson, prevAdmit })
	lanesAdmitted = func() (bool, string) { return true, "admitted" }
	lanesEnableByPerson = func() bool { return true }
	if enableLanes {
		if out := f.must("lanes", "enable", "-c", f.cfg, "--max-active", "1", "--max-per-day", "4", "--yes"); !strings.Contains(out, f.brief) {
			t.Fatalf("the review does not say where the brief goes:\n%s", out)
		}
	}
	f.must("enable", "-c", f.cfg)
	f.must("tick", "-c", f.cfg)
	return f
}

func TestCarryOnCommandStartsALane(t *testing.T) {
	reset := time.Now().UTC().Add(3 * time.Hour).Truncate(time.Second)
	f := newCarryOnFixture(t, "rate_limit", reset, true, true)
	now := time.Now()
	st := f.status(now)
	s := st.CarryOn
	if s == nil || s.State != carryOnReady || s.ResetsAt == nil || !s.ResetsAt.Equal(reset) || s.Route != "lane-docs" || s.Brief != f.brief || s.BriefChangedAt != nil {
		t.Fatalf("step %+v, last check %+v", s, st.State.LastCheck)
	}
	next := statusNextStep(st)
	for _, want := range []string{"resets at " + reset.Format(time.RFC3339), "not written yet", s.Command} {
		if !strings.Contains(next, want) {
			t.Errorf("the next step lacks %q: %s", want, next)
		}
	}
	if _, doctor := f.run("doctor", "-c", f.cfg, "--offline"); !strings.Contains(doctor, s.Text) || !strings.Contains(doctor, s.Command) {
		t.Errorf("doctor does not show the step:\n%s", doctor)
	}
	in := studioHistoryInput("1", "example-loop", nil)
	in.Status = &st
	for _, identifiers := range []bool{false, true} {
		l := studioHistoryServed(t, buildDockReport([]dockInput{in}, now, 15*time.Second, 30*time.Minute, identifiers, true, 0, true)).Loops[0]
		var got studioCarryOn
		if err := json.Unmarshal(l["carryOn"], &got); err != nil {
			t.Fatal(err)
		}
		if got.State != carryOnReady || got.Text != s.Text || got.HasBrief || (got.Command == s.Command) != identifiers {
			t.Errorf("identifiers %v: %+v", identifiers, got)
		}
		if !identifiers && (strings.Contains(string(l["carryOn"]), f.repo) || strings.Contains(string(l["carryOn"]), "lane-docs")) {
			t.Errorf("names shown without identifiers: %s", l["carryOn"])
		}
	}
	report, err := cloudSnapshotJSON(buildDockReport([]dockInput{in}, now, 15*time.Second, 30*time.Minute, false, true, 0, true))
	if err != nil || strings.Contains(string(report), "carry-on") {
		t.Errorf("the cloud report carries the step: %v", err)
	}

	write(t, f.brief, "Fictional brief: update the example docs page.\n", 0o600)
	s = f.status(now).CarryOn
	if s == nil || s.BriefChangedAt == nil {
		t.Fatalf("a written brief is not noticed: %+v", s)
	}
	split, err := exec.Command("/bin/sh", "-c", `set -- `+s.Command+`; shift; for a; do printf '%s\n' "$a"; done`).Output()
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Split(strings.TrimSuffix(string(split), "\n"), "\n")
	if code, out := f.run(args...); code != exitOK || !strings.Contains(out, "lane carry-on-1 running on route lane-docs, branch lt/carry-on-1") {
		t.Fatalf("the printed command %q: %d %s", s.Command, code, out)
	}
	if again := f.status(now).CarryOn; again != nil {
		t.Errorf("the step shows while its lane runs: %+v", again)
	}
	waitUntil(t, "the lane's turn to start", func() bool { _, err := os.Stat(filepath.Join(f.fake, "lane-pwd")); return err == nil })
	write(t, filepath.Join(f.fake, "release"), "", 0o600)
	waitUntil(t, "the lane to settle", func() bool {
		f.must("tick", "-c", f.cfg)
		lanes, _, err := nativelane.Load(f.stateDir)
		return err == nil && len(lanes.Lanes) == 1 && lanes.Lanes[0].Finished()
	})
	if s := f.status(time.Now()).CarryOn; s == nil || !strings.Contains(s.Command, "--id carry-on-2 ") {
		t.Errorf("after the first lane ended: %+v", s)
	}
}

func TestCarryOnShowsOnlyAtAKnownLimit(t *testing.T) {
	later := time.Now().UTC().Add(3 * time.Hour).Truncate(time.Second)
	for _, tc := range []struct {
		name, class string
		reset       time.Time
		routes, on  bool
		want        string
	}{
		{"no known reset", "rate_limit", time.Time{}, true, true, carryOnReady},
		{"lanes not enabled", "rate_limit", later, true, false, carryOnNeedsSetup},
		{"no lane route", "rate_limit", later, false, false, carryOnNeedsSetup},
		{"login failed", "authentication_failed", later, true, true, ""},
		{"unknown error", "something_new", time.Time{}, true, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newCarryOnFixture(t, tc.class, tc.reset, tc.routes, tc.on).status(time.Now()).CarryOn
			if tc.want == "" {
				if s != nil {
					t.Fatalf("shown: %+v", s)
				}
				return
			}
			if s == nil || s.State != tc.want || (s.Command != "") != (tc.want == carryOnReady) || (s.ResetsAt == nil) != tc.reset.IsZero() || strings.Contains(s.Text, "no known reset time") != tc.reset.IsZero() {
				t.Fatalf("step %+v", s)
			}
		})
	}
}

func TestCarryOnConditionsEachHideTheStep(t *testing.T) {
	reset := time.Now().UTC().Add(3 * time.Hour).Truncate(time.Second)
	f := newCarryOnFixture(t, "rate_limit", reset, true, true)
	cfg, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctl, err := control.Load(f.stateDir)
	if err != nil {
		t.Fatal(err)
	}
	st, err := state.Load(f.stateDir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	lanesFile := filepath.Join(nativelane.Dir(f.stateDir), "lanes.json")
	saved, err := os.ReadFile(lanesFile)
	if err != nil {
		t.Fatal(err)
	}
	lane := func(state string) func(*testing.T) {
		return func(t *testing.T) {
			var file nativelane.File
			if err := json.Unmarshal(saved, &file); err != nil {
				t.Fatal(err)
			}
			file.Lanes = []nativelane.Lane{{ID: "docs", Loop: "example-observed", Route: "lane-docs", State: state}}
			b, err := json.Marshal(file)
			if err != nil {
				t.Fatal(err)
			}
			write(t, lanesFile, string(b), 0o600)
		}
	}
	for _, tc := range []struct {
		name     string
		shown    bool
		now      time.Time
		control  func(*control.File)
		observed func(*incident.Record)
		files    func(*testing.T)
	}{
		{name: "all four hold", shown: true},
		{name: "not enabled", control: func(c *control.File) { c.Enabled = false }},
		{name: "stopped", control: func(c *control.File) { c.Stop = true }},
		{name: "paused", control: func(c *control.File) { c.Paused = true }},
		{name: "held", control: func(c *control.File) { c.AwaitingUser = true }},
		{name: "completed", control: func(c *control.File) { c.Completed = true }},
		{name: "superseded", control: func(c *control.File) { c.SupersededBy = "example-next" }},
		{name: "refused", observed: func(r *incident.Record) { r.Observation.ErrorClass = "refused" }},
		{name: "restricted", observed: func(r *incident.Record) { r.Observation.ErrorClass = "restricted" }},
		{name: "unknown class", observed: func(r *incident.Record) { r.Observation.ErrorClass = "unknown" }},
		{name: "working again", observed: func(r *incident.Record) { r.Observation.State, r.Observation.ErrorClass = "active", "none" }},
		{name: "another check's record", observed: func(r *incident.Record) { r.CheckStartedAt = r.CheckStartedAt.Add(-time.Minute) }},
		{name: "an old check", now: now.Add(2 * time.Hour)},
		{name: "the window has reset", now: reset.Add(time.Second)},
		{name: "a running lane", files: lane(nativelane.Running)},
		{name: "an unknown lane", files: lane(nativelane.Unknown)},
		{name: "a finished lane", shown: true, files: lane(nativelane.Settled)},
		{name: "unreadable lanes", files: func(t *testing.T) { write(t, lanesFile, "{", 0o600) }},
		{name: "a requested lane", files: func(t *testing.T) {
			if err := nativelane.EnsureRequestsDir(f.stateDir); err != nil {
				t.Fatal(err)
			}
			request := filepath.Join(nativelane.RequestsDir(f.stateDir), "docs.json")
			write(t, request, "{}", 0o600)
			t.Cleanup(func() { os.Remove(request) })
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			write(t, lanesFile, string(saved), 0o600)
			journal, err := incident.Load(f.stateDir)
			if err != nil {
				t.Fatal(err)
			}
			c, at, stale := ctl, now, time.Hour
			if tc.control != nil {
				tc.control(&c)
			}
			if tc.observed != nil {
				tc.observed(&journal.Records[len(journal.Records)-1])
			}
			if tc.files != nil {
				tc.files(t)
			}
			if !tc.now.IsZero() {
				at = tc.now
			}
			if tc.name == "the window has reset" {
				stale = 24 * time.Hour
			}
			if s := carryOnOf(cfg, c, st, &journal, at, stale); (s != nil) != tc.shown {
				t.Fatalf("shown %v, want %v: %+v", s != nil, tc.shown, s)
			}
		})
	}
}
