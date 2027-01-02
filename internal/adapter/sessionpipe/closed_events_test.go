package sessionpipe

import (
	"testing"
	"time"

	"github.com/looptender/looptender/internal/decide"
)

func TestOnlyTheseEventsReopenAClosedChat(t *testing.T) {
	later := t0.Add(2 * time.Hour)
	for _, tc := range []struct {
		name    string
		line    string
		reopens bool
		asks    bool
	}{
		{"a heartbeat", line("session.heartbeat", 3, later, nil), false, false},
		{"a cleared request", line("attention.cleared", 3, later, map[string]any{"attention_id": "earlier"}), false, false},
		{"a second end", line("session.forgotten", 3, later, nil), false, false},
		{"another session", lineFor("another-fictional-session", 0, "session.started", 3, later, nil), false, false},
		{"the session starting", line("session.started", 3, later, map[string]any{"source": "resume"}), true, false},
		{"a turn starting", line("turn.started", 3, later, nil), true, false},
		{"a turn ending", line("turn.ended", 3, later, map[string]any{"reason": "stop"}), true, false},
		{"a permission request", line("attention.needed", 3, later, map[string]any{"kind": "permission", "attention_id": "fictional-1"}), true, true},
		{"a question", line("attention.needed", 3, later, map[string]any{"kind": "question", "attention_id": "fictional-2"}), true, true},
		{"a form", line("attention.needed", 3, later, map[string]any{"kind": "elicitation", "attention_id": "fictional-3"}), true, true},
		{"an idle notice", line("attention.needed", 3, later, map[string]any{"kind": "idle"}), true, false},
		{"an error notice", line("attention.needed", 3, later, map[string]any{"kind": "error"}), true, false},
	} {
		f := newFixture(t)
		f.append(line("session.started", 1, t0, nil), line("session.ended", 2, t0.Add(time.Minute), map[string]any{"reason": "other"}))
		if o := f.observe(later); !o.Gone || !o.GoneSince.Equal(t0.Add(time.Minute)) {
			t.Fatalf("%s: before it, read %+v, want closed since the end", tc.name, o)
		}
		f.append(tc.line)
		o := f.observe(later.Add(time.Minute))
		if o.Gone == tc.reopens || o.AwaitingInput != tc.asks {
			t.Errorf("%s: gone %v, waiting on a person %v; want reopened %v, waiting %v", tc.name, o.Gone, o.AwaitingInput, tc.reopens, tc.asks)
		}
		if !tc.reopens && !o.GoneSince.Equal(t0.Add(time.Minute)) {
			t.Errorf("%s: closed since %s, want the time of the end", tc.name, o.GoneSince)
		}
	}
}

func TestAQuestionReopensAChatClosedAfterAFailedTurn(t *testing.T) {
	f, _ := limitedFixture(t, "answer")
	at := t0.Add(3 * time.Minute)
	f.append(tierLine(harness, 0, "session.ended", 4, at, nil))
	if o := f.observe(at); !o.Gone {
		t.Fatalf("closed: %+v", o)
	}
	f.append(tierLine(harness, 0, "attention.needed", 5, at, map[string]any{"kind": "question", "attention_id": "fictional-1"}))
	if o := f.observe(at); o.Gone || !o.AwaitingInput || f.a.load().Phase != "reopened_failed" {
		t.Fatalf("a question: %+v, phase %q", o, f.a.load().Phase)
	}
}

func TestAnErrorNoticeIsSearchedForOnce(t *testing.T) {
	f := newLimitsFixture(t, harness)
	f.both(harness, "turn.started", 1, t0, nil, nil)
	f.both(harness, "turn.ended", 2, t0.Add(time.Minute), map[string]any{"reason": "stop"}, map[string]any{"reason": "stop"})
	f.append(tierLine(harness, 0, "attention.needed", 3, t0.Add(2*time.Minute), map[string]any{"kind": "error"}))
	for i, want := range []string{"error", "noticed_error", "noticed_error"} {
		if o := f.observe(t0.Add(3 * time.Minute)); o.State != decide.Error || o.ErrorClass != decide.ErrUnknown {
			t.Fatalf("check %d of an error notice: %+v", i, o)
		}
		if phase := f.a.load().Phase; phase != want {
			t.Fatalf("check %d: phase %q, want %q: the search result is kept from the check after the notice", i, phase, want)
		}
	}
	f.append(tierLine(harness, 0, "attention.needed", 4, t0.Add(4*time.Minute), map[string]any{"kind": "idle"}))
	if o := f.observe(t0.Add(5 * time.Minute)); o.State != decide.Idle {
		t.Fatalf("an idle notice after it: %+v", o)
	}
}
