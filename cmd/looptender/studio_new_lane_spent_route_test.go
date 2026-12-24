package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/state"
)

func (e *studioWorkTestEnv) reviewNewLane() studioWorkNewReply {
	e.t.Helper()
	w := e.post(studioWorkNewPrepare, studioWorkNewPrepareRequest{
		Parent: e.parentKey, ID: "example-lane", Repo: e.repo, Branch: "cb/example", Route: "primary", Brief: "Fictional brief.",
	}, e.formToken(), e.session)
	var reply studioWorkNewReply
	if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
		e.t.Fatalf("%v: %d %s", err, w.Code, w.Body.String())
	}
	return reply
}

func requireNewLaneRefused(t *testing.T, reply studioWorkNewReply, field, want string) {
	t.Helper()
	if r := reply.Result; reply.Preview != nil || r == nil || r.Outcome != "refused" || r.Field != field || !strings.Contains(r.Text, want) {
		t.Fatalf("want a refusal with %q at %q, got preview %+v result %+v", want, field, reply.Preview, r)
	}
}

func TestNewLaneReviewRefusesASpentRoute(t *testing.T) {
	env := newStudioWorkTestEnv(t, "claude-opus-5-5", "high", 2, 6)
	reset := env.now.Add(26 * time.Hour)
	env.recordLimit("primary", reset)
	requireNewLaneRefused(t, env.reviewNewLane(), "route", "Route primary is at a usage limit until "+reset.UTC().Format(time.RFC3339))
}

func TestNewLaneReviewRefusesOnADamagedUsageLimit(t *testing.T) {
	env := newStudioWorkTestEnv(t, "claude-opus-5-5", "high", 2, 6)
	if err := os.WriteFile(filepath.Join(env.entry.StateDir, state.UsageLimitFileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	requireNewLaneRefused(t, env.reviewNewLane(), "route", state.UsageLimitFileName+" could not be read")
}

func TestNewLaneReviewAllowsARouteWhoseResetHasPassed(t *testing.T) {
	env := newStudioWorkTestEnv(t, "claude-opus-5-5", "high", 2, 6)
	env.recordLimit("primary", env.now.Add(-time.Minute))
	if reply := env.reviewNewLane(); reply.Preview == nil {
		t.Fatalf("refused: %+v", reply.Result)
	}
}

func TestNewLaneConfirmRefusesARouteSpentSinceTheReview(t *testing.T) {
	env := newStudioWorkTestEnv(t, "claude-opus-5-5", "high", 2, 6)
	reply := env.reviewNewLane()
	if reply.Preview == nil {
		t.Fatalf("refused: %+v", reply.Result)
	}
	reset := env.now.Add(26 * time.Hour)
	env.recordLimit("primary", reset)
	w := env.post(studioWorkNewConfirm, studioWorkNewConfirmRequest{Action: studioWorkNewAction}, reply.Preview.Form, env.session)
	var confirmed studioWorkNewReply
	if err := json.Unmarshal(w.Body.Bytes(), &confirmed); err != nil {
		t.Fatal(err)
	}
	requireNewLaneRefused(t, confirmed, "", "Route primary is at a usage limit until "+reset.UTC().Format(time.RFC3339))
	if env.startCalls != 0 {
		t.Fatalf("%d starts", env.startCalls)
	}
}
