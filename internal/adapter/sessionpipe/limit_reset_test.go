package sessionpipe

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
)

func limitedFixture(t *testing.T, mode string) (*limitsFixture, config.Sessionpipe) {
	t.Helper()
	f := newLimitsFixture(t, harness)
	f.a.wake, f.a.cli, f.a.ackWindow = true, os.Args[0], 5*time.Second
	f.a.extraEnv = []string{"FAKE_SESSIONPIPE=" + mode, "FAKE_SESSIONPIPE_LOG=" + f.dir + ".log"}
	f.both(harness, "turn.started", 1, t0, nil, nil)
	f.one(tierLine(harness, 1, "limits.observed", 2, t0.Add(time.Minute), windows(t0, 100, 40, time.Hour)))
	f.both(harness, "turn.ended", 3, t0.Add(2*time.Minute), map[string]any{"reason": "error"}, map[string]any{"reason": "error", "error": "rate_limit"})
	return f, config.Sessionpipe{Session: harness + ":" + session, EventsFile: f.file, LimitsFile: f.limits}
}

func observeAt(t *testing.T, f *limitsFixture, at time.Time) decide.Observation {
	t.Helper()
	f.a.CheckAt(at)
	o, err := f.a.Observe(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func TestLimitResetIsDueOnceForEachLimit(t *testing.T) {
	after := t0.Add(61 * time.Minute)
	for _, tc := range []struct {
		mode       string
		notStarted bool
		failed     bool
		want       decide.ObservedReset
	}{
		{"answer", false, false, decide.ObservedResetUsed},
		{"fail", false, true, decide.ObservedResetUsed},
		{"refuse:harness", true, true, decide.ObservedResetDue},
		{"nodaemon", true, true, decide.ObservedResetDue},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			f, target := limitedFixture(t, tc.mode)
			if o := observeAt(t, f, t0.Add(30*time.Minute)); o.ErrorClass != decide.ErrRateLimit || o.ResetsAt.IsZero() {
				t.Fatalf("before the reset: %+v", o)
			}
			if got := LimitReset(target, f.dir, t0.Add(30*time.Minute)); got != decide.ObservedResetNone {
				t.Fatalf("before the reset: %q", got)
			}
			observeAt(t, f, after)
			if got := LimitReset(target, f.dir, after); got != decide.ObservedResetDue {
				t.Fatalf("after the reset: %q", got)
			}
			err := f.a.Send(t.Context(), "Fictional wake text.", adapter.ModeAuto)
			var notStarted adapter.ErrNotStarted
			if (err != nil) != tc.failed || errors.As(err, &notStarted) != tc.notStarted {
				t.Fatalf("send: %v", err)
			}
			for _, at := range []time.Time{after, after.Add(48 * time.Hour)} {
				if got := LimitReset(target, f.dir, at); got != tc.want {
					t.Errorf("after the send, at %s: %q, want %q", at, got, tc.want)
				}
			}
			f.both(harness, "turn.started", 4, after.Add(time.Hour), nil, nil)
			if o := observeAt(t, f, after.Add(time.Hour)); o.State != decide.Active {
				t.Fatalf("the person continued: %+v", o)
			}
			if got := LimitReset(target, f.dir, after.Add(time.Hour)); got != decide.ObservedResetNone {
				t.Errorf("the person continued: %q", got)
			}
			again := after.Add(2 * time.Hour)
			f.one(tierLine(harness, 1, "limits.observed", 5, again, windows(again, 100, 40, time.Hour)))
			f.both(harness, "turn.ended", 6, again.Add(time.Minute), map[string]any{"reason": "error"}, map[string]any{"reason": "error", "error": "rate_limit"})
			observeAt(t, f, again.Add(61*time.Minute))
			if got := LimitReset(target, f.dir, again.Add(61*time.Minute)); got != decide.ObservedResetDue {
				t.Errorf("the next limit: %q", got)
			}
		})
	}
}

