package sessionpipe

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
)

// Exercise the file reader and persisted cursor, not just the reducer. No CLI
// or provider is used; all attention IDs and payloads are fictional.
func TestAttentionCapacityDoesNotClearUnresolvedInput(t *testing.T) {
	for _, count := range []int{16, 17, 100} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			f := newFixture(t)
			seq := 1
			emit := func(typ string, data map[string]any) {
				f.append(line(typ, seq, t0, data))
				seq++
			}
			emit("session.started", nil)
			for i := 0; i < count; i++ {
				emit("attention.needed", map[string]any{"attention_id": fmt.Sprintf("fictional-att-%d", i), "kind": "question", "message": secret})
			}
			if o := f.observe(t0); (count == 16 && !o.AwaitingInput) || (count > 16 && o.State != decide.Unknown) {
				t.Fatalf("pending questions: %+v", o)
			}
			if got := len(f.a.load().Attention); got > 16 {
				t.Fatalf("retained %d attention digests, limit 16", got)
			}
			initial, err := os.ReadFile(f.a.statePath())
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(initial), "fictional-att-") || strings.Contains(string(initial), secret) {
				t.Fatalf("private attention words persisted: %s", initial)
			}
			// A duplicate at capacity must not create an overflow by itself.
			emit("attention.needed", map[string]any{"attention_id": fmt.Sprintf("fictional-att-%d", count-1), "kind": "question"})
			// Clear every ID except the oldest when capacity was exceeded. The old
			// reader evicts that unresolved ID and incorrectly returns idle.
			start := 0
			if count > 16 {
				start = 1
			}
			for i := start; i < count; i++ {
				emit("attention.cleared", map[string]any{"attention_id": fmt.Sprintf("fictional-att-%d", i), "how": "answered"})
			}
			o := f.observe(t0)
			if count == 16 {
				if o.AwaitingInput || o.State != decide.Idle {
					t.Fatalf("all 16 cleared: %+v", o)
				}
				return
			}
			if o.State != decide.Unknown || o.Gone {
				t.Fatalf("unresolved oldest question lost after %d attentions: %+v", count, o)
			}
			saved, err := os.ReadFile(f.a.statePath())
			if err != nil {
				t.Fatal(err)
			}
			if len(saved) > 4096 || strings.Contains(string(saved), "fictional-att-") || strings.Contains(string(saved), secret) {
				t.Fatalf("unbounded or private reader state: %s", saved)
			}
			// A fresh adapter must retain the uncertainty, including after a replayed
			// turn event and clears for IDs no longer individually tracked.
			f.a = New(config.Sessionpipe{Session: harness + ":" + session, EventsFile: f.file}, f.a.dir)
			f.append(line("turn.ended", 1, t0.Add(time.Minute), map[string]any{"reason": "stop"}))
			emit("attention.cleared", map[string]any{"attention_id": "fictional-att-0", "how": "answered"})
			if o := f.observe(t0); o.State != decide.Unknown || o.Gone {
				t.Fatalf("restart/replay/individual clear lost overflow: %+v", o)
			}
			if o := f.observe(t0.Add(config.DefaultSessionpipeStaleAfter + time.Second)); o.State != decide.Unknown || o.AwaitingInput {
				t.Fatalf("overflow must still go stale: %+v", o)
			}
			emit("turn.ended", map[string]any{"reason": "stop"})
			if o := f.observe(t0); o.State != decide.Unknown || o.Gone {
				t.Fatalf("fresh turn end discharged uncertainty: %+v", o)
			}
		})
	}
}

// Replaces the original higher-sequence-reset positive: numeric ordering
// cannot establish sender/epoch continuity under the corrected contract.
func TestAttentionOverflowNeverSettledByEvents(t *testing.T) {
	for _, typ := range []string{"session.started", "session.heartbeat", "turn.started", "turn.ended", "session.ended", "session.forgotten", "attention.needed", "attention.cleared"} {
		for _, seq := range []int{1, 18, 19, (1 << 53) - 1} {
			for _, at := range []time.Time{t0.Add(-time.Minute), t0.Add(time.Minute)} {
				t.Run(fmt.Sprintf("%s/%d/%s", typ, seq, at.Format(time.RFC3339)), func(t *testing.T) {
					f := newFixture(t)
					for i := 0; i < 17; i++ {
						f.append(line("attention.needed", i+2, t0, map[string]any{"attention_id": fmt.Sprintf("fictional-att-%d", i), "kind": "question"}))
					}
					assertUncertain(t, f.observe(t0))
					// An unrelated sender or reset counter may reuse this ID or emit a
					// larger lifecycle sequence. These are narrative labels, not wire fields.
					f.append(line(typ, seq, at, map[string]any{"reason": "stop", "kind": "idle", "attention_id": "fictional-att-16", "how": "answered"}))
					assertUncertain(t, f.observe(t0.Add(time.Minute)))
					if !f.a.load().AttentionOverflow {
						t.Fatal("event cleared persisted uncertainty")
					}
				})
			}
		}
	}
}

