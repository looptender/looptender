package bb

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/decide"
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

func TestOnlyACodexTurnReportedCompletedCountsAsANormalEnd(t *testing.T) {
	begin, end := now.Add(-10*time.Minute).UnixMilli(), now.Add(-5*time.Minute)
	for name, tc := range map[string]struct {
		data string
		want bool
	}{
		"completed":                 {`{"providerThreadId":"p1","status":"completed"}`, true},
		"interrupted":               {`{"providerThreadId":"p1","status":"interrupted"}`, false},
		"failed":                    {`{"providerThreadId":"p1","status":"failed"}`, false},
		"no status":                 {`{"providerThreadId":"p1"}`, false},
		"another provider thread's": {`{"providerThreadId":"p2","status":"completed"}`, false},
	} {
		log := fmt.Sprintf(`[{"seq":1,"type":"turn/started","createdAt":%d,"data":{"providerThreadId":"p1"}},{"seq":2,"type":"turn/completed","createdAt":%d,"data":%s}]`, begin, end.UnixMilli(), tc.data)
		a, _ := newFake(`{"thread":{"status":"idle","providerId":"codex"}}`, log, false)
		obs, err := a.Observe(t.Context())
		if err != nil || obs.State != decide.Idle {
			t.Fatalf("%s: %+v %v", name, obs, err)
		}
		if got := obs.TurnCompletedAt.Equal(end); got != tc.want || (!tc.want && !obs.TurnCompletedAt.IsZero()) {
			t.Errorf("%s: completed at %v, want recorded = %v", name, obs.TurnCompletedAt, tc.want)
		}
	}
	a, _ := newFake(`{"thread":{"status":"idle","providerId":"codex"}}`, fmt.Sprintf(`[{"seq":1,"type":"turn/started","createdAt":%d,"data":{"providerThreadId":"p1"}},{"seq":2,"type":"turn/completed","createdAt":%d,"data":{"providerThreadId":"p1","status":"completed"}},{"seq":3,"type":"turn/started","createdAt":%d,"data":{"providerThreadId":"p1"}}]`, begin, end.UnixMilli(), now.Add(-time.Minute).UnixMilli()), false)
	if obs, err := a.Observe(t.Context()); err != nil || !obs.TurnCompletedAt.IsZero() {
		t.Fatalf("a turn with no recorded end counts as ended normally: %+v %v", obs, err)
	}
}

func TestWhichBBThreadsTellHowATurnEnded(t *testing.T) {
	log := fmt.Sprintf(`[{"seq":1,"type":"turn/started","createdAt":%d,"data":{"providerThreadId":"p1"}},{"seq":2,"type":"turn/completed","createdAt":%d,"data":{"providerThreadId":"p1","status":"completed"}}]`, now.Add(-time.Minute).UnixMilli(), now.UnixMilli())
	for provider, tells := range map[string]bool{"codex": true, "claude-code": false, "acp-cursor": false, "acp-antigravity": false, "example-provider": false, "": false} {
		a, _ := newFake(`{"thread":{"status":"idle","providerId":"`+provider+`"}}`, log, false)
		obs, err := a.Observe(t.Context())
		if err != nil || a.TellsTurnEnd() != tells || obs.TurnCompletedAt.IsZero() == tells {
			t.Errorf("%q: tells = %v, completed at %v, %v; want %v", provider, a.TellsTurnEnd(), obs.TurnCompletedAt, err, tells)
		}
	}
}