func TestLimitResetNeedsAKnownResetThatPassed(t *testing.T) {
	after := t0.Add(61 * time.Minute)
	reading := func(reset any) map[string]any {
		return map[string]any{"windows": []map[string]any{
			{"id": "five_hour", "used_percent": 100, "resets_at": t0.Add(time.Hour).Format(time.RFC3339)},
			{"id": "seven_day", "used_percent": 100, "resets_at": reset},
		}}
	}
	for name, tc := range map[string]struct {
		class string
		data  map[string]any
		want  decide.ObservedReset
	}{
		"both windows reset":                  {"rate_limit", reading(t0.Add(50 * time.Minute).Format(time.RFC3339)), decide.ObservedResetDue},
		"the other window has no reset":       {"rate_limit", reading(""), decide.ObservedResetNone},
		"the other window resets later":       {"rate_limit", reading(t0.Add(72 * time.Hour).Format(time.RFC3339)), decide.ObservedResetNone},
		"the other reset is too far to trust": {"rate_limit", reading(t0.Add(400 * 24 * time.Hour).Format(time.RFC3339)), decide.ObservedResetNone},
		"no window is spent":                  {"rate_limit", windows(t0, 20, 40, time.Hour), decide.ObservedResetNone},
		"reset before the turn ended":         {"rate_limit", windows(t0, 100, 40, time.Minute), decide.ObservedResetNone},
		"sign-in error":                       {"authentication_failed", windows(t0, 100, 40, time.Hour), decide.ObservedResetNone},
		"a class that is not listed":          {"fictional_class", windows(t0, 100, 40, time.Hour), decide.ObservedResetNone},
	} {
		f := newLimitsFixture(t, harness)
		f.one(tierLine(harness, 1, "limits.observed", 1, t0, tc.data))
		f.both(harness, "turn.ended", 2, t0.Add(2*time.Minute), map[string]any{"reason": "error"}, map[string]any{"reason": "error", "error": tc.class})
		observeAt(t, f, after)
		target := config.Sessionpipe{Session: harness + ":" + session, EventsFile: f.file, LimitsFile: f.limits}
		if got := LimitReset(target, f.dir, after); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
		target.LimitsFile = ""
		if got := LimitReset(target, f.dir, after); got != decide.ObservedResetNone {
			t.Errorf("%s, without a limits file: %q", name, got)
		}
	}
}

func TestLimitWakeIsClaimedBeforeTheCommandRuns(t *testing.T) {
	after := t0.Add(61 * time.Minute)
	f, target := limitedFixture(t, "answer")
	observeAt(t, f, after)
	_, undo, err := f.a.claimLimit(after)
	if err != nil {
		t.Fatal(err)
	}
	if got := LimitReset(target, f.dir, after); got != decide.ObservedResetUsed {
		t.Fatalf("looptender stopped between the claim and the command: %q", got)
	}
	undo()
	if got := LimitReset(target, f.dir, after); got != decide.ObservedResetDue {
		t.Fatalf("the claim was taken back: %q", got)
	}
	f.a.cli = f.dir + "/missing-program"
	var notStarted adapter.ErrNotStarted
	if err := f.a.Send(t.Context(), "Fictional wake text.", adapter.ModeAuto); !errors.As(err, &notStarted) {
		t.Fatalf("a missing program: %v", err)
	}
	if got := LimitReset(target, f.dir, after); got != decide.ObservedResetDue {
		t.Fatalf("a program that never ran used the wake: %q", got)
	}
}

func TestALimitOutlastsTheSilenceAfterIt(t *testing.T) {
	f, _ := limitedFixture(t, "answer")
	for _, silent := range []time.Duration{5 * time.Minute, 30 * time.Minute, 90 * time.Minute, 72 * time.Hour} {
		if o := observeAt(t, f, t0.Add(silent)); o.State != decide.Error || o.ErrorClass != decide.ErrRateLimit {
			t.Errorf("silent for %s: %s %s", silent, o.State, o.ErrorClass)
		}
	}
	for name, class := range map[string]string{"sign-in error": "authentication_failed", "a class that is not listed": "fictional_class"} {
		f := newLimitsFixture(t, harness)
		f.both(harness, "turn.ended", 1, t0, map[string]any{"reason": "error"}, map[string]any{"reason": "error", "error": class})
		if o := observeAt(t, f, t0.Add(30*time.Minute)); o.State != decide.Unknown {
			t.Errorf("%s, silent: %s %s", name, o.State, o.ErrorClass)
		}
	}
	quiet := newLimitsFixture(t, harness)
	quiet.one(tierLine(harness, 1, "limits.observed", 1, t0, windows(t0, 100, 40, time.Hour)))
	quiet.both(harness, "turn.ended", 2, t0, map[string]any{"reason": "stop"}, map[string]any{"reason": "stop"})
	if o := observeAt(t, quiet, t0.Add(30*time.Minute)); o.State != decide.Unknown {
		t.Errorf("an idle session, silent: %s", o.State)
	}
	f.both(harness, "turn.started", 4, t0.Add(73*time.Hour), nil, nil)
	if o := observeAt(t, f, t0.Add(74*time.Hour)); o.State != decide.Unknown {
		t.Errorf("a later turn that went silent: %s", o.State)
	}
}

