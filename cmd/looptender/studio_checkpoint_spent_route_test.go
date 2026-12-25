package main

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/state"
)

func (e *studioWorkTestEnv) recordLimit(route string, reset time.Time) {
	e.t.Helper()
	if err := state.SaveUsageLimit(e.entry.StateDir, &state.UsageLimit{Target: route, Provider: "claude-code", ResetsAt: reset, ObservedAt: e.now}); err != nil {
		e.t.Fatal(err)
	}
}

func TestCheckpointReviewRefusesASuccessorOnASpentRoute(t *testing.T) {
	env, base := newStartsLaneEnv(t)
	reset := env.now.Add(26 * time.Hour)
	for _, route := range []string{"own-claude", "std-claude"} {
		env.recordLimit(route, reset)
		w := env.post(base+"prepare", map[string]any{"route": route, "spawnSuccessor": true}, env.formToken(), env.session)
		if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), reset.UTC().Format(time.RFC3339)) {
			t.Errorf("%s: %d %s", route, w.Code, w.Body.String())
		}
		if reply := env.prepareSuccessor(base, route, false); reply.Form == "" {
			t.Errorf("%s: a checkpoint without a successor was not prepared", route)
		}
	}
	env.recordLimit("primary", reset)
	if reply := env.prepareSuccessor(base, "own-claude", true); reply.Form == "" {
		t.Error("another route's limit refused the review")
	}
	env.recordLimit("own-claude", env.now)
	if reply := env.prepareSuccessor(base, "own-claude", true); reply.Form == "" {
		t.Error("a limit whose reset has come refused the review")
	}
	if err := os.WriteFile(filepath.Join(env.entry.StateDir, state.UsageLimitFileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	w := env.post(base+"prepare", map[string]any{"route": "own-claude", "spawnSuccessor": true}, env.formToken(), env.session)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), state.UsageLimitFileName) {
		t.Errorf("damaged record: %d %s", w.Code, w.Body.String())
	}
	requireNoCheckpoint(t, env.entry.StateDir, "example-source")
}

func TestCheckpointConfirmRefusesASuccessorOnARouteSpentSinceTheReview(t *testing.T) {
	for _, damaged := range []bool{false, true} {
		env, base := newStartsLaneEnv(t)
		reply := env.prepareSuccessor(base, "own-claude", true)
		reset := env.now.Add(26 * time.Hour)
		env.recordLimit("own-claude", reset)
		want := reset.UTC().Format(time.RFC3339)
		if damaged {
			want = state.UsageLimitFileName
			if err := os.WriteFile(filepath.Join(env.entry.StateDir, state.UsageLimitFileName), []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		result := env.confirmSuccessor(base, map[string]any{"form": reply.Form})
		if result.Outcome != "refused" || !strings.Contains(result.Text, want) || env.startCalls != 0 {
			t.Errorf("damaged %v: %+v with %d starts", damaged, result, env.startCalls)
		}
		requireNoCheckpoint(t, env.entry.StateDir, "example-source")
	}
}
