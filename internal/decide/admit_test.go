package decide

import (
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/hostcheck"
)

func TestLoadLevelsAreHostchecks(t *testing.T) {
	for _, p := range [][2]string{{LoadOK, hostcheck.LoadOK}, {LoadHigh, hostcheck.LoadHigh}, {LoadOverloaded, hostcheck.LoadOverloaded}, {LoadUnknown, hostcheck.LoadUnknown}} {
		if p[0] != p[1] {
			t.Fatalf("decide level %q differs from hostcheck's %q", p[0], p[1])
		}
	}
}

func TestAdmit(t *testing.T) {
	ok := LoadReading{Level: LoadOK, Load1: 6, Cores: 18, PerCore: 0.3, MemoryFreePercent: 80}
	high := LoadReading{Level: LoadHigh, Load1: 40, Cores: 18, PerCore: 2.2, MemoryFreePercent: 80}
	over := LoadReading{Level: LoadOverloaded, Load1: 150, Cores: 18, PerCore: 8.3, MemoryFreePercent: 60}
	memory := LoadReading{Level: LoadHigh, Load1: 4, Cores: 18, PerCore: 0.2, MemoryFreePercent: 5}
	unknown := LoadReading{Level: LoadUnknown, MemoryFreePercent: -1}
	cases := []struct {
		name    string
		deferAt string
		load    LoadReading
		defer_  bool
		unknown bool
		reason  string
	}{
		{"default level defers at high", "", high, true, false, "deferred: the computer running Looptender is busy (load 40.0 on 18 cores, 2.2 per core)"},
		{"default level admits ok", "", ok, false, false, "load below the admission level (high)"},
		{"load 150 is deferred", DeferAtHigh, over, true, false, "deferred: the computer running Looptender is overloaded (load 150.0 on 18 cores, 8.3 per core)"},
		{"memory pressure is high", DeferAtHigh, memory, true, false, "memory pressure level 5 of 100"},
		{"overloaded level admits high", DeferAtOverloaded, high, false, false, "below the admission level (overloaded)"},
		{"overloaded level defers overloaded", DeferAtOverloaded, over, true, false, "new work waits until the load is below overloaded"},
		{"off admits load 150", DeferAtOff, over, false, false, "admission is off"},
		{"unreadable load admits and says so", DeferAtHigh, unknown, false, true, "could not be read; new work is admitted"},
		{"empty level is unknown", DeferAtHigh, LoadReading{MemoryFreePercent: -1}, false, true, "could not be read"},
		{"unrecognised setting is the default", "sometimes", high, true, false, "below high"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a := Admit(c.deferAt, c.load)
			if a.Defer != c.defer_ || a.Unknown != c.unknown || !strings.Contains(a.Reason, c.reason) {
				t.Fatalf("Admit(%q, %+v) = %+v; want defer %v unknown %v reason containing %q", c.deferAt, c.load, a, c.defer_, c.unknown, c.reason)
			}
		})
	}
}

func TestGateAdmission(t *testing.T) {
	deferred := Admit(DeferAtHigh, LoadReading{Level: LoadOverloaded, Load1: 150, Cores: 18, PerCore: 8.3, MemoryFreePercent: -1})
	admitted := Admit(DeferAtHigh, LoadReading{Level: LoadOK, Load1: 1, Cores: 18, PerCore: 0.1, MemoryFreePercent: -1})
	cases := []struct {
		name string
		a    Admission
		d    Decision
		want Action
	}{
		{"wake deferred", deferred, Decision{Action: Wake, Reason: "idle", IdleWake: true}, None},
		{"nudge deferred", deferred, Decision{Action: Nudge, Reason: "stalled"}, None},
		{"re-prompt deferred", deferred, Decision{Action: Reprompt, Reason: "error"}, None},
		{"handoff deferred", deferred, Decision{Action: Handoff, Reason: "limit"}, None},
		{"switch-back deferred", deferred, Decision{Action: SwitchBack, Reason: "reset passed"}, None},
		{"child-error notice deferred", deferred, Decision{Action: Wake, Reason: ChildErrorWakeReason, ChildErrorWake: true}, None},
		{"overload notice kept", deferred, Decision{Action: Wake, Reason: HostOverloadWakeReason, HostOverloadWake: true}, Wake},
		{"stop kept", deferred, Decision{Action: Stop, Reason: "stop requested"}, Stop},
		{"hold kept", deferred, Decision{Action: AwaitUser, Reason: "auth error"}, AwaitUser},
		{"none kept", deferred, Decision{Action: None, Reason: "paused"}, None},
		{"admitted wake goes", admitted, Decision{Action: Wake, Reason: "idle", IdleWake: true}, Wake},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := GateAdmission(c.a, c.d)
			if got.Action != c.want {
				t.Fatalf("GateAdmission = %+v; want %s", got, c.want)
			}
			if got.Action != c.d.Action && !strings.HasSuffix(got.Reason, AdmissionSuffix) {
				t.Fatalf("a deferred decision's reason %q does not end with %q", got.Reason, AdmissionSuffix)
			}
			if got.Action == c.d.Action && got.Reason != c.d.Reason {
				t.Fatalf("a kept decision's reason changed: %q", got.Reason)
			}
		})
	}
}
