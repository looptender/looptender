package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/wakehint"
)

func TestEarlyChecksStopAtTheBoundAndStatusSaysSo(t *testing.T) {
	for _, tc := range []struct {
		name, count string
		wakes       bool
		line        string
	}{
		{"no count yet", "", true, ""},
		{"below the bound", `{"version":1,"facts":"same","unchanged":4}`, true, ""},
		{"at the bound", `{"version":1,"facts":"same","unchanged":5}`, false, "early checks: off; 5 turns in a row were short and changed nothing looptender can see, so the daemon checks every 5m0s until a longer turn or a change\n"},
		{"a count that cannot be read", "{", false, "early checks: off; their count (early-checks.json) cannot be read, so the daemon checks every 5m0s until the next idle wake replaces it\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, now := t.TempDir(), time.Now().UTC()
			if err := control.Save(dir, control.File{Enabled: true}); err != nil {
				t.Fatal(err)
			}
			if _, err := wakehint.Record(dir, wakehint.Hint{Source: wakehint.SourceHeadlessExit, EventID: "headless-exit:example", ReceivedAt: now}, wakehint.Policy{}, now); err != nil {
				t.Fatal(err)
			}
			if tc.count != "" {
				if err := os.WriteFile(filepath.Join(dir, state.EarlyChecksFileName), []byte(tc.count), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if got := newDaemonWakeHintPoller(dir, nil).check(now); got != tc.wakes {
				t.Fatalf("woke %v", got)
			}
			if f, err := wakehint.Load(dir); err != nil || f.Pending == tc.wakes {
				t.Fatalf("hint %+v %v", f, err)
			}
			var b strings.Builder
			printEarlyChecks(&b, describeEarlyChecks(dir, 5*time.Minute))
			if b.String() != tc.line {
				t.Fatalf("status %q", b.String())
			}
		})
	}
}
