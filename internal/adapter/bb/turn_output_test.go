package bb

import (
	"context"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/decide"
)

// An errored turn says whether it produced agent output before it failed:
// a message delta or an item the model started, on the turn's own provider
// thread. Input, another provider thread's items, output from an earlier
// turn and an unread log say nothing, and so never claim output.
func TestObserveSaysWhetherTheErroredTurnProducedOutput(t *testing.T) {
	failed := providerError("server", 500, "internal", false)
	delta := `{"type":"item/agentMessage/delta","data":{"providerThreadId":"p1","itemId":"item_example"}}`
	toolStart := `{"type":"item/started","data":{"providerThreadId":"p1","item":{"id":"item_tool","type":"commandExecution"}}}`
	userItem := `{"type":"item/started","data":{"providerThreadId":"p1","item":{"id":"item_user","type":"userMessage"}}}`
	otherThread := `{"type":"item/agentMessage/delta","data":{"providerThreadId":"p2","itemId":"item_other"}}`
	noID := `{"type":"item/agentMessage/delta","data":{"providerThreadId":"p1"}}`
	for _, tc := range []struct {
		name   string
		events []string
		turn   string
		output bool
	}{
		{"message then failure", []string{turnStarted, delta, failed}, "thr_example123/bb-turn-1", true},
		{"tool call then failure", []string{turnStarted, toolStart, failed}, "thr_example123/bb-turn-1", true},
		{"failure only", []string{turnStarted, failed}, "thr_example123/bb-turn-1", false},
		{"input only", []string{turnStarted, userItem, failed}, "thr_example123/bb-turn-1", false},
		{"another provider thread", []string{turnStarted, otherThread, failed}, "thr_example123/bb-turn-1", false},
		{"delta without an item", []string{turnStarted, noID, failed}, "thr_example123/bb-turn-1", false},
		{"output in the earlier turn only", []string{turnStarted, delta, failed, turnStarted, failed}, "thr_example123/bb-turn-4", false},
		{"output before any turn start", []string{delta, failed}, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := newFake(`{"thread":{"status":"error"}}`, "["+strings.Join(tc.events, ",")+"]", false)
			obs, _ := a.Observe(context.Background())
			if obs.State != decide.Error || obs.ErrorTurn != tc.turn || obs.ErrorTurnOutput != tc.output {
				t.Fatalf("turn %q output %v, want %q %v", obs.ErrorTurn, obs.ErrorTurnOutput, tc.turn, tc.output)
			}
		})
	}
	// An active or idle thread has no errored turn to describe.
	for _, status := range []string{"active", "idle"} {
		a, _ := newFake(`{"thread":{"status":"`+status+`"}}`, "["+turnStarted+","+delta+"]", false)
		if obs, _ := a.Observe(context.Background()); obs.ErrorTurnOutput {
			t.Fatalf("%s: %+v", status, obs)
		}
	}
	// A log that could not be read names no turn and claims no output.
	a, _ := newFake(`{"thread":{"status":"error"}}`, `not json`, false)
	if obs, _ := a.Observe(context.Background()); obs.ErrorTurn != "" || obs.ErrorTurnOutput {
		t.Fatalf("unread log: %+v", obs)
	}
}
