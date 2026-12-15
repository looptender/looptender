package incident

import (
	"testing"
	"time"
)

func TestLastPersonResumeCountsOnlyAPersonsResume(t *testing.T) {
	at := time.Date(2030, 3, 4, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		operation, caller string
		want              bool
	}{
		{"resume", "terminal", true},
		{"resume_await_user", "terminal", true},
		{"panel_resume", "client", true},
		{"telegram_resume", "client", true},
		{"studio_remote_resume", "client", true},
		{"resume", "client", false},
		{"resume", "owner_thread", false},
		{"resume", "other_thread", false},
		{"self_resume", "owner_thread", false},
		{"self_resume", "terminal", false},
		{"enable", "terminal", false},
		{"pause", "terminal", false},
	} {
		dir := t.TempDir()
		if err := Append(dir, Record{Kind: "control", CheckStartedAt: at, ControlBefore: &Controls{Enabled: true}, ControlAfter: &Controls{Enabled: true}, ControlChange: &ControlChange{Operation: tc.operation, SaveObservedAt: at, Caller: tc.caller}}); err != nil {
			t.Fatal(err)
		}
		j, err := Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		if got := j.LastPersonResume(); got.Equal(at) != tc.want {
			t.Errorf("%s by %s: %v, want counted = %v", tc.operation, tc.caller, got, tc.want)
		}
	}
}
