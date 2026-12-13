package schedule

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

var dailyUTC = Trigger{Kind: KindCron, Cron: "30 6 * * *", Timezone: "UTC"}

func (f *fixture) projects(t *testing.T) map[string]string {
	t.Helper()
	known := map[string]string{"example-project": filepath.Join(t.TempDir(), "example-project", "memory")}
	old := Projects
	Projects = func(slug string) (Project, error) {
		dir, ok := known[slug]
		if !ok {
			return Project{}, errors.New("not a registered Cortex project")
		}
		return Project{Slug: slug, MemoryDir: dir}, nil
	}
	t.Cleanup(func() { Projects = old })
	return known
}

func (f *fixture) addCommand(slug string, cost float64, tr Trigger) Schedule {
	f.t.Helper()
	s, err := New(Draft{Name: "Example sweep", Command: CommandCortexAuditTurns, Slug: slug, MaxCostUSD: cost, Trigger: tr}, f.now, f.lookup)
	if err != nil {
		f.t.Fatal(err)
	}
	if err := f.st.Add(s); err != nil {
		f.t.Fatal(err)
	}
	return s
}

func TestCommandScheduleRunsTheFixedAuditCommand(t *testing.T) {
	f := newFixture(t)
	f.projects(t)
	s := f.addCommand("example-project", 0, dailyUTC)
	if s.Enabled() || s.JobKind != JobCommand || s.MaxCostUSD != 0.50 || s.Route != "" || s.PromptFile != "" || s.Workdir != "" {
		t.Fatalf("command schedule %+v", s)
	}
	if err := f.st.Enable(s.ID, s.Revision, f.now, f.lookup); err != nil {
		t.Fatal(err)
	}
	r := &fakeRunner{result: ok0()}
	f.now = utc("2026-12-08T06:30:20Z")
	f.pass(r)
	if len(r.jobs) != 1 {
		t.Fatalf("jobs %d", len(r.jobs))
	}
	j := r.jobs[0]
	want := []string{"cortex", "audit", "turns", "--since", "24h", "--slug", "example-project", "--max-cost-usd", "0.5", "--json"}
	if !slices.Equal(j.Command, want) || j.Prompt != nil || j.Route != (Route{}) || j.Workdir != "" || j.Timeout != 30*time.Minute {
		t.Fatalf("job %+v", j)
	}
	if got := f.state(s.ID + "@20261208T0630Z"); got != "succeeded/" {
		t.Fatalf("state %s", got)
	}
}

func TestCommandScheduleCostCapIsBoundedAndPassed(t *testing.T) {
	f := newFixture(t)
	f.projects(t)
	for _, bad := range []float64{0, -1, 5.01, math.NaN(), math.Inf(1)} {
		if err := CheckMaxCost(bad); err == nil {
			t.Errorf("cost cap %v accepted", bad)
		}
	}
	if err := CheckMaxCost(5.00); err != nil {
		t.Errorf("the hard maximum was refused: %v", err)
	}
	if _, err := New(Draft{Name: "Example sweep", Command: CommandCortexAuditTurns, Slug: "example-project", MaxCostUSD: 5.5, Trigger: dailyUTC}, f.now, f.lookup); err == nil {
		t.Fatal("a cost cap above the hard maximum was saved")
	}
	s := f.addCommand("example-project", 1.25, dailyUTC)
	res, err := s.Resolve(f.lookup)
	if err != nil {
		t.Fatal(err)
	}
	if i := slices.Index(res.Command, "--max-cost-usd"); i < 0 || res.Command[i+1] != "1.25" {
		t.Fatalf("command %v", res.Command)
	}
	edited := f.load().Schedules[0]
	edited.MaxCostUSD = 50
	if _, err := edited.Resolve(f.lookup); err == nil {
		t.Fatal("a cost cap edited into the store above the hard maximum resolved")
	}
}

