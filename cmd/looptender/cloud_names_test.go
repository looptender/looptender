package main

import (
	"context"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/cloud"
)

func TestTheOnlineServiceGetsACoordinatorsLoopIDNotItsName(t *testing.T) {
	r := newCloudRig(t)
	report := dockReport{Loops: []dockLoop{
		{Key: "k1", Name: "example-app-coordinator", State: "supervising", Naming: &loopNaming{DisplayName: "Examplecoral · Coordinator (Claude Code)", NameSource: "set"}},
		{Key: "k2", Name: "example-notes-task", State: "supervising", Naming: &loopNaming{DisplayName: "Example Notes · Link checker", NameSource: "set"}},
	}}
	cloudSnapshotOf = func(context.Context) ([]byte, error) { return cloudSnapshotJSON(report) }
	r.connected(t, true, cloud.MaskNames)
	check := func(where, s string) {
		t.Helper()
		if strings.Contains(strings.ToLower(s), "examplecoral") {
			t.Fatalf("the coordinator's display name reached %s:\n%s", where, s)
		}
		if !strings.Contains(s, "example-app-coordinator") || !strings.Contains(s, "Example Notes · Link checker") {
			t.Fatalf("%s does not name both loops:\n%s", where, s)
		}
	}
	code, out, errs := r.run(t, "preview")
	if code != exitOK {
		t.Fatalf("preview: %d %s", code, errs)
	}
	check("the payload preview", out)
	if code, out, errs := r.run(t, "push"); code != exitOK || !strings.Contains(out, "accepted") {
		t.Fatalf("push: %d %s %s", code, out, errs)
	}
	r.mu.Lock()
	bodies := append([]string{}, r.bodies...)
	r.mu.Unlock()
	if len(bodies) != 1 {
		t.Fatalf("%d requests", len(bodies))
	}
	check("the sent payload", bodies[0])
}
