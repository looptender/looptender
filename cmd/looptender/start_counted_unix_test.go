//go:build unix

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
)

func TestPlainStartTellsARefusalReplyFromALostOne(t *testing.T) {
	cases := map[string]struct {
		script  string
		outcome string
		held    bool
		says    string
	}{
		"a reply that refuses": {
			script:  "#!/bin/sh\nprintf '%s\\n' '{\"code\":1,\"message\":\"start refused, nothing changed: a fictional refusal\"}'\n",
			outcome: coordinatorLaunchFailed,
			says:    "the loop is not held",
		},
		"no reply": {
			script:  "#!/bin/sh\nexit 0\n",
			outcome: coordinatorLaunchUncertain,
			held:    true,
			says:    "ended without a clear result. The loop is held for you",
		},
		"a reply that cannot be read": {
			script:  "#!/bin/sh\nprintf 'not a reply\\n'\n",
			outcome: coordinatorLaunchUncertain,
			held:    true,
			says:    "ended without a clear result. The loop is held for you",
		},
	}
	n := 0
	for name, c := range cases {
		n++
		t.Run(name, func(t *testing.T) {
			f := newPlainStartFixture(t, "example-plain-reply-"+string(rune('a'+n)))
			standIn := filepath.Join(t.TempDir(), "stand-in-supervisor")
			if err := os.WriteFile(standIn, []byte(c.script), 0o700); err != nil {
				t.Fatal(err)
			}
			startDetached = func(e env, _, path string, share bool) int { return startBackground(e, standIn, path, share) }
			code, out, errOut := f.plainStart(t)
			if code == exitOK || !strings.Contains(errOut, c.says) {
				t.Fatalf("%d\n%s\n%s", code, errOut, out)
			}
			_, entries := terminalLaunchRecord(t)
			if len(entries) != 2 || entries[1].Outcome != c.outcome {
				t.Fatalf("launch record: %+v", entries)
			}
			cfg, err := config.Load(f.cfgPath)
			if err != nil {
				t.Fatal(err)
			}
			ctl, err := control.Load(cfg.Loop.StateDir)
			if err != nil || ctl.AwaitingUser != c.held || (c.held && ctl.Note != terminalStartHold) {
				t.Fatalf("held %v, want %v: %+v %v", ctl.AwaitingUser, c.held, ctl, err)
			}
		})
	}
}
