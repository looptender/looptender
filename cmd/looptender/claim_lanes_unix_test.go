//go:build unix

package main

import (
	"testing"

	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/supervise"
)

func TestARequestedLaneStartsWithoutAClaim(t *testing.T) {
	x := newCodexRequestFixture(t)
	x.request("docs")
	x.cli("tick", "-c", x.cfg)
	if !x.laneStarted("docs") || nativelane.PendingCount(x.stateDir) != 0 {
		t.Fatal("without a claim the check did not start the requested lane")
	}
}

func TestARequestedLaneDoesNotStartUnderAClaim(t *testing.T) {
	x := newCodexRequestFixture(t)
	x.request("docs")
	seedPersonClaim(t, x.stateDir)
	x.cli("tick", "-c", x.cfg)
	if x.laneStarted("docs") {
		t.Fatal("a check under a person's claim started a requested lane")
	}
	if nativelane.PendingCount(x.stateDir) != 1 {
		t.Fatal("the request did not wait under the claim")
	}
	if code, out, errs := x.cli("claim", "session", "-c", x.cfg, "--release"); code != exitOK {
		t.Fatalf("release: %d %s %s", code, out, errs)
	}
	x.cli("tick", "-c", x.cfg)
	if !x.laneStarted("docs") {
		t.Fatal("the request was not taken after the claim was released")
	}
}

func TestAClaimSetDuringTheCheckStopsTheLaneStart(t *testing.T) {
	x := newCodexRequestFixture(t)
	x.request("docs")
	claimed := false
	supervise.LaneStartAdmitted = func() bool {
		if !claimed {
			claimed = true
			seedPersonClaim(t, x.stateDir)
		}
		return true
	}
	x.cli("tick", "-c", x.cfg)
	if !claimed {
		t.Fatal("the check never reached the start step")
	}
	if x.laneStarted("docs") || nativelane.PendingCount(x.stateDir) != 1 {
		t.Fatal("a claim set during the check did not stop the lane start")
	}
}
