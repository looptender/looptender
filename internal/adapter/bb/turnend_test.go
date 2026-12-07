package bb

import (
	"encoding/json"
	"testing"
	"time"
)

func TestCursorKeepsTheLatestTurnEnd(t *testing.T) {
	seen := time.Date(2026, 11, 16, 12, 30, 0, 0, time.UTC)
	ev := func(seq int64, typ string, at time.Time, data string) event {
		ms, _ := json.Marshal(at.UnixMilli())
		return event{Seq: seq, Type: typ, CreatedAt: ms, Data: json.RawMessage(data)}
	}
	started, ended := seen.Add(-20*time.Minute), seen.Add(-12*time.Minute)
	var c Cursor
	c.apply(ev(1, "client/turn/requested", started, `{"input":"private fixture text"}`), seen)
	c.apply(ev(2, "turn/started", started, `{}`), seen)
	if !c.TurnEndedAt.IsZero() {
		t.Fatalf("an end before any turn completed: %v", c.TurnEndedAt)
	}
	c.apply(ev(3, "turn/completed", ended, `{"status":"completed"}`), seen)
	if !c.TurnEndedAt.Equal(ended) {
		t.Fatalf("turn end %v, want %v", c.TurnEndedAt, ended)
	}
	c.apply(ev(4, "provider/rateLimits/updated", seen.Add(-time.Minute), `{}`), seen)
	if !c.TurnEndedAt.Equal(ended) {
		t.Fatalf("moved by another event: %v", c.TurnEndedAt)
	}
	c.apply(ev(5, "turn/started", seen.Add(-30*time.Second), `{}`), seen)
	if !c.TurnEndedAt.IsZero() {
		t.Fatalf("kept across a new turn: %v", c.TurnEndedAt)
	}
	c.apply(ev(6, "turn/completed", seen.Add(-10*time.Second), `{"status":"failed"}`), seen)
	if !c.TurnEndedAt.Equal(seen.Add(-10 * time.Second)) {
		t.Fatalf("a failed turn's end: %v", c.TurnEndedAt)
	}
	for name, e := range map[string]event{
		"no createdAt":                {Seq: 1, Type: "turn/completed"},
		"a createdAt of another type": {Seq: 1, Type: "turn/completed", CreatedAt: json.RawMessage(`"2026-11-16T12:00:00Z"`)},
		"an implausible createdAt":    {Seq: 1, Type: "turn/completed", CreatedAt: json.RawMessage(`12`)},
		"a createdAt after the scan":  ev(1, "turn/completed", seen.Add(time.Hour), `{}`),
		"a createdAt years ahead":     ev(1, "turn/completed", seen.AddDate(4, 0, 0), `{}`),
	} {
		d := Cursor{TurnEndedAt: ended}
		d.apply(e, seen)
		if !d.TurnEndedAt.IsZero() {
			t.Fatalf("%s: recorded %v", name, d.TurnEndedAt)
		}
	}
	d := Cursor{ScannedAt: seen.Add(-5 * time.Minute)}
	d.apply(ev(1, "turn/completed", seen.Add(-3*time.Hour), `{}`), seen)
	if !d.TurnEndedAt.Equal(seen.Add(-3 * time.Hour)) {
		t.Fatalf("raised to the previous scan: %v", d.TurnEndedAt)
	}
	d = Cursor{}
	d.apply(ev(1, "turn/completed", seen, `{}`), seen)
	if !d.TurnEndedAt.Equal(seen) {
		t.Fatalf("at the scan: %v", d.TurnEndedAt)
	}
}

func TestLastTurnEndedAt(t *testing.T) {
	a, _ := newFake(`{"thread":{"status":"idle"}}`, `[]`, false)
	if at, ok := a.LastTurnEndedAt(); ok || !at.IsZero() {
		t.Fatalf("known before any observation: %v", at)
	}
	a.turnEndedAt = now
	if at, ok := a.LastTurnEndedAt(); !ok || !at.Equal(now) {
		t.Fatalf("%v %v", at, ok)
	}
}
