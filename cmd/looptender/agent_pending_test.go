//go:build !windows

package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStatusAndDoctorShowHowLongAnAgentHasBeenPending(t *testing.T) {
	f := newFixture(t)
	script, resumed := filepath.Join(f.dir, "status.sh"), filepath.Join(f.dir, "resumed")
	write(t, script, "#!/bin/sh\necho '{\"state\":\"pending\"}'\n", 0o700)
	write(t, f.cfg, fmt.Sprintf(`version: 1
loop:
  name: example-loop
  state_dir: state
  adapter: process
  process:
    status_command: [%q]
    resume_command: [touch, %q]
  network: {check: "off"}
  prompt: Continue the fictional task.
  report: {events: [all]}
`, script, resumed), 0o600)
	f.run("enable")
	start := time.Now().UTC().Add(-4 * time.Hour).Truncate(time.Second)
	tick := func(m int) {
		t.Helper()
		code, out, errs := f.run("tick", "--now", start.Add(time.Duration(m)*time.Minute).Format(time.RFC3339))
		if code != exitOK || tickResult(t, out)["action"] != "none" {
			t.Fatalf("+%dm: exit %d: %s%s", m, code, out, errs)
		}
	}
	status := func() (string, *agentPendingOut) {
		t.Helper()
		_, text, _ := f.run("status")
		_, raw, _ := f.run("status", "--json")
		var out struct {
			AgentPending *agentPendingOut `json:"agentPending"`
		}
		if err := json.Unmarshal([]byte(raw), &out); err != nil {
			t.Fatal(err)
		}
		return text, out.AgentPending
	}
	doctor := func() string {
		t.Helper()
		_, out, _ := f.run("doctor", "--offline", "--json")
		return out
	}

	tick(0)
	if text, p := status(); strings.Contains(text, "\npending:") || p != nil {
		t.Fatalf("shown after one check: %+v\n%s", p, text)
	}
	for m := 5; m <= 115; m += 5 {
		tick(m)
	}
	if got := f.hooks.types(); got != "" {
		t.Fatalf("reported before two hours: %q", got)
	}
	if text, _ := status(); strings.Contains(text, "no finished turn:") {
		t.Fatalf("shown before two hours:\n%s", text)
	}
	for m := 120; m <= 175; m += 5 {
		tick(m)
	}
	if text, _ := status(); !strings.Contains(text, "no finished turn: since "+start.Format(time.RFC3339)+" (2h55m at the last check)") {
		t.Fatalf("status:\n%s", text)
	}
	since := start.Format(time.RFC3339)
	text, p := status()
	if !strings.Contains(text, "pending:   since "+since+" (2h55m at the last check, seen by 36 checks)") {
		t.Fatalf("status:\n%s", text)
	}
	if p == nil || !p.Since.Equal(start) || !p.LastAt.Equal(start.Add(175*time.Minute)) || p.Checks != 36 || p.Target != "primary" {
		t.Fatalf("%+v", p)
	}
	if out := doctor(); strings.Contains(out, "supervisor.agent_pending") {
		t.Fatalf("doctor warned before three hours:\n%s", out)
	}
	tick(180)
	if out := doctor(); !strings.Contains(out, "supervisor.agent_pending") || !strings.Contains(out, "has read pending since "+since+", 3h at the last check") {
		t.Fatalf("doctor:\n%s", out)
	}
	if got := f.hooks.types(); got != "keepgoing.error" {
		t.Fatalf("reports %q", got)
	}
	if exists(resumed) {
		t.Fatal("a pending agent was sent something")
	}

	write(t, filepath.Join(f.dir, "state", "agent-pending.json"), "{", 0o600)
	if _, p := status(); p != nil {
		t.Fatalf("%+v", p)
	}
	if out := doctor(); !strings.Contains(out, "since when is unavailable") {
		t.Fatalf("doctor:\n%s", out)
	}

	write(t, script, "#!/bin/sh\necho '{\"state\":\"active\"}'\n", 0o700)
	tick(185)
	if text, p := status(); strings.Contains(text, "\npending:") || p != nil || strings.Contains(doctor(), "supervisor.agent_pending") {
		t.Fatalf("still shown once active: %+v\n%s", p, text)
	}
}
