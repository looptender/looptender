package main

import (
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/away"
)

func TestAwaySummaryTextPutsPlainWordsBeforeTheRecordedCode(t *testing.T) {
	at := time.Date(2026, 1, 2, 9, 0, 0, 0, time.UTC)
	s := away.Summary{ID: "aw-1234", Level: away.Quiet, Since: at, EndedAt: at.Add(time.Hour),
		Failures: []away.Failure{{Loop: "example-loop", At: at, Kind: away.FailLane, Detail: "no_handoff"}, {Loop: "example-loop", At: at, Kind: away.FailCheck, Detail: "rate_limited_elsewhere"}},
		Lanes:    []away.LaneRow{{Loop: "example-loop", ID: "docs-page", State: "settled", Outcome: "complete"}},
		Controls: []away.Control{{Loop: "example-loop", At: at, Action: "await_user"}}}
	out := awaySummaryText(s)
	for _, want := range []string{
		"lane failed: ended without a handoff (no_handoff)",
		"check failed: rate limited elsewhere (rate_limited_elsewhere)",
		"docs-page  finished (settled), complete (complete)",
		"waiting for you (await_user)",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("summary lacks %q:\n%s", want, out)
		}
	}
}

func TestAwayReasonCodeKeepsOnlyCodes(t *testing.T) {
	for in, want := range map[string]string{
		"adapter_error":                  "adapter_error",
		"rate.limited-elsewhere":         "rate.limited-elsewhere",
		"":                               "",
		"Adapter error at /private/path": "",
		"token sk-example in a message":  "",
		"error: refused":                 "",
		"multi\nline":                    "",
		strings.Repeat("a", 65):          "",
		"ADAPTER_ERROR":                  "",
		"adapter_error\u202e":            "",
	} {
		if got := awayReasonCode(in); got != want {
			t.Errorf("awayReasonCode(%q) = %q, want %q", in, got, want)
		}
	}
}
