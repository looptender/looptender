//go:build !windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAStatusCommandThatCannotTellIsCountedAndReportedOnce(t *testing.T) {
	for name, tc := range map[string]struct{ script, timeout, outcome, doctor string }{
		"broken JSON":   {"echo not-json", "20s", "failed", "recorded checks in a row failed"},
		"times out":     {"exec sleep 5", "200ms", "failed", "recorded checks in a row failed"},
		"state unknown": {`echo '{"state":"unknown"}'`, "20s", "succeeded", "read the agent's state as unknown"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			script := filepath.Join(f.dir, "status.sh")
			write(t, script, "#!/bin/sh\n"+tc.script+"\n", 0o700)
			write(t, f.cfg, fmt.Sprintf(`version: 1
loop:
  name: example-loop
  state_dir: state
  adapter: process
  process:
    status_command: [%[1]q]
    resume_command: [%[1]q]
    timeout: %[2]s
  network: {check: "off"}
  prompt: Continue the fictional task.
  report: {events: [error, recovered]}
`, script, tc.timeout), 0o600)
			f.run("enable")
			start := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
			tick := func(m int) map[string]any {
				t.Helper()
				code, out, errs := f.run("tick", "--now", start.Add(time.Duration(m)*time.Minute).Format(time.RFC3339))
				if code != exitOK {
					t.Fatalf("exit %d: %s", code, errs)
				}
				return tickResult(t, out)
			}
			for m := 0; m <= 30; m += 5 {
				if r := tick(m); r["outcome"] != tc.outcome || r["action"] != "none" {
					t.Fatalf("+%dm: %v", m, r)
				}
			}
			if got := f.hooks.types(); got != "keepgoing.error" {
				t.Fatalf("reports %q", got)
			}
			_, status, _ := f.run("status")
			if !strings.Contains(status, "failed checks: 7 in a row since ") {
				t.Fatalf("status:\n%s", status)
			}
			_, doctor, _ := f.run("doctor", "--json")
			if !strings.Contains(doctor, tc.doctor) {
				t.Fatalf("doctor:\n%s", doctor)
			}
			cfg, err := os.ReadFile(f.cfg)
			if err != nil {
				t.Fatal(err)
			}
			write(t, f.cfg, strings.Replace(string(cfg), "timeout: 200ms", "timeout: 20s", 1), 0o600)
			write(t, script, "#!/bin/sh\necho '{\"state\":\"active\"}'\n", 0o700)
			tick(35)
			if got := f.hooks.types(); got != "keepgoing.error,keepgoing.recovered" {
				t.Fatalf("reports after recovery %q", got)
			}
		})
	}
}
