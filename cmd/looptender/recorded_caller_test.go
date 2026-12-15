package main

import (
	"testing"

	"github.com/looptender/looptender/internal/control"
)

func TestAnAgentsSessionIsNotRecordedAsATerminal(t *testing.T) {
	for _, tc := range []struct{ marker, want string }{
		{"", "terminal"},
		{"LOOPTENDER_SUPERVISED_LOOP", "unavailable"},
		{"KEEPGOING_SUPERVISED_LOOP", "unavailable"},
		{"BB_THREAD_ID", "other_thread"},
	} {
		for _, name := range completionMarkers {
			t.Setenv(name, "")
		}
		if tc.marker != "" {
			t.Setenv(tc.marker, "example")
		}
		if got := recordedCaller(control.File{}); got != tc.want {
			t.Errorf("%q: recorded %q, want %q", tc.marker, got, tc.want)
		}
	}
}