func TestCommandScheduleDefinitionIsClosed(t *testing.T) {
	f := newFixture(t)
	f.projects(t)
	cases := map[string]Draft{
		"unknown command": {Command: "shell", Slug: "example-project", Trigger: dailyUTC},
		"unregistered":    {Command: CommandCortexAuditTurns, Slug: "example-other", Trigger: dailyUTC},
		"bad slug":        {Command: CommandCortexAuditTurns, Slug: "../example", Trigger: dailyUTC},
		"every six hours": {Command: CommandCortexAuditTurns, Slug: "example-project", Trigger: Trigger{Kind: KindCron, Cron: "0 */6 * * *", Timezone: "UTC"}},
		"weekdays":        {Command: CommandCortexAuditTurns, Slug: "example-project", Trigger: Trigger{Kind: KindCron, Cron: "0 6 * * 1-5", Timezone: "UTC"}},
		"two hours":       {Command: CommandCortexAuditTurns, Slug: "example-project", Trigger: Trigger{Kind: KindCron, Cron: "0 6,18 * * *", Timezone: "UTC"}},
		"interval 12h":    {Command: CommandCortexAuditTurns, Slug: "example-project", Trigger: Trigger{Kind: KindEvery, Every: "12h"}},
		"interval 48h":    {Command: CommandCortexAuditTurns, Slug: "example-project", Trigger: Trigger{Kind: KindEvery, Every: "48h"}},
		"long timeout":    {Command: CommandCortexAuditTurns, Slug: "example-project", Trigger: dailyUTC, Timeout: "31m"},
		"with a route":    {Command: CommandCortexAuditTurns, Slug: "example-project", Trigger: dailyUTC, Route: "example-large", PromptFile: f.prompt, Workdir: filepath.Dir(f.prompt)},
	}
	for name, d := range cases {
		d.Name = "Example sweep"
		if _, err := New(d, f.now, f.lookup); err == nil {
			t.Errorf("%s: saved", name)
		}
	}
	for _, tr := range []Trigger{dailyUTC, {Kind: KindEvery, Every: "24h"}, {Kind: KindCron, Cron: "05 23 * * *", Timezone: "Europe/Berlin"}} {
		if _, err := New(Draft{Name: "Example sweep", Command: CommandCortexAuditTurns, Slug: "example-project", Trigger: tr}, f.now, f.lookup); err != nil {
			t.Errorf("daily trigger %+v refused: %v", tr, err)
		}
	}
	agent := f.add(hourlyUTC)
	agent.Slug = "example-project"
	if _, err := agent.Resolve(f.lookup); err == nil {
		t.Fatal("an agent schedule carrying a slug resolved")
	}
	agent.Slug, agent.JobKind = "", "shell"
	if _, err := agent.Resolve(f.lookup); err == nil {
		t.Fatal("an unknown job kind resolved")
	}
}

func TestOneSweepScheduleAProject(t *testing.T) {
	f := newFixture(t)
	known := f.projects(t)
	known["example-second"] = filepath.Join(t.TempDir(), "memory")
	f.addCommand("example-project", 0, dailyUTC)
	s, err := New(Draft{Name: "Example sweep again", Command: CommandCortexAuditTurns, Slug: "example-project", Trigger: Trigger{Kind: KindEvery, Every: "24h"}}, f.now, f.lookup)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.st.Add(s); err == nil || !strings.Contains(err.Error(), "a project has one") {
		t.Fatalf("a second sweep for the project was saved: %v", err)
	}
	f.addCommand("example-second", 0, dailyUTC)
	f.add(hourlyUTC)
	f.add(hourlyUTC)
}

func TestCommandRevisionBindsTheProjectMemoryDirectory(t *testing.T) {
	f := newFixture(t)
	known := f.projects(t)
	s := f.addCommand("example-project", 0, dailyUTC)
	if err := f.st.Enable(s.ID, s.Revision, f.now, f.lookup); err != nil {
		t.Fatal(err)
	}
	known["example-project"] = "/private/example/elsewhere/memory"
	r := &fakeRunner{result: ok0()}
	f.now = utc("2026-12-08T06:30:20Z")
	f.pass(r)
	if len(r.jobs) != 0 || f.state(s.ID+"@20261208T0630Z") != "skipped/revision_changed" {
		t.Fatalf("a re-pointed project ran: jobs %d state %s", len(r.jobs), f.state(s.ID+"@20261208T0630Z"))
	}
	if _, err := f.st.RunNow(s.ID, s.Revision, "", f.now, f.lookup); err == nil {
		t.Fatal("run-now accepted the reviewed revision after the project moved")
	}
}

