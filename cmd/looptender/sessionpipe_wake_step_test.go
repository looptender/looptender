package main

import (
	"strings"
	"testing"
	"time"
)

func TestAHeldWakeSaysWhatToDo(t *testing.T) {
	until := time.Date(2030, 1, 1, 1, 0, 0, 0, time.UTC)
	for _, tc := range []struct{ outcome, code, want string }{
		{"refused", "no_daemon", "sessionpipe ask status"},
		{"refused", "ask_off", "sessionpipe ask on"},
		{"refused", "folder", "sessionpipe control folders add"},
		{"refused", "harness", "could not reach the session"},
		{"refused", "start_limit", "one of its own limits"},
		{"refused", "a_later_code", "sessionpipe doctor"},
		{"unknown", "", "whether the last wake reached it"},
		{"failed", "", "whether the last wake reached it"},
	} {
		pw := &sessionpipeWakeStatus{Held: true, Outcome: tc.outcome, Code: tc.code, Until: &until}
		out := statusOut{ControlState: "enabled", Daemon: daemonStatus{State: "responsive"}, SessionpipeWake: pw}
		if got := statusNextStep(out); !strings.Contains(got, tc.want) {
			t.Errorf("%s %s: the next step in status is %q, want %q in it", tc.outcome, tc.code, got, tc.want)
		}
		if got := studioSessionpipeWakeOf(pw).Text; !strings.Contains(got, tc.want) || !strings.Contains(got, "next attempt after 2030-01-01T01:00:00Z") {
			t.Errorf("%s %s: Studio's text is %q, want %q and the next attempt in it", tc.outcome, tc.code, got, tc.want)
		}
	}
	running := statusOut{ControlState: "enabled", Daemon: daemonStatus{State: "responsive"}, SessionpipeWake: &sessionpipeWakeStatus{Since: until}}
	if got := statusNextStep(running); got != "" {
		t.Errorf("a wake being answered asks for something: %q", got)
	}
	silent := statusOut{ControlState: "enabled", Daemon: daemonStatus{State: "not_recorded"}, SessionpipeWake: &sessionpipeWakeStatus{Held: true, Outcome: "refused", Code: "folder", Until: &until}}
	if got := statusNextStep(silent); !strings.Contains(got, "no supervisor answers") {
		t.Errorf("a missing supervisor is not named first: %q", got)
	}
}
