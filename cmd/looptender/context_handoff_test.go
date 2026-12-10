package main

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/contextwindow"
	"github.com/looptender/looptender/internal/state"
)

func handoffConfig(threshold int64) *config.Config {
	cfg := cwConfig(nil)
	if threshold > 0 {
		v := config.Tokens(threshold)
		cfg.Loop.ContextWindow = &config.ContextWindow{ProposeHandoffAtTokens: &v}
	}
	return cfg
}

func handoffState(used int64, estimated bool) state.File {
	st := state.File{}
	st.NoteContext(state.Primary, state.ContextReading{UsedTokens: used, WindowTokens: 1_000_000, Estimated: estimated, At: cwNow.Add(-10 * time.Minute), Provider: "example-agent"})
	return st
}

func withoutAutoCompaction(t *testing.T, host string) {
	previous := hostCompaction
	hostCompaction = func(h string) string {
		if h == host {
			return contextwindow.CompactionNo
		}
		return previous(h)
	}
	t.Cleanup(func() { hostCompaction = previous })
}

func TestContextHandoffStatus(t *testing.T) {
	withoutAutoCompaction(t, "example-agent")
	proposed := handoffState(380_000, false)
	proposed.Context.HandoffProposed = &state.ContextHandoff{Threshold: 350_000, UsedTokens: 352_000, At: cwNow.Add(-2 * time.Hour)}
	headless := handoffState(380_000, false)
	headless.ActiveTarget = "example-headless"
	staleState := state.File{}
	staleState.NoteContext(state.Primary, state.ContextReading{UsedTokens: 380_000, WindowTokens: 1_000_000, Estimated: true, At: cwNow.Add(-25 * time.Hour), Provider: "example-agent"})
	compacting := handoffState(380_000, false)
	compacting.Context.Latest.Provider = "claude-code"
	compacting.Context.HandoffProposed = &state.ContextHandoff{Threshold: 350_000, UsedTokens: 352_000, At: cwNow.Add(-2 * time.Hour)}
	unnamed := handoffState(380_000, false)
	unnamed.Context.Latest.Provider = ""
	unknownHost := handoffState(380_000, false)
	unknownHost.Context.Latest.Provider = "example-other"
	otherTarget := handoffState(380_000, false)
	otherTarget.Context.Target = "example-fallback"
	cases := []struct {
		name      string
		threshold int64
		st        state.File
		text      string
		json      string
	}{
		{"not configured", 0, handoffState(380_000, false), "",
			`{"version":1,"statusOnly":true,"configured":false,"propose":false,"rule":"configuration","reason":"not_configured","text":"not configured"}`},
		{"below", 350_000, handoffState(349_999, false),
			"context handoff: no proposal: 349,999 of 1,000,000 tokens used (reported by BB, 10m ago), below the 350,000-token threshold; status only: looptender starts, sends, moves and holds nothing because of it\n",
			`{"version":1,"statusOnly":true,"configured":true,"propose":false,"rule":"threshold","reason":"below_threshold","thresholdTokens":350000,"rearmAtTokens":315000,"usedTokens":349999,"windowTokens":1000000,"estimated":false,"readingAt":"2026-11-09T11:50:00Z","host":"example-agent","hostCompaction":"no","text":"context handoff: no proposal: 349,999 of 1,000,000 tokens used (reported by BB, 10m ago), below the 350,000-token threshold; status only: looptender starts, sends, moves and holds nothing because of it"}`},
		{"at or above", 350_000, handoffState(350_000, false),
			"context handoff: propose a handoff: 350,000 of 1,000,000 tokens used (reported by BB, 10m ago), at or above the 350,000-token threshold; status only: looptender starts, sends, moves and holds nothing because of it\n",
			`{"version":1,"statusOnly":true,"configured":true,"propose":true,"rule":"propose","reason":"propose_handoff","thresholdTokens":350000,"rearmAtTokens":315000,"usedTokens":350000,"windowTokens":1000000,"estimated":false,"readingAt":"2026-11-09T11:50:00Z","proposedAt":"2026-11-09T11:50:00Z","host":"example-agent","hostCompaction":"no","text":"context handoff: propose a handoff: 350,000 of 1,000,000 tokens used (reported by BB, 10m ago), at or above the 350,000-token threshold; status only: looptender starts, sends, moves and holds nothing because of it"}`},
		{"already proposed", 350_000, proposed,
			"context handoff: already proposed: 380,000 of 1,000,000 tokens used (reported by BB, 10m ago), at or above the 350,000-token threshold since 2026-11-09T10:00:00Z; not again until a reading at or below 315,000; status only: looptender starts, sends, moves and holds nothing because of it\n",
			`{"version":1,"statusOnly":true,"configured":true,"propose":false,"rule":"once","reason":"already_proposed","thresholdTokens":350000,"rearmAtTokens":315000,"usedTokens":380000,"windowTokens":1000000,"estimated":false,"readingAt":"2026-11-09T11:50:00Z","proposedAt":"2026-11-09T10:00:00Z","host":"example-agent","hostCompaction":"no","text":"context handoff: already proposed: 380,000 of 1,000,000 tokens used (reported by BB, 10m ago), at or above the 350,000-token threshold since 2026-11-09T10:00:00Z; not again until a reading at or below 315,000; status only: looptender starts, sends, moves and holds nothing because of it"}`},
		{"estimated", 350_000, handoffState(380_000, true),
			"context handoff: propose a handoff: about 380,000 of 1,000,000 tokens used (estimated by BB, 10m ago), at or above the 350,000-token threshold; status only: looptender starts, sends, moves and holds nothing because of it\n",
			`{"version":1,"statusOnly":true,"configured":true,"propose":true,"rule":"propose","reason":"propose_handoff","thresholdTokens":350000,"rearmAtTokens":315000,"usedTokens":380000,"windowTokens":1000000,"estimated":true,"readingAt":"2026-11-09T11:50:00Z","proposedAt":"2026-11-09T11:50:00Z","host":"example-agent","hostCompaction":"no","text":"context handoff: propose a handoff: about 380,000 of 1,000,000 tokens used (estimated by BB, 10m ago), at or above the 350,000-token threshold; status only: looptender starts, sends, moves and holds nothing because of it"}`},
		{"stale", 350_000, staleState,
			"context handoff: no proposal: the latest reading is 25h 0m old, over the 24h 0m limit, so it says nothing about the conversation now; status only: looptender starts, sends, moves and holds nothing because of it\n",
			`{"version":1,"statusOnly":true,"configured":true,"propose":false,"rule":"reading","reason":"past_safety_limit","thresholdTokens":350000,"rearmAtTokens":315000,"usedTokens":380000,"windowTokens":1000000,"estimated":true,"readingAt":"2026-11-08T11:00:00Z","host":"example-agent","hostCompaction":"no","text":"context handoff: no proposal: the latest reading is 25h 0m old, over the 24h 0m limit, so it says nothing about the conversation now; status only: looptender starts, sends, moves and holds nothing because of it"}`},
		{"host compacts on its own", 350_000, compacting,
			"context handoff: no proposal: this target's host (claude-code) compacts its context on its own, so context size is not a handoff reason (380,000 of 1,000,000 tokens used (reported by BB, 10m ago)); status only: looptender starts, sends, moves and holds nothing because of it\n",
			`{"version":1,"statusOnly":true,"configured":true,"propose":false,"rule":"host","reason":"host_compacts","thresholdTokens":350000,"rearmAtTokens":315000,"usedTokens":380000,"windowTokens":1000000,"estimated":false,"readingAt":"2026-11-09T11:50:00Z","host":"claude-code","hostCompaction":"yes","text":"context handoff: no proposal: this target's host (claude-code) compacts its context on its own, so context size is not a handoff reason (380,000 of 1,000,000 tokens used (reported by BB, 10m ago)); status only: looptender starts, sends, moves and holds nothing because of it"}`},
		{"host compaction unknown", 350_000, unknownHost,
			"context handoff: no proposal: this target's host (example-other) is not known to lack automatic compaction, and a handoff is proposed only on a host that does not compact on its own (380,000 of 1,000,000 tokens used (reported by BB, 10m ago)); status only: looptender starts, sends, moves and holds nothing because of it\n",
			`{"version":1,"statusOnly":true,"configured":true,"propose":false,"rule":"host","reason":"host_compaction_unknown","thresholdTokens":350000,"rearmAtTokens":315000,"usedTokens":380000,"windowTokens":1000000,"estimated":false,"readingAt":"2026-11-09T11:50:00Z","host":"example-other","hostCompaction":"unknown","text":"context handoff: no proposal: this target's host (example-other) is not known to lack automatic compaction, and a handoff is proposed only on a host that does not compact on its own (380,000 of 1,000,000 tokens used (reported by BB, 10m ago)); status only: looptender starts, sends, moves and holds nothing because of it"}`},
		{"host not named", 350_000, unnamed,
			"context handoff: no proposal: this target's host, which BB did not name, is not known to lack automatic compaction, and a handoff is proposed only on a host that does not compact on its own (380,000 of 1,000,000 tokens used (reported by BB, 10m ago)); status only: looptender starts, sends, moves and holds nothing because of it\n",
			`{"version":1,"statusOnly":true,"configured":true,"propose":false,"rule":"host","reason":"host_compaction_unknown","thresholdTokens":350000,"rearmAtTokens":315000,"usedTokens":380000,"windowTokens":1000000,"estimated":false,"readingAt":"2026-11-09T11:50:00Z","hostCompaction":"unknown","text":"context handoff: no proposal: this target's host, which BB did not name, is not known to lack automatic compaction, and a handoff is proposed only on a host that does not compact on its own (380,000 of 1,000,000 tokens used (reported by BB, 10m ago)); status only: looptender starts, sends, moves and holds nothing because of it"}`},
		{"no reading", 350_000, state.File{},
			"context handoff: no proposal: no context window reading is recorded for this thread; status only: looptender starts, sends, moves and holds nothing because of it\n",
			`{"version":1,"statusOnly":true,"configured":true,"propose":false,"rule":"reading","reason":"no_reading","thresholdTokens":350000,"rearmAtTokens":315000,"text":"context handoff: no proposal: no context window reading is recorded for this thread; status only: looptender starts, sends, moves and holds nothing because of it"}`},
		{"a record of another target", 350_000, otherTarget,
			"context handoff: no proposal: no context window reading is recorded for this thread; status only: looptender starts, sends, moves and holds nothing because of it\n",
			`{"version":1,"statusOnly":true,"configured":true,"propose":false,"rule":"reading","reason":"no_reading","thresholdTokens":350000,"rearmAtTokens":315000,"text":"context handoff: no proposal: no context window reading is recorded for this thread; status only: looptender starts, sends, moves and holds nothing because of it"}`},
		{"not supported", 350_000, headless,
			"context handoff: no proposal: this target's agent reports no context window size; status only: looptender starts, sends, moves and holds nothing because of it\n",
			`{"version":1,"statusOnly":true,"configured":true,"propose":false,"rule":"reading","reason":"not_supported","thresholdTokens":350000,"rearmAtTokens":315000,"text":"context handoff: no proposal: this target's agent reports no context window size; status only: looptender starts, sends, moves and holds nothing because of it"}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := contextHandoffOf(handoffConfig(c.threshold), c.st, cwNow)
			var b bytes.Buffer
			printContextHandoff(&b, got)
			if b.String() != c.text {
				t.Errorf("text\n got %q\nwant %q", b.String(), c.text)
			}
			j, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			if string(j) != c.json {
				t.Errorf("json\n got %s\nwant %s", j, c.json)
			}
		})
	}
}
