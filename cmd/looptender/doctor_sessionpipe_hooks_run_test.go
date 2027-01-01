package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

func TestDoctorNoticesCodexHooksThatDoNotRun(t *testing.T) {
	line := func(harness, kind string, seq int) string {
		return fmt.Sprintf(`{"protocol":1,"type":%q,"time":"2026-01-01T12:0%d:00Z","tier":0,"harness":{"name":%q},"session":{"id":"fictional-example","seq":%d},"data":{"reason":"stop"}}`+"\n", kind, seq, harness, seq)
	}
	for _, c := range []struct {
		name, harness string
		kinds         []string
		want          string
		next          bool
	}{
		{"turn ends alone", "codex", []string{"turn.ended", "turn.ended"}, "warning", true},
		{"hooks run", "codex", []string{"turn.started", "turn.ended", "turn.started", "turn.ended"}, "ok", false},
		{"one bare end", "codex", []string{"turn.ended"}, "unavailable", false},
		{"only Codex asks for trust", "claude-code", []string{"turn.ended", "turn.ended"}, "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "events.jsonl")
			var text strings.Builder
			for i, k := range c.kinds {
				text.WriteString(line(c.harness, k, i))
			}
			if err := os.WriteFile(file, []byte(text.String()), 0o600); err != nil {
				t.Fatal(err)
			}
			status := strings.Replace(sessionpipeStatusJSON("file:"+file, 0, "null", "null", "current"), `"claude-code":`, fmt.Sprintf("%q:", c.harness), 1)
			got := doctorSessionpipeChecks(t, &config.Sessionpipe{CLI: os.Args[0], Session: c.harness + ":fictional-example", EventsFile: file}, false, &fakeSessionpipe{version: "0.22.1", status: status})
			check := got["agent.primary.hooks_run"]
			if check.Status != c.want {
				t.Fatalf("hooks_run is %q (%s), want %q", check.Status, check.Message, c.want)
			}
			if named := strings.Contains(got["agent.primary.next"].Message, "hooks_run"); named != c.next {
				t.Errorf("next says %q", got["agent.primary.next"].Message)
			}
			if c.want == "warning" && !strings.Contains(check.Fix, "/hooks") {
				t.Errorf("the fix does not say where to trust them: %q", check.Fix)
			}
		})
	}
}
