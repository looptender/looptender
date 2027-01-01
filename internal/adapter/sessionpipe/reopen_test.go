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
	f.observe(t0)
	events, limits := f.a.load(), f.a.loadLimits()
	events.Phase, events.ErrorSeq, limits.ErrorSeq = "ended", nil, nil
	if err := f.a.save(events); err != nil {
		t.Fatal(err)
	}
	if err := f.a.saveLimits(limits); err != nil {
		t.Fatal(err)
	}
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