func TestTheWakeForALimitWaitsForAChatThatListens(t *testing.T) {
	after := t0.Add(61 * time.Minute)
	f, target := limitedFixture(t, "answer")
	observeAt(t, f, after)
	listening := f.a.extraEnv
	f.a.extraEnv = append(slices.Clone(listening), `FAKE_SESSIONPIPE_STATUS={"version":"0.22.1","waiting":[]}`)
	log := f.dir + ".log"
	for i := range 3 {
		at := after.Add(time.Duration(i) * time.Minute)
		f.a.CheckAt(at)
		if _, heldBack := f.a.WakeHeldBack(t.Context()); !heldBack {
			t.Fatalf("look %d: a chat that is not listening is not held back", i)
		}
		var notStarted adapter.ErrNotStarted
		if err := f.a.Send(t.Context(), "Fictional wake text.", adapter.ModeAuto); !errors.As(err, &notStarted) {
			t.Fatalf("send %d: %v", i, err)
		}
		if _, err := os.Stat(log); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("send %d: sessionpipe ask was run: %v", i, err)
		}
		if got := LimitReset(target, f.dir, at); got != decide.ObservedResetDue {
			t.Fatalf("send %d: a wake that was not sent is %q, want still due", i, got)
		}
		if held, outcome, _, _ := WakeHold(f.dir, target, at, time.Hour); held {
			t.Fatalf("send %d: the next wake is held (%s)", i, outcome)
		}
	}
	silent := f.a.extraEnv
	f.a.extraEnv = listening
	f.a.CheckAt(after.Add(3 * time.Minute))
	if err := f.a.Send(t.Context(), "Fictional wake text.", adapter.ModeAuto); err != nil {
		t.Fatalf("once the chat listens: %v", err)
	}
	if _, err := os.Stat(log); err != nil {
		t.Fatalf("once the chat listens, sessionpipe ask was not run: %v", err)
	}
	if got := LimitReset(target, f.dir, after.Add(3*time.Minute)); got != decide.ObservedResetUsed {
		t.Fatalf("after the wake: %q, want used", got)
	}
	f.a.extraEnv = silent
	if _, heldBack := f.a.WakeHeldBack(t.Context()); !heldBack {
		t.Fatal("a later look is not held back")
	}
	if got := LimitReset(target, f.dir, after.Add(4*time.Minute)); got != decide.ObservedResetUsed {
		t.Fatalf("a later look gave the limit a second wake: %q", got)
	}
}

func TestResetWakeRequiresIntactEvidence(t *testing.T) {
	after := t0.Add(61 * time.Minute)
	for _, damage := range []string{"answered", "broken ask", "partial ask", "missing limit", "zero limit", "broken limits", "missing limits", "changed turn", "later reset"} {
		t.Run(damage, func(t *testing.T) {
			f, target := limitedFixture(t, "answer")
			observeAt(t, f, after)
			if got := LimitReset(target, f.dir, after); got != decide.ObservedResetDue {
				t.Fatalf("first decision: %q", got)
			}
			log := f.dir + ".log"
			path := f.a.askPath()
			switch damage {
			case "answered", "broken ask", "partial ask", "missing limit", "zero limit":
				if err := f.a.Send(t.Context(), "First wake.", adapter.ModeAuto); err != nil {
					t.Fatal(err)
				}
				if err := os.Remove(log); err != nil {
					t.Fatal(err)
				}
				if damage != "answered" {
					data := "{"
					switch damage {
					case "partial ask":
						data = "{}"
					case "missing limit":
						data = `{"startedAt":"2026-11-12T12:00:00Z","outcome":"starting"}`
					case "zero limit":
						data = `{"startedAt":"2026-11-12T12:00:00Z","outcome":"starting","limitAt":"0001-01-01T00:00:00Z"}`
					}
					if err := os.WriteFile(path, []byte(data), 0600); err != nil {
						t.Fatal(err)
					}
					if got := LimitReset(target, f.dir, after.Add(48*time.Hour)); got != decide.ObservedResetUnreadable {
						t.Errorf("a damaged wake record gave %q, want unreadable", got)
					}
				}
			default:
				path = f.a.limitsStatePath()
				s := f.a.loadLimits()
				switch damage {
				case "broken limits":
					if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
						t.Fatal(err)
					}
				case "missing limits":
					if err := os.Remove(path); err != nil {
						t.Fatal(err)
					}
				case "changed turn", "later reset":
					if damage == "changed turn" {
						s.ErrorAt = s.ErrorAt.Add(time.Second)
					} else {
						for i := range s.Windows {
							s.Windows[i].ResetsAt = after.Add(time.Hour)
						}
					}
					if err := f.a.saveLimits(s); err != nil {
						t.Fatal(err)
					}
				}
			}
			before, _ := os.ReadFile(path)
			var stopped adapter.ErrNotStarted
			if err := f.a.Send(t.Context(), "Do not deliver.", adapter.ModeAuto); !errors.As(err, &stopped) {
				t.Errorf("send: %v", err)
			}
			if _, err := os.Stat(log); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("ask ran: %v", err)
			}
			if path == f.a.askPath() && damage != "answered" {
				f.a.listens = func(context.Context) string { return CodeNotListening }
				f.a.WakeHeldBack(t.Context())
			}
			if got, _ := os.ReadFile(path); !slices.Equal(got, before) {
				t.Error("evidence was overwritten")
			}
		})
	}
}

