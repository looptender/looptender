package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

func TestALoopThatOnlyObservesIsNotSaidToSendAnything(t *testing.T) {
	for _, tc := range []struct {
		name, extra string
		sends       bool
	}{
		{"never woken", "", false},
		{"wake only", "    send: wake_only\n  prompt: Fictional task.\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			cfg := filepath.Join(dir, "looptender.yaml")
			body := "version: 1\nloop:\n  name: example-observed\n  state_dir: state\n  adapter: sessionpipe\n  sessionpipe:\n    session: " + spSession + "\n    events_file: events.jsonl\n" + tc.extra
			if err := os.WriteFile(cfg, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			command := func(args ...string) string {
				t.Helper()
				var out, errOut bytes.Buffer
				run(context.Background(), append(args, "-c", cfg), &out, &errOut)
				return out.String() + errOut.String()
			}
			for _, args := range [][]string{{"status"}, {"validate"}, {"context"}, {"doctor", "--offline"}} {
				out := command(args...)
				for _, claim := range []string{"automatic sends repeat", "sent exactly as written", "Task is configured inline", "this does not prove nothing was sent"} {
					if !tc.sends && strings.Contains(out, claim) {
						t.Errorf("%s says %q of a loop that sends nothing:\n%s", args[0], claim, out)
					}
				}
				if tc.sends && args[0] != "doctor" && !strings.Contains(out, config.UnboundedWarning) {
					t.Errorf("%s lost the warning for a loop that wakes its session:\n%s", args[0], out)
				}
				if !tc.sends && args[0] != "doctor" && !strings.Contains(out, config.ObservedBoundsNote) {
					t.Errorf("%s does not say why no limit is needed:\n%s", args[0], out)
				}
			}
			var st statusOut
			if err := json.Unmarshal([]byte(command("status", "--json")), &st); err != nil {
				t.Fatal(err)
			}
			if st.WorkBounds.Unbounded != tc.sends || (st.WakePolicy != nil) != tc.sends {
				t.Errorf("status --json: unbounded=%v wakePolicy=%+v, want both only for a loop that sends", st.WorkBounds.Unbounded, st.WakePolicy)
			}
			if out := command("doctor", "--offline"); tc.sends != strings.Contains(out, "wake_policy:") {
				t.Errorf("doctor's wake policy line, sends=%v:\n%s", tc.sends, out)
			}
			out := command("prompt-policy", "show")
			if !tc.sends && !strings.Contains(out, "it has no prompt and no wake policy") {
				t.Errorf("prompt-policy show: %s", out)
			}
		})
	}
}
