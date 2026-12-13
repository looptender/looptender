package main

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/daemoninfo"
)

func TestDoctorBillingPrefersTheDaemonsRecordedNames(t *testing.T) {
	claude := config.Agent{Adapter: "claude", Claude: &config.Claude{Workdir: "/example/work"}}
	recorded := func(names ...string) billingSource {
		return billingSourceFor(daemonStatus{State: "responsive", billingRecorded: true, inheritedBilling: names})
	}
	for _, tc := range []struct {
		name    string
		route   map[string]string
		doctor  map[string]string
		source  billingSource
		want    map[string]string
		message string
	}{
		{"shell key the daemon never saw", nil, map[string]string{"ANTHROPIC_API_KEY": billingStandIn}, recorded(), map[string]string{"agent.fallback-a.environment.anthropic_api_key": "ok"}, "did not inherit"},
		{"daemon key absent from the shell", nil, nil, recorded("ANTHROPIC_API_KEY"), map[string]string{"agent.fallback-a.environment.anthropic_api_key": "warning"}, "running supervisor inherited ANTHROPIC_API_KEY"},
		{"set in both the daemon and the shell", nil, map[string]string{"ANTHROPIC_API_KEY": billingStandIn}, recorded("ANTHROPIC_API_KEY"), map[string]string{"agent.fallback-a.environment.anthropic_api_key": "warning"}, "running supervisor inherited ANTHROPIC_API_KEY"},
		{"base url fallback says why", nil, map[string]string{"ANTHROPIC_BASE_URL": "https://gateway.example.com"}, billingSourceFor(daemonStatus{State: "not_recorded"}), map[string]string{"agent.fallback-a.environment.anthropic_base_url": "ok"}, "No running supervisor answered"},
		{"daemon base url", nil, nil, recorded("ANTHROPIC_BASE_URL"), map[string]string{"agent.fallback-a.environment.anthropic_base_url": "ok"}, "subscription is still used"},
		{"daemon set empty, shell empty", nil, nil, recorded(), map[string]string{}, ""},
		{"daemon codex key ignored on a claude route", nil, nil, recorded("CODEX_API_KEY"), map[string]string{}, ""},
		{"route env wins over the daemon", map[string]string{"ANTHROPIC_API_KEY": billingStandIn}, nil, recorded(), map[string]string{"agent.fallback-a.environment.anthropic_api_key": "warning"}, "route's env sets"},
		{"route env blanks the daemon's key", map[string]string{"ANTHROPIC_API_KEY": ""}, nil, recorded("ANTHROPIC_API_KEY"), map[string]string{}, ""},
		{"older daemon falls back and says so", nil, map[string]string{"ANTHROPIC_API_KEY": billingStandIn}, billingSourceFor(daemonStatus{State: "responsive"}), map[string]string{"agent.fallback-a.environment.anthropic_api_key": "warning"}, "build does not report"},
		{"offline falls back and says so", nil, map[string]string{"ANTHROPIC_API_KEY": billingStandIn}, billingSourceFor(daemonStatus{State: "skipped"}), map[string]string{"agent.fallback-a.environment.anthropic_api_key": "warning"}, "--offline"},
		{"no daemon falls back and says so", nil, map[string]string{"ANTHROPIC_API_KEY": billingStandIn}, billingSourceFor(daemonStatus{State: "unavailable", billingRecorded: true, inheritedBilling: []string{"ANTHROPIC_API_KEY"}}), map[string]string{"agent.fallback-a.environment.anthropic_api_key": "warning"}, "No running supervisor answered"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := claude
			a.Claude = &config.Claude{Workdir: "/example/work", Env: tc.route}
			r := doctorReport{}
			doctorBillingEnvironment(&r, "fallback-a", a, func(name string) (string, bool) {
				v, ok := tc.doctor[name]
				return v, ok
			}, tc.source)
			got := map[string]string{}
			for _, c := range r.Checks {
				got[c.ID] = c.Status
				if !strings.Contains(c.Message, tc.message) {
					t.Fatalf("check %s: %s", c.ID, c.Message)
				}
				if (c.Status == "warning") == (c.Fix == "") {
					t.Fatalf("check %s: status %q, fix %q", c.ID, c.Status, c.Fix)
				}
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("checks %v, want %v", got, tc.want)
			}
			if b, _ := json.Marshal(r); strings.Contains(string(b), billingStandIn) {
				t.Fatalf("report contains a value: %s", b)
			}
		})
	}
}

func TestDoctorReadsTheRunningDaemonsBillingNames(t *testing.T) {
	for _, tc := range []struct {
		name       string
		daemonHas  bool
		doctorHas  bool
		wantStatus string
		wantText   string
	}{
		{"set only where doctor runs", false, true, "ok", "did not inherit"},
		{"set only in the daemon", true, false, "warning", "running supervisor inherited"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDoctorFixture(t)
			delete(f.loop, "bb")
			f.loop["adapter"], f.loop["provider"] = "claude", "claude"
			f.loop["claude"] = map[string]any{"cli": f.executable, "workdir": f.root}
			f.save(t)
			if tc.daemonHas {
				t.Setenv("ANTHROPIC_API_KEY", billingStandIn)
			} else {
				t.Setenv("ANTHROPIC_API_KEY", "")
			}
			if err := os.MkdirAll(f.state, 0o700); err != nil {
				t.Fatal(err)
			}
			s, err := daemoninfo.Start(f.state, "example-build", false)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if tc.doctorHas {
				t.Setenv("ANTHROPIC_API_KEY", billingStandIn+"-doctor")
			} else {
				t.Setenv("ANTHROPIC_API_KEY", "")
			}
			_, r, out := f.run(t, func(context.Context, string, []string, map[string]string, string) ([]byte, error) {
				return nil, context.Canceled
			})
			if r.Daemon == nil || r.Daemon.State != "responsive" {
				t.Fatalf("daemon %+v", r.Daemon)
			}
			c := doctorCheckByID(t, r, "agent.primary.environment.anthropic_api_key")
			if c.Status != tc.wantStatus || !strings.Contains(c.Message, tc.wantText) {
				t.Fatalf("check %+v", c)
			}
			if strings.Contains(out, billingStandIn) {
				t.Fatal("doctor printed a value")
			}
		})
	}
}