func TestLimitClaimUndoKeepsANewerRecord(t *testing.T) {
	f, target := limitedFixture(t, "answer")
	after := t0.Add(61 * time.Minute)
	observeAt(t, f, after)
	limit, undo, err := f.a.claimLimit(after)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.a.claimLimit(after.Add(time.Second)); err == nil {
		t.Fatal("second claim succeeded")
	}
	newer := askRecord{StartedAt: after.Add(time.Minute), Outcome: "answered", LimitAt: limit}
	if err := f.a.saveAsk(newer); err != nil {
		t.Fatal(err)
	}
	undo()
	if got := LimitReset(target, f.dir, after.Add(time.Hour)); got != decide.ObservedResetUsed {
		t.Fatalf("undo lost the newer wake: %q", got)
	}
	if r, ok := f.a.loadAsk(); !ok || r.Outcome != newer.Outcome || !r.StartedAt.Equal(newer.StartedAt) {
		t.Fatalf("newer record changed: %+v", r)
	}
}

func TestAnIdleWakeWaitsForALimitRecordItCanConfirm(t *testing.T) {
	after := t0.Add(61 * time.Minute)
	for _, name := range []string{"behind", "unreadable"} {
		t.Run(name, func(t *testing.T) {
			f, target := limitedFixture(t, "answer")
			observeAt(t, f, t0.Add(30*time.Minute))
			log := f.dir + ".log"
			f.append(tierLine(harness, 0, "turn.started", 4, after, nil))
			f.append(tierLine(harness, 0, "turn.ended", 5, after.Add(time.Minute), map[string]any{"reason": "stop"}))
			if name == "unreadable" {
				if err := os.Chmod(f.limits, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			check := after.Add(2 * time.Minute)
			if o := observeAt(t, f, check); o.State != decide.Idle || o.IdleUsageLimit {
				t.Fatalf("the session after its next turn: %+v", o)
			}
			if got := LimitReset(target, f.dir, check); got != decide.ObservedResetDue {
				t.Fatalf("the saved record before the file reads again: %q", got)
			}
			var stopped adapter.ErrNotStarted
			if err := f.a.Send(t.Context(), "Fictional idle wake.", adapter.ModeAuto); !errors.As(err, &stopped) || stopped.Reason != ReasonLimitUnconfirmed {
				t.Fatalf("an idle wake with an unconfirmed limit: %v", err)
			}
			if _, err := os.Stat(log); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("ask ran: %v", err)
			}
			if _, err := os.Stat(f.a.askPath()); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("a wake record was written: %v", err)
			}
			if err := os.Chmod(f.limits, 0o600); err != nil {
				t.Fatal(err)
			}
			f.one(tierLine(harness, 1, "turn.started", 4, after, nil), tierLine(harness, 1, "turn.ended", 5, after.Add(time.Minute), map[string]any{"reason": "stop"}))
			next := check.Add(time.Minute)
			if o := observeAt(t, f, next); o.State != decide.Idle {
				t.Fatalf("the next check: %+v", o)
			}
			if err := f.a.Send(t.Context(), "Fictional idle wake.", adapter.ModeAuto); err != nil {
				t.Fatalf("the next check did not send: %v", err)
			}
			if sent, err := os.ReadFile(log); err != nil || !strings.Contains(string(sent), "Fictional idle wake.") {
				t.Fatalf("ask did not run with the wake: %q, %v", sent, err)
			}
			if r, ok := f.a.loadAsk(); !ok || !r.LimitAt.IsZero() {
				t.Fatalf("an idle wake used a limit: %+v", r)
			}
		})
	}
}