func assertUncertain(t *testing.T, o decide.Observation) {
	t.Helper()
	if o.State != decide.Unknown || o.Gone || o.AwaitingInput {
		t.Fatalf("expected unavailable without settlement: %+v", o)
	}
}

func TestAttentionOlderCursorRebuilds(t *testing.T) {
	f := newFixture(t)
	f.append(line("session.started", 1, t0, nil))
	for i := 0; i < 17; i++ {
		f.append(line("attention.needed", i+2, t0, map[string]any{"attention_id": fmt.Sprintf("fictional-att-%d", i), "kind": "elicitation"}))
	}
	for i := 1; i < 17; i++ {
		f.append(line("attention.cleared", i+18, t0, map[string]any{"attention_id": fmt.Sprintf("fictional-att-%d", i), "how": "answered"}))
	}
	f.observe(t0)
	old := f.a.load()
	old.Version = 2
	old.Attention, old.AttentionOverflow = nil, false
	if err := f.a.save(old); err != nil {
		t.Fatal(err)
	}
	if o := f.observe(t0); o.State != decide.Unknown || o.Gone {
		t.Fatalf("older cursor not rebuilt from retained events: %+v", o)
	}
	if f.a.load().Version != readStateVersion {
		t.Fatal("rebuilt cursor not published")
	}
}

func TestAttentionInvalidAndDuplicateInputDoesNotOverflow(t *testing.T) {
	f := newFixture(t)
	f.append(line("session.started", 1, t0, nil))
	for i := 0; i < 16; i++ {
		f.append(line("attention.needed", i+2, t0, map[string]any{"attention_id": fmt.Sprintf("fictional-att-%d", i), "kind": "question"}))
	}
	f.append(line("attention.needed", 18, t0, map[string]any{"attention_id": "fictional-att-15", "kind": "question"}),
		line("attention.needed", 19, t0, map[string]any{"attention_id": "invalid id with spaces", "kind": "question"}),
		line("attention.needed", 20, t0, map[string]any{"attention_id": "fictional-extra", "kind": "unknown-kind"}),
		line("attention.needed", 1, t0, map[string]any{"attention_id": "fictional-replayed", "kind": "question"}))
	for i := 0; i < 16; i++ {
		f.append(line("attention.cleared", i+21, t0, map[string]any{"attention_id": fmt.Sprintf("fictional-att-%d", i), "how": "answered"}))
	}
	if o := f.observe(t0); o.AwaitingInput || o.State != decide.Idle {
		t.Fatalf("non-new input manufactured overflow: %+v", o)
	}
}

// Session-start hooks (including resume/compact) are not attention-settlement
// evidence under CONTROL.md §7. Exercise the file cursor across reader restarts.
func TestAttentionSurvivesSessionStart(t *testing.T) {
	for _, kind := range []string{"permission", "question", "elicitation"} {
		for _, source := range []string{"startup", "resume", "clear", "compact", "fork", "unknown"} {
			t.Run(kind+"/"+source, func(t *testing.T) {
				f := newFixture(t)
				f.append(line("session.started", 1, t0, map[string]any{"source": "startup"}),
					line("attention.needed", 2, t0.Add(time.Second), map[string]any{"attention_id": "fictional-question", "kind": kind, "message": secret}))
				if o := f.observe(t0.Add(time.Second)); !o.AwaitingInput {
					t.Fatalf("question did not open: %+v", o)
				}
				f.append(line("session.started", 3, t0.Add(2*time.Second), map[string]any{"source": source}))
				f.a = New(config.Sessionpipe{Session: harness + ":" + session, EventsFile: f.file}, f.a.dir)
				if o := f.observe(t0.Add(2 * time.Second)); o.State != decide.Active || !o.AwaitingInput || o.Gone {
					t.Fatalf("session start settled unresolved question: %+v", o)
				}
				f.a = New(config.Sessionpipe{Session: harness + ":" + session, EventsFile: f.file}, f.a.dir)
				if o := f.observe(t0.Add(3 * time.Second)); !o.AwaitingInput {
					t.Fatalf("restart lost question: %+v", o)
				}
				b, err := os.ReadFile(f.a.statePath())
				if err != nil || strings.Contains(string(b), "fictional-question") || strings.Contains(string(b), secret) {
					t.Fatalf("reader persisted private question: %v", err)
				}
				f.append(line("attention.cleared", 4, t0.Add(4*time.Second), map[string]any{"attention_id": "fictional-question", "how": "answered"}))
				if o := f.observe(t0.Add(4 * time.Second)); o.AwaitingInput || o.State != decide.Idle {
					t.Fatalf("matching clear did not settle question: %+v", o)
				}
			})
		}
	}
}
