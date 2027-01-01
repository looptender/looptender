package routeplan

import "testing"

func TestNotArmedReasonDoesNotCallEveryBackupDisabledWhenOneIsNot(t *testing.T) {
	in := PlanInput{Rungs: []RungInput{
		{ID: "primary", Probe: ProbeState{Status: ProbeOK}},
		{ID: "off", Disabled: true, Probe: ProbeState{Status: ProbeOK}},
		{ID: "untested"},
	}}
	got := Plan(in).Armed
	if want := "No backup route has passed a test yet."; got.State != ArmedNotArmed || got.Reason != want {
		t.Fatalf("%s %q, want %q", got.State, got.Reason, want)
	}
	in.Rungs = in.Rungs[:2]
	if got := Plan(in).Armed.Reason; got != "All backup routes are disabled." {
		t.Fatalf("%q", got)
	}
}
