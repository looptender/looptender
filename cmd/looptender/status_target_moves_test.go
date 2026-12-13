package main

import (
	"testing"
	"time"

	"github.com/looptender/looptender/internal/state"
)

func TestStatusTargetMovesLabelsTheLastMoveByItsKind(t *testing.T) {
	at := time.Date(2026, 12, 1, 18, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name string
		st   state.File
		want string
	}{
		{"never moved", state.File{}, ""},
		{"after a handoff", state.File{Handoffs: 1, LastHandoffAt: at, TargetSetBy: state.SetByHandoff}, " (handoffs: 1; last handoff: 2026-12-01T18:00:00Z)"},
		{"after a handoff to a new thread", state.File{Handoffs: 2, LastHandoffAt: at, TargetSetBy: state.SetByNewThread}, " (handoffs: 2; last handoff: 2026-12-01T18:00:00Z)"},
		{"after a switch-back", state.File{Handoffs: 1, LastHandoffAt: at, TargetSetBy: state.SetBySwitchBack}, " (handoffs: 1; last switch-back: 2026-12-01T18:00:00Z)"},
		{"after a retarget", state.File{Handoffs: 1, LastHandoffAt: at, TargetSetBy: state.SetByRetarget}, " (handoffs: 1; last handoff or switch-back: 2026-12-01T18:00:00Z)"},
		{"from a state with no recorded cause", state.File{Handoffs: 3, LastHandoffAt: at}, " (handoffs: 3; last handoff or switch-back: 2026-12-01T18:00:00Z)"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := targetMoves(c.st); got != c.want {
				t.Fatalf("targetMoves = %q, want %q", got, c.want)
			}
		})
	}
}
