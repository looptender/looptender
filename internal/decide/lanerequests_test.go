package decide

import (
	"testing"
	"time"
)

func TestStartRequestedLanesOnlyWhenNothingHolds(t *testing.T) {
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	idle := Observation{State: Idle}
	for _, c := range []struct {
		name     string
		d        Decision
		obs      Observation
		inWindow bool
		want     bool
	}{
		{"idle, nothing to do", Decision{Action: None}, idle, true, true},
		{"idle, wake", Decision{Action: Wake}, idle, true, true},
		{"active, nudge", Decision{Action: Nudge}, Observation{State: Active}, true, true},
		{"outside the window", Decision{Action: None}, idle, false, false},
		{"stop", Decision{Action: Stop}, idle, true, false},
		{"held for a person", Decision{Action: AwaitUser}, idle, true, false},
		{"handoff", Decision{Action: Handoff}, idle, true, false},
		{"switch back", Decision{Action: SwitchBack}, idle, true, false},
		{"reprompt", Decision{Action: Reprompt}, idle, true, false},
		{"coordinator refused", Decision{Action: None}, Observation{State: Error, ErrorClass: ErrRefused}, true, false},
		{"coordinator at a limit", Decision{Action: None}, Observation{State: Error, ErrorClass: ErrRateLimit}, true, false},
		{"coordinator unknown error", Decision{Action: None}, Observation{State: Error, ErrorClass: ErrUnknown}, true, false},
		{"state unknown", Decision{Action: None}, Observation{State: Unknown}, true, false},
		{"window spent this check", Decision{Action: None}, Observation{State: Idle, ResetsAt: now.Add(time.Hour)}, true, false},
		{"waiting on a person", Decision{Action: None}, Observation{State: Idle, AwaitingInput: true}, true, false},
	} {
		if got := StartRequestedLanes(c.d, c.obs, c.inWindow, now); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
}

func TestControlAdmitsLanesOnlyWhenNothingIsSet(t *testing.T) {
	on := Control{Enabled: true}
	for _, c := range []struct {
		name string
		c    Control
		want bool
	}{
		{"enabled", on, true},
		{"disabled", Control{}, false},
		{"stop", Control{Enabled: true, Stop: true}, false},
		{"paused", Control{Enabled: true, Paused: true}, false},
		{"awaiting a person", Control{Enabled: true, AwaitingUser: true}, false},
		{"completed", Control{Enabled: true, Completed: true}, false},
	} {
		if got := ControlAdmitsLanes(c.c); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
}
