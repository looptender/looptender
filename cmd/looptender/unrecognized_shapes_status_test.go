package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/state"
)

func TestUnrecognizedShapesStatusDescribeAndPrint(t *testing.T) {
	if describeUnrecognizedShapes(nil) != nil {
		t.Fatal("expected nil status for nil unrecognized shapes")
	}
	if describeUnrecognizedShapes(&state.UnrecognizedShapes{Version: 1, TotalCount: 0}) != nil {
		t.Fatal("expected nil status for zero count")
	}
	var empty bytes.Buffer
	printUnrecognizedShapes(&empty, nil)
	if empty.Len() != 0 {
		t.Fatalf("expected empty text output when clean, got %q", empty.String())
	}

	rawClean, err := json.Marshal(statusOut{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawClean), "unrecognizedShapes") {
		t.Fatalf("clean statusOut JSON must omit unrecognizedShapes: %s", string(rawClean))
	}

	t0 := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	var u state.UnrecognizedShapes
	u.Record(t0, "primary", "turn-1", []state.UnrecognizedShapeObservation{
		{Source: "claude_result", Kind: "enum_value", Key: "stop_reason:future_pause"},
		{Source: "codex_events", Kind: "event_type", Key: "turn.mystery"},
	})
	u.Record(t0.Add(time.Hour), "primary", "turn-2", []state.UnrecognizedShapeObservation{
		{Source: "claude_result", Kind: "enum_value", Key: "stop_reason:future_pause"},
		{Source: "claude_result", Kind: "error_code", Key: "api_error:future_err"},
		{Source: "codex_events", Kind: "error_code", Key: "code:future_codex"},
	})
	u.OverflowCount = 2
	u.TotalCount += 2

	st := describeUnrecognizedShapes(&u)
	if st == nil {
		t.Fatal("expected non-nil status")
	}
	var b bytes.Buffer
	printUnrecognizedShapes(&b, st)
	got := b.String()
	if strings.Count(got, "\n") != 1 {
		t.Fatalf("expected single line, got:\n%s", got)
	}
	for _, want := range []string{
		"unrecognized:",
		"7 across 4 shapes",
		"claude_result/enum_value:stop_reason:future_pause x2",
		"+1 more",
		"2 overflow",
		"since 2026-12-10",
		"classification stays unknown",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("text output missing %q:\n%s", want, got)
		}
	}

	rawJSON, err := json.Marshal(statusOut{UnrecognizedShapes: st})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawJSON), `"unrecognizedShapes"`) {
		t.Fatalf("statusOut JSON missing unrecognizedShapes: %s", string(rawJSON))
	}
	for _, forbidden := range []string{"lastTurnKey", "recentTurnKeys", "turn-1"} {
		if strings.Contains(string(rawJSON), forbidden) {
			t.Errorf("status JSON leaked %q: %s", forbidden, string(rawJSON))
		}
	}
}
