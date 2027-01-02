package sessionpipe

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/decide"
)

func TestReopenUnnamedEnd(t *testing.T) {
	f := newLimitsFixture(t, "codex")
	policy := map[string]any{"reason": "error", "error": "cyber_policy"}
	f.both("codex", "turn.ended", 1, t0, map[string]any{"reason": "error", "turn_id": "first"}, policy)
	f.both("codex", "session.ended", 2, t0, nil, nil)
	first := f.observe(t0)
	if first.ErrorTurn != idToken("first") || !first.Gone {
		t.Fatal(first)
	}
	f.both("codex", "session.started", 3, t0, nil, nil)
	for _, seq := range []int{5, 8} {
		f.both("codex", "turn.ended", seq, t0.Add(time.Second), map[string]any{"reason": "error"}, policy)
		f.both("codex", "session.ended", seq+1, t0.Add(time.Second), nil, nil)
		next := f.observe(t0.Add(time.Second))
		if !next.Gone || next.ErrorClass != decide.ErrRestricted || next.ErrorTurn == "" || next.ErrorTurn == first.ErrorTurn {
			t.Fatalf("end %d reused %q: %+v", seq, first.ErrorTurn, next)
		}
		first = next
		f.both("codex", "session.started", seq+2, t0.Add(time.Second), nil, nil)
	}
}

func TestReopenStreamOrder(t *testing.T) {
	for _, order := range []string{"events first", "limits first", "together"} {
		t.Run(order, func(t *testing.T) {
			f := newLimitsFixture(t, "codex")
			f.both("codex", "turn.started", 2, t0, map[string]any{"turn_id": "example"}, nil)
			f.observe(t0)
			events := func() {
				f.append(
					tierLine("codex", 0, "turn.ended", 3, t0, map[string]any{"reason": "error"}),
					tierLine("codex", 0, "session.ended", 4, t0, nil),
					tierLine("codex", 0, "session.started", 5, t0, nil),
				)
			}
			limits := func() {
				f.one(tierLine("codex", 1, "turn.ended", 3, t0, map[string]any{"reason": "error", "error": "cyber_policy"}))
			}
			switch order {
			case "events first":
				events()
				for range 2 {
					if o := f.observe(t0); o.Gone || o.State != decide.Error || o.ErrorClass != decide.ErrUnknown {
						t.Errorf("before delayed class: %+v", o)
					}
				}
				limits()
			case "limits first":
				limits()
				if o := f.observe(t0); o.State != decide.Active {
					t.Errorf("before matching end: %+v", o)
				}
				events()
			default:
				events()
				limits()
			}
			for range 2 {
				if o := f.observe(t0); o.Gone || o.ErrorClass != decide.ErrRestricted || o.ErrorTurn != idToken("example") {
					t.Errorf("matched end: %+v", o)
				}
			}
			f.append(tierLine("codex", 0, "turn.ended", 7, t0, map[string]any{"reason": "stop"}))
			if o := f.observe(t0); o.State != decide.Idle || o.ErrorClass != decide.ErrNone {
				t.Errorf("later success at same time: %+v", o)
			}
		})
	}
}

func TestReopenLimitReset(t *testing.T) {
	for _, kind := range []string{"unknown", "future", "due", "used"} {
		t.Run(kind, func(t *testing.T) {
			f, target := limitedFixture(t, "answer")
			now := t0.Add(time.Hour)
			want := decide.ObservedResetDue
			switch kind {
			case "unknown":
				f.one(tierLine(harness, 1, "limits.observed", 4, now, windows(now, 50, 30, time.Hour)))
				want = decide.ObservedResetNone
			case "future":
				now = t0.Add(30 * time.Minute)
				want = decide.ObservedResetNone
			case "used":
				f.observe(now)
				if _, _, err := f.a.claimLimit(now); err != nil {
					t.Fatal(err)
				}
				want = decide.ObservedResetUsed
			}
			f.both(harness, "session.ended", 5, now, nil, nil)
			if o := f.observe(now); !o.Gone || o.State != decide.Idle {
				t.Fatal(o)
			}
			f.both(harness, "session.started", 6, now, nil, nil)
			o := f.observe(now)
			if o.Gone || o.State != decide.Error || o.ErrorClass != decide.ErrRateLimit || o.IdleUsageLimit ||
				o.ResetUnknown != (kind != "future") || (kind == "future" && !o.ResetsAt.Equal(t0.Add(time.Hour))) ||
				!f.a.observedLimit.Equal(t0.Add(2*time.Minute)) {
				t.Errorf("reopened limit: %+v", o)
			}
			if got := LimitReset(target, f.dir, now); got != want {
				t.Errorf("reset %q, want %q", got, want)
			}
			limit, _, err := f.a.claimLimit(now)
			if kind == "due" {
				if err != nil || !limit.Equal(t0.Add(2*time.Minute)) {
					t.Fatalf("claim %v, %v", limit, err)
				}
				_, _, err = f.a.claimLimit(now)
			}
			if err == nil {
				t.Fatal("accepted a wake without an unused reset")
			}
		})
	}
}

