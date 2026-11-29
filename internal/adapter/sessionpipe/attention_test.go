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
			if o := f.observe(t0); !o.AwaitingInput {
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
			if !o.AwaitingInput {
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
			if o := f.observe(t0); !o.AwaitingInput {
				t.Fatalf("restart/replay/individual clear lost overflow: %+v", o)
			}
			if o := f.observe(t0.Add(config.DefaultSessionpipeStaleAfter + time.Second)); o.State != decide.Unknown || o.AwaitingInput {
				t.Fatalf("overflow must still go stale: %+v", o)
			}
			emit("turn.ended", map[string]any{"reason": "stop"})
			if o := f.observe(t0); o.State != decide.Idle || o.AwaitingInput {
				t.Fatalf("fresh turn end did not reset: %+v", o)
			}
		})
	}
}

func TestAttentionOverflowLifecycleReset(t *testing.T) {
	for _, typ := range []string{"session.started", "turn.started", "turn.ended", "session.ended", "session.forgotten"} {
		t.Run(typ, func(t *testing.T) {
			f := newFixture(t)
			f.append(line("session.started", 1, t0, nil))
			for i := 0; i < 17; i++ {
				f.append(line("attention.needed", i+2, t0, map[string]any{"attention_id": fmt.Sprintf("fictional-att-%d", i), "kind": "permission"}))
			}
			f.observe(t0)
			f.append(line(typ, 19, t0, map[string]any{"reason": "stop"}))
			o := f.observe(t0)
			if o.AwaitingInput {
				t.Fatalf("%s kept resolved attention: %+v", typ, o)
			}
			switch typ {
			case "turn.started":
				if o.State != decide.Active {
					t.Fatalf("turn started: %+v", o)
				}
			case "session.ended", "session.forgotten":
				if !o.Gone {
					t.Fatalf("session ended: %+v", o)
				}
			default:
				if o.State != decide.Idle {
					t.Fatalf("idle: %+v", o)
				}
			}
		})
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
	if o := f.observe(t0); !o.AwaitingInput {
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
