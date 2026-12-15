package main

import (
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/projectnames"
	"github.com/looptender/looptender/internal/report"
	"github.com/looptender/looptender/internal/telegram"
)

func TestAKeptSpellingNamesTheCoordinatorButNeverItsLoopOrReports(t *testing.T) {
	x := newCoordinatorLaunchTest(t)
	dir, _ := projectNamesDir()
	if err := projectnames.Set(dir, x.project, "Examplecoral", time.Now()); err != nil {
		t.Fatal(err)
	}
	rep := x.prepare(t, x.request())
	if rep.Preview == nil {
		t.Fatalf("no preview: %+v", rep.Result)
	}
	p := rep.Preview
	if !strings.Contains(p.Name, "Examplecoral") || !strings.Contains(p.FirstMessage, "Examplecoral") {
		t.Fatalf("the spelling is missing from the name or first message:\n%s\n%s", p.Name, p.FirstMessage)
	}
	kept := func(where, s string) {
		t.Helper()
		if strings.Contains(strings.ToLower(s), "examplecoral") {
			t.Fatalf("the kept spelling reached %s:\n%s", where, s)
		}
	}
	kept("the loop ID", p.Loop)
	if p.Loop != "example-app-coordinator" {
		t.Fatalf("loop ID %q is not the folder-based one", p.Loop)
	}

	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	ev := report.Event{Type: "hold", Loop: p.Loop, Text: p.Loop + ": held for a person.", At: now, Data: map[string]any{"cause": "example"}}
	formats := []struct {
		name string
		cfg  config.Report
		env  map[string]string
	}{
		{"standard webhook", config.Report{Scheme: "standard-webhooks", URLEnv: "EXAMPLE_URL", SecretEnv: "EXAMPLE_SECRET"}, map[string]string{"EXAMPLE_URL": "https://hooks.example.com/looptender", "EXAMPLE_SECRET": "whsec_ZXhhbXBsZS1zZWNyZXQ="}},
		{"text", config.Report{Format: "text", Scheme: "bearer", URLEnv: "EXAMPLE_URL", SecretEnv: "EXAMPLE_SECRET"}, map[string]string{"EXAMPLE_URL": "https://hooks.example.com/looptender", "EXAMPLE_SECRET": "example-secret"}},
		{"discord", config.Report{Format: "discord", Scheme: "discord-webhook", URLEnv: "EXAMPLE_URL"}, map[string]string{"EXAMPLE_URL": "https://discord.com/api/webhooks/123456789012345678/example-token"}},
		{"slack", config.Report{Format: "slack", Scheme: "slack-webhook", URLEnv: "EXAMPLE_URL"}, map[string]string{"EXAMPLE_URL": "https://hooks.slack.com/services/T00000000/B00000000/example"}},
		{"ntfy", config.Report{Format: "ntfy", Scheme: "bearer", URLEnv: "EXAMPLE_URL", SecretEnv: "EXAMPLE_SECRET"}, map[string]string{"EXAMPLE_URL": "https://ntfy.example.com/example-topic", "EXAMPLE_SECRET": "example-secret"}},
		{"pushover", config.Report{Format: "pushover", Scheme: "pushover", SecretEnv: "EXAMPLE_SECRET", UserEnv: "EXAMPLE_USER"}, map[string]string{"EXAMPLE_SECRET": strings.Repeat("a", 30), "EXAMPLE_USER": strings.Repeat("b", 30)}},
		{"sessionpipe", config.Report{Format: "sessionpipe", Scheme: "bearer", URLEnv: "EXAMPLE_URL", SecretEnv: "EXAMPLE_SECRET"}, map[string]string{"EXAMPLE_URL": "https://sessionpipe.example.com", "EXAMPLE_SECRET": "example-secret"}},
	}
	for _, f := range formats {
		for k, v := range f.env {
			t.Setenv(k, v)
		}
		f.cfg.Source = "example-device"
		w, err := report.New(f.cfg)
		if err != nil {
			t.Fatalf("%s: %v", f.name, err)
		}
		b, err := w.Body(ev)
		if err != nil {
			t.Fatalf("%s body: %v", f.name, err)
		}
		if f.name != "sessionpipe" && !strings.Contains(string(b), "example-app") {
			t.Fatalf("%s does not name the loop:\n%s", f.name, b)
		}
		kept(f.name, string(b))
	}
	kept("a Telegram alert", telegram.FormatAlert(telegram.AlertSummary{Device: "example-device", Loop: p.Loop, Event: "hold", Summary: ev.Text, At: now}))
	status, _ := telegram.FormatStatusMessage("example-device", []telegram.LoopStatusItem{{RegistrationID: "reg-example", Loop: p.Loop}}, now)
	kept("Telegram status", status)
}

func TestASecondCoordinatorSharesOneNumberAcrossItsNameAndID(t *testing.T) {
	x := newCoordinatorLaunchTest(t)
	dir, _ := projectNamesDir()
	if err := projectnames.Set(dir, x.project, "Examplecoral", time.Now()); err != nil {
		t.Fatal(err)
	}
	first := x.prepare(t, x.request())
	if first.Preview == nil || first.Preview.Name != "Examplecoral · Coordinator (Claude Code)" || first.Preview.Loop != "example-app-coordinator" {
		t.Fatalf("first: %+v %+v", first.Preview, first.Result)
	}
	if res := x.confirm(t, first.Preview.Form); res.Result == nil || res.Result.Outcome != "done" {
		t.Fatalf("first: %+v", res.Result)
	}
	second := func(t *testing.T, name, loop string) {
		t.Helper()
		x.handler.changes.reader.forget()
		req := x.request()
		req.Slice = "The fictional docs site."
		rep := x.prepare(t, req)
		if rep.Preview == nil || rep.Preview.Name != name || rep.Preview.Loop != loop {
			t.Fatalf("second: %+v %+v", rep.Preview, rep.Result)
		}
	}
	second(t, "Examplecoral · Coordinator 2 (Claude Code)", "example-app-coordinator-2")
	if err := projectnames.Set(dir, x.project, "Example Coral", time.Now()); err != nil {
		t.Fatal(err)
	}
	second(t, "Example Coral · Coordinator 2 (Claude Code)", "example-app-coordinator-2")
	if _, err := projectnames.Forget(dir, x.project); err != nil {
		t.Fatal(err)
	}
	second(t, "Example App · Coordinator 2 (Claude Code)", "example-app-coordinator-2")
}