func TestReopenErrorSequence(t *testing.T) {
	f := newLimitsFixture(t, "codex")
	failed := map[string]any{"reason": "error"}
	policy := map[string]any{"reason": "error", "error": "cyber_policy"}
	f.both("codex", "turn.started", 0, t0.Add(time.Second), nil, nil)
	f.both("codex", "turn.ended", 1, t0, failed, policy)
	f.both("codex", "session.ended", 2, t0, nil, nil)
	f.both("codex", "session.started", 3, t0, nil, nil)
	if o := f.observe(t0); o.ErrorClass != decide.ErrRestricted {
		t.Fatalf("earlier clock on the matching end: %+v", o)
	}
	f.append(tierLine("codex", 0, "turn.ended", 6, t0, failed))
	for range 2 {
		if o := f.observe(t0); o.State != decide.Error || o.ErrorClass != decide.ErrUnknown {
			t.Fatalf("earlier restriction at the same time: %+v", o)
		}
	}
	f.one(tierLine("codex", 1, "turn.ended", 6, t0, map[string]any{"reason": "error", "error": "usage_limit_exceeded"}))
	if o := f.observe(t0); o.ErrorClass != decide.ErrRateLimit || !o.ResetUnknown {
		t.Fatalf("later limit: %+v", o)
	}
}

func TestReopenWithoutLimits(t *testing.T) {
	for _, configured := range []bool{false, true} {
		f := newLimitsFixture(t, harness)
		if !configured {
			f.a.limitsFile = ""
		}
		if err := os.Remove(f.limits); err != nil {
			t.Fatal(err)
		}
		f.append(line("turn.ended", 1, t0, map[string]any{"reason": "error"}), line("session.ended", 2, t0, nil), line("session.started", 3, t0, nil))
		if o := f.observe(t0); o.Gone || o.State != decide.Idle {
			t.Fatalf("configured %v: %+v", configured, o)
		}
	}
}

func TestReopenBeyondEvidenceTail(t *testing.T) {
	f := newLimitsFixture(t, harness)
	f.both(harness, "turn.ended", 1, t0, map[string]any{"reason": "error"}, map[string]any{"reason": "error", "error": "rate_limit"})
	f.both(harness, "session.ended", 2, t0, nil, nil)
	f.observe(t0)
	f.append(strings.Repeat(" ", MaxReadPerCheck)+"\n", line("session.started", 3, t0, nil))
	f.one(strings.Repeat(" ", MaxReadPerCheck)+"\n", tierLine(harness, 1, "session.started", 3, t0, nil))
	if o := f.observe(t0); o.State != decide.Unknown {
		t.Fatalf("backlog: %+v", o)
	}
	for range 2 {
		if o := f.observe(t0); o.State != decide.Error || o.ErrorClass != decide.ErrRateLimit || !o.ResetUnknown {
			t.Fatalf("end outside the bounded read: %+v", o)
		}
	}
}

func TestReopenRecoversOlderCursors(t *testing.T) {
	f := newLimitsFixture(t, "codex")
	f.both("codex", "turn.ended", 0, t0, map[string]any{"reason": "error", "turn_id": "first"}, map[string]any{"reason": "error", "error": "cyber_policy"})
	f.both("codex", "session.ended", 1, t0, nil, nil)
	legacyClose(t, f, idToken("first"))
	f.both("codex", "session.started", 2, t0, nil, nil)
	if o := f.observe(t0); o.Gone || o.ErrorClass != decide.ErrRestricted || o.ErrorTurn != idToken("first") {
		t.Fatal(o)
	}
	for _, seq := range []*int64{f.a.load().ErrorSeq, f.a.loadLimits().ErrorSeq} {
		if seq == nil || *seq != 0 {
			t.Fatal("missing sequence zero")
		}
	}
}