func TestCommandPartialUnknownAndTimeout(t *testing.T) {
	z := 0
	cases := []struct {
		name   string
		result Result
		want   string
		holds  bool
	}{
		{"stopped at the cost cap", Result{Started: true, ExitCode: &z, Completed: true, Partial: true}, "succeeded/stopped_at_cost_cap", false},
		{"executor stopped", Result{Started: true, Stopped: true}, "unknown/stopped_by_executor", true},
		{"timeout", Result{Started: true, TimedOut: true}, "failed/timeout", false},
		{"exit code", Result{Started: true, ExitCode: func() *int { n := 1; return &n }()}, "failed/exit_nonzero", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			f.projects(t)
			s := f.addCommand("example-project", 0, dailyUTC)
			if err := f.st.Enable(s.ID, s.Revision, f.now, f.lookup); err != nil {
				t.Fatal(err)
			}
			r := &fakeRunner{result: tc.result}
			f.now = utc("2026-12-08T06:30:20Z")
			f.pass(r)
			if got := f.state(s.ID + "@20261208T0630Z"); got != tc.want {
				t.Fatalf("state %s", got)
			}
			f.now = utc("2026-12-09T06:30:20Z")
			f.pass(r)
			next := f.state(s.ID + "@20261209T0630Z")
			if tc.holds && (next != "skipped/unknown_outcome" || len(r.jobs) != 1) {
				t.Fatalf("an unknown outcome did not hold: next %s jobs %d", next, len(r.jobs))
			}
			if !tc.holds && len(r.jobs) != 2 {
				t.Fatalf("a settled outcome held: next %s jobs %d", next, len(r.jobs))
			}
		})
	}
}

func TestDisableWinsOverARequestedRun(t *testing.T) {
	for _, disable := range []bool{true, false} {
		f := newFixture(t)
		f.projects(t)
		s := f.addCommand("example-project", 0, dailyUTC)
		occ, err := f.st.RunNow(s.ID, s.Revision, "example-key", f.now, f.lookup)
		if err != nil {
			t.Fatal(err)
		}
		if disable {
			if err := f.st.Disable(s.ID); err != nil {
				t.Fatal(err)
			}
		}
		r := &fakeRunner{result: ok0()}
		f.pass(r)
		switch {
		case disable && (len(r.jobs) != 0 || f.state(occ) != "skipped/disabled"):
			t.Fatalf("a run requested before disable ran: jobs %d state %s", len(r.jobs), f.state(occ))
		case !disable && len(r.jobs) != 1:
			t.Fatalf("control: the requested run did not run: %s", f.state(occ))
		}
	}
}

func TestOlderBuildNeverRunsACommandSchedule(t *testing.T) {
	f := newFixture(t)
	f.projects(t)
	s := f.addCommand("example-project", 0, dailyUTC)
	if err := f.st.Enable(s.ID, s.Revision, f.now, f.lookup); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(f.st.Path())
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	for _, sch := range doc["schedules"].([]any) {
		m := sch.(map[string]any)
		for _, k := range []string{"job_kind", "command", "slug", "max_cost_usd"} {
			delete(m, k)
		}
	}
	stripped, _ := json.Marshal(doc)
	if err := os.WriteFile(f.st.Path(), stripped, 0o600); err != nil {
		t.Fatal(err)
	}
	r := &fakeRunner{result: ok0()}
	f.now = utc("2026-12-08T06:30:20Z")
	f.pass(r)
	if len(r.jobs) != 0 || f.state(s.ID+"@20261208T0630Z") != "skipped/revision_changed" {
		t.Fatalf("a schedule stripped of its command ran: jobs %d state %s", len(r.jobs), f.state(s.ID+"@20261208T0630Z"))
	}
}

func TestAgentRevisionIsUnchanged(t *testing.T) {
	s := Schedule{Name: "Example digest", PromptFile: "/private/example/prompt.md", Workdir: "/private/example", Missed: MissedCoalesce, Timeout: "30m0s", Trigger: hourlyUTC}
	r := Route{ID: "example-large", Provider: "claude-code", Model: "example-large", AccountDir: "/private/example/account"}
	if got := revisionOf(s, strings.Repeat("a", 64), r); got != "r5a2b94d138cdcb2f" {
		t.Fatalf("agent revision %s; existing enabled schedules would stop", got)
	}
}

func TestReadCommandResult(t *testing.T) {
	cases := []struct {
		name              string
		code              int
		out               string
		completed, partal bool
	}{
		{"complete", 0, `{"summary":{"stoppedAtCap":false},"findings":[]}`, true, false},
		{"partial", 0, `{"summary":{"stoppedAtCap":true},"findings":[]}` + "\n", true, true},
		{"exit wins", 1, `{"summary":{"stoppedAtCap":false}}`, false, false},
		{"prose", 0, "turn audit since …: scanned 3 turns", false, false},
		{"no summary", 0, `{"findings":[]}`, false, false},
	}
	for _, tc := range cases {
		c, p := readCommandResult(tc.code, []byte(tc.out))
		if c != tc.completed || p != tc.partal {
			t.Errorf("%s: completed %v partial %v", tc.name, c, p)
		}
	}
}
