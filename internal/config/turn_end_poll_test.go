package config

import (
	"strings"
	"testing"
	"time"
)

func TestTurnEndPollDefaultsOnAndCanBeTurnedOff(t *testing.T) {
	for _, tc := range []struct {
		line  string
		every time.Duration
		ok    bool
	}{
		{"", 30 * time.Second, true},
		{"turn_end_poll: 0s", 0, true},
		{"turn_end_poll: 15s", 15 * time.Second, true},
		{"turn_end_poll: 2m", 2 * time.Minute, true},
		{"turn_end_poll: 14s", 0, false},
		{"turn_end_poll: -1s", 0, false},
	} {
		t.Run(tc.line, func(t *testing.T) {
			c, err := Parse([]byte("version: 1\nloop:\n  name: example-loop\n  state_dir: /tmp/example-state\n  adapter: process\n  prompt: Continue.\n  process:\n    status_command: [example-status]\n    resume_command: [example-resume]\n    " + tc.line + "\n"))
			if !tc.ok {
				if err == nil || !strings.Contains(err.Error(), "process.turn_end_poll must be 0s (off) or at least 15s") {
					t.Fatalf("%v", err)
				}
				return
			}
			if err != nil || c.Loop.Agent.Process.TurnEndPollEvery() != tc.every {
				t.Fatalf("%+v %v", c, err)
			}
		})
	}
}