func TestReopenHeartbeat(t *testing.T) {
	for _, kind := range []string{"missing", "due", "restricted", "delayed"} {
		t.Run(kind, func(t *testing.T) {
			now := t0.Add(time.Hour)
			var f *limitsFixture
			policy := tierLine("codex", 1, "turn.ended", 3, now, map[string]any{"reason": "error", "error": "cyber_policy"})
			switch kind {
			case "restricted", "delayed":
				f = newLimitsFixture(t, "codex")
				f.append(tierLine("codex", 0, "turn.ended", 3, now, map[string]any{"reason": "error", "turn_id": "blocked"}))
				if kind == "restricted" {
					f.one(policy)
				}
			default:
				f, _ = limitedFixture(t, "answer")
				if kind == "missing" {
					if err := os.Remove(f.limits); err != nil {
						t.Fatal(err)
					}
				}
			}
			f.append(tierLine(f.a.harness, 0, "session.ended", 4, now, nil), tierLine(f.a.harness, 0, "session.started", 5, now, nil))
			o := f.observe(now)
			if kind == "missing" && o.State != decide.Idle || kind == "due" && o.ErrorClass != decide.ErrRateLimit {
				t.Fatal(o)
			}
			f.append(tierLine(f.a.harness, 0, "session.heartbeat", 7, now, nil))
			if kind == "delayed" {
				if o := f.observe(now); o.State != decide.Error || o.ErrorClass != decide.ErrUnknown {
					t.Fatal(o)
				}
				f.one(policy)
			}
			for range 2 {
				o = f.observe(now)
				if kind == "restricted" || kind == "delayed" {
					if o.ErrorClass != decide.ErrRestricted || o.ErrorTurn != idToken("blocked") {
						t.Fatal(o)
					}
				} else if o.State != decide.Active || !f.a.observedLimit.IsZero() {
					t.Fatalf("working after reopen: %+v", o)
				}
			}
			f.append(tierLine(f.a.harness, 0, "attention.needed", 8, now, map[string]any{"kind": "idle"}))
			o = f.observe(now)
			switch kind {
			case "missing":
				if o.State != decide.Idle {
					t.Fatalf("an idle notice after the heartbeat: %+v", o)
				}
			case "due":
				if o.ErrorClass != decide.ErrRateLimit || f.a.load().Phase != "reopened_failed" {
					t.Fatalf("an idle notice after the heartbeat: %+v, phase %q", o, f.a.load().Phase)
				}
			default:
				if o.ErrorClass != decide.ErrRestricted {
					t.Fatalf("an idle notice after the heartbeat: %+v", o)
				}
			}
		})
	}
}

func legacyClose(t *testing.T, f *limitsFixture, turn string) {
	t.Helper()
	if o := f.observe(t0); !o.Gone {
		t.Fatal(o)
	}
	events, limits := f.a.load(), f.a.loadLimits()
	events.Phase, events.TurnID, events.ErrorSeq, limits.ErrorSeq = "ended", turn, nil, nil
	if err := f.a.save(events); err != nil {
		t.Fatal(err)
	}
	if err := f.a.saveLimits(limits); err != nil {
		t.Fatal(err)
	}
}

func TestReopenLegacyOutsideWindow(t *testing.T) {
	for _, order := range []string{"matched", "delayed"} {
		t.Run(order, func(t *testing.T) {
			f := newLimitsFixture(t, "codex")
			f.append(tierLine("codex", 0, "turn.ended", 1, t0, map[string]any{"reason": "error"}), tierLine("codex", 0, "session.ended", 2, t0, nil))
			policy := tierLine("codex", 1, "turn.ended", 1, t0, map[string]any{"reason": "error", "error": "cyber_policy"})
			if order == "matched" {
				f.one(policy)
			}
			legacyClose(t, f, idToken("previous"))
			unrelated := lineFor(other, 0, "session.heartbeat", 1, t0, nil)
			f.append(strings.Repeat(unrelated, MaxReadPerCheck/len(unrelated)+1), tierLine("codex", 0, "session.started", 3, t0, nil))
			if o := f.observe(t0); o.State != decide.Unknown {
				t.Fatal(o)
			}
			for i := range 3 {
				if i == 1 && order == "delayed" {
					f.one(policy)
				}
				if i == 2 {
					f.append(tierLine("codex", 0, "session.heartbeat", 4, t0, nil))
				}
				o := f.observe(t0)
				if o.Gone || o.State != decide.Unknown || o.ErrorTurn != "" {
					t.Fatalf("ambiguous legacy end: %+v", o)
				}
			}
			f.append(tierLine("codex", 0, "turn.ended", 6, t0, map[string]any{"reason": "stop"}))
			if o := f.observe(t0); o.State != decide.Idle {
				t.Fatal(o)
			}
		})
	}
}

func TestReopenLegacyInheritedID(t *testing.T) {
	f := newLimitsFixture(t, "codex")
	policy := map[string]any{"reason": "error", "error": "cyber_policy"}
	f.both("codex", "turn.ended", 1, t0, map[string]any{"reason": "error", "turn_id": "first"}, policy)
	f.both("codex", "session.ended", 2, t0, nil, nil)
	f.both("codex", "session.started", 3, t0, nil, nil)
	f.both("codex", "turn.ended", 5, t0, map[string]any{"reason": "error"}, policy)
	f.both("codex", "session.ended", 6, t0, nil, nil)
	legacyClose(t, f, idToken("first"))
	for range 2 {
		if o := f.observe(t0); o.ErrorClass != decide.ErrRestricted || o.ErrorTurn == "" || o.ErrorTurn == idToken("first") {
			t.Fatal(o)
		}
	}
}

func TestReopenSuccessfulCloseReadOnce(t *testing.T) {
	for _, kind := range []string{"legacy", "current"} {
		t.Run(kind, func(t *testing.T) {
			f := newLimitsFixture(t, harness)
			f.append(line("turn.ended", 1, t0, map[string]any{"reason": "stop"}), line("session.ended", 2, t0, nil))
			if kind == "legacy" {
				legacyClose(t, f, "")
			}
			if o := f.observe(t0); !o.Gone {
				t.Fatal(o)
			}
			f.a.now = func() time.Time {
				t.Fatal("replayed an unchanged close")
				return t0
			}
			s := f.a.load()
			file, err := os.Open(f.file)
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			if ok, err := f.a.read(file, s.Size, &s); err != nil || !ok {
				t.Fatal(ok, err)
			}
			f.append(line("session.started", 3, t0, nil))
			if o := f.observe(t0); o.State != decide.Idle || o.Gone {
				t.Fatal(o)
			}
		})
	}
}

func TestReopenLegacyLimitsRecoveryOnce(t *testing.T) {
	for _, kind := range []string{"outside window", "recoverable", "ambiguous"} {
		t.Run(kind, func(t *testing.T) {
			f := newLimitsFixture(t, "codex")
			policy := map[string]any{"reason": "error", "error": "cyber_policy"}
			f.both("codex", "turn.ended", 0, t0, map[string]any{"reason": "error", "turn_id": "first"}, policy)
			f.both("codex", "session.ended", 1, t0, nil, nil)
			if kind == "outside window" {
				unrelated := lineFor(other, 1, "session.heartbeat", 1, t0, nil)
				f.one(strings.Repeat(unrelated, MaxReadPerCheck/len(unrelated)+1))
				f.observe(t0)
			}
			f.both("codex", "session.started", 2, t0, nil, nil)
			if o := f.observe(t0); o.ErrorClass != decide.ErrRestricted {
				t.Fatal(o)
			}
			legacy := f.a.loadLimits()
			legacy.ErrorSeq = nil
			if kind == "ambiguous" {
				legacy.ErrorAt = t0.Add(-time.Second)
			}
			if err := f.a.saveLimits(legacy); err != nil {
				t.Fatal(err)
			}
			record := func() string {
				b, err := os.ReadFile(f.a.limitsStatePath())
				if err != nil {
					t.Fatal(err)
				}
				return string(b)
			}
			check := func(o decide.Observation) {
				t.Helper()
				want := decide.ErrUnknown
				if kind == "recoverable" {
					want = decide.ErrRestricted
				}
				if o.State != decide.Error || o.ErrorClass != want || o.Gone {
					t.Fatal(o)
				}
			}
			peek := func() {
				t.Helper()
				before := record()
				o, err := f.a.Peek(t.Context())
				if err != nil || record() != before {
					t.Fatalf("peek changed the limits record or failed: %v", err)
				}
				check(o)
			}
			peek()
			check(f.observe(t0))
			saved := f.a.loadLimits()
			if saved.ErrorClass != legacy.ErrorClass || !saved.ErrorAt.Equal(legacy.ErrorAt) || (saved.ErrorSeq != nil) != (kind == "recoverable") {
				t.Fatal(saved)
			}
			for _, keep := range []bool{false, true} {
				f.a.now = func() time.Time {
					t.Errorf("replayed unchanged limits with keep=%v", keep)
					return t0
				}
				if _, caughtUp, err := f.a.readLimits(keep); err != nil || !caughtUp {
					t.Fatal(caughtUp, err)
				}
			}
			f.a.CheckAt(t0)
			peek()
			check(f.observe(t0))
			f.both("codex", "turn.ended", 5, t0, map[string]any{"reason": "error", "turn_id": "second"}, policy)
			if o := f.observe(t0); o.ErrorClass != decide.ErrRestricted || o.ErrorTurn != idToken("second") {
				t.Fatal(o)
			}
			f.both("codex", "turn.ended", 7, t0, map[string]any{"reason": "stop"}, map[string]any{"reason": "stop"})
			if o := f.observe(t0); o.State != decide.Idle || o.ErrorClass != decide.ErrNone {
				t.Fatal(o)
			}
		})
	}
}
