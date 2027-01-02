package sessionpipe

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
)

type limitsFixture struct {
	*fixture
	limits string
	dir    string
}

func newLimitsFixture(t *testing.T, harnessName string) *limitsFixture {
	t.Helper()
	dir := t.TempDir()
	events, limits := filepath.Join(dir, "events.jsonl"), filepath.Join(dir, "limits.jsonl")
	for _, file := range []string{events, limits} {
		if err := os.WriteFile(file, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	state := filepath.Join(dir, "state", "targets", "primary")
	a := New(config.Sessionpipe{Session: harnessName + ":" + session, EventsFile: events, LimitsFile: limits}, state)
	a.CheckAt(t0)
	return &limitsFixture{fixture: &fixture{t: t, file: events, a: a}, limits: limits, dir: state}
}

func tierLine(harnessName string, tier int, typ string, seq int, at time.Time, data map[string]any) string {
	out := lineFor(session, tier, typ, seq, at, data)
	if harnessName == harness {
		return out
	}
	return strings.Replace(out, `"name":"`+harness+`"`, `"name":"`+harnessName+`"`, 1)
}

func (f *limitsFixture) both(harnessName, typ string, seq int, at time.Time, zero, one map[string]any) {
	f.t.Helper()
	f.append(tierLine(harnessName, 0, typ, seq, at, zero))
	f.one(tierLine(harnessName, 1, typ, seq, at, one))
}

func (f *limitsFixture) one(lines ...string) {
	f.t.Helper()
	w, err := os.OpenFile(f.limits, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		f.t.Fatal(err)
	}
	defer w.Close()
	if _, err := w.WriteString(strings.Join(lines, "")); err != nil {
		f.t.Fatal(err)
	}
}

func windows(at time.Time, fiveHour, sevenDay float64, fiveHourReset time.Duration) map[string]any {
	return map[string]any{"windows": []map[string]any{
		{"id": "five_hour", "used_percent": fiveHour, "window_minutes": 300, "resets_at": at.Add(fiveHourReset).Format("2006-01-02T15:04:05.000Z")},
		{"id": "seven_day", "used_percent": sevenDay, "window_minutes": 10080, "resets_at": at.Add(90 * time.Hour).Format("2006-01-02T15:04:05.000Z")},
	}, "plan": secret, "account_id": secret}
}

func TestHarnessClassTable(t *testing.T) {
	for _, tc := range []struct {
		harness, class string
		want           decide.ErrorClass
	}{
		{"claude-code", "rate_limit", decide.ErrRateLimit},
		{"claude-code", "authentication_failed", decide.ErrAuth},
		{"claude-code", "billing_error", decide.ErrUnknown},
		{"claude-code", "invalid_request", decide.ErrUnknown},
		{"claude-code", "server_error", decide.ErrUnknown},
		{"claude-code", "max_output_tokens", decide.ErrUnknown},
		{"claude-code", "unknown", decide.ErrUnknown},
		{"claude-code", "usage_limit_exceeded", decide.ErrUnknown},
		{"claude-code", "Rate_Limit", decide.ErrUnknown},
		{"claude-code", " rate_limit", decide.ErrUnknown},
		{"claude-code", "rate_limit: " + secret, decide.ErrUnknown},
		{"claude-code", "", decide.ErrUnknown},
		{"codex", "usage_limit_exceeded", decide.ErrRateLimit},
		{"codex", "server_overloaded", decide.ErrOverloaded},
		{"codex", "unauthorized", decide.ErrAuth},
		{"codex", "cyber_policy", decide.ErrRestricted},
		{"codex", "rate_limit", decide.ErrUnknown},
		{"codex", "context_window_exceeded", decide.ErrUnknown},
		{"codex", "other", decide.ErrUnknown},
		{"gemini-cli", "rate_limit", decide.ErrUnknown},
		{"opencode", "usage_limit_exceeded", decide.ErrUnknown},
		{"", "rate_limit", decide.ErrUnknown},
	} {
		if got := HarnessClass(tc.harness, tc.class); got != tc.want {
			t.Errorf("%s %q maps to %q, want %q", tc.harness, tc.class, got, tc.want)
		}
	}
	for harnessName, classes := range MappedHarnessClasses() {
		for class, mapped := range classes {
			declined := strings.Contains(class, "policy") || strings.Contains(class, "refus") || strings.Contains(class, "restrict")
			if declined && !decide.Declined(mapped) {
				t.Errorf("%s %q is a refusal or policy class and maps to %q", harnessName, class, mapped)
			}
			if !knownClass(string(mapped)) {
				t.Errorf("%s %q maps to %q, which the limits record would not keep", harnessName, class, mapped)
			}
		}
	}
}

func TestTierOneFileGivesTheClassOfTheErroredTurn(t *testing.T) {
	at := func(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }
	for _, tc := range []struct {
		name         string
		harness      string
		class        any
		reading      map[string]any
		want         decide.ErrorClass
		reset        time.Duration
		resetUnknown bool
		window       string
	}{
		{"claude code at a limit, five-hour window spent", harness, "rate_limit", windows(t0, 100, 41.5, 3*time.Hour), decide.ErrRateLimit, 3 * time.Hour, false, "five_hour"},
		{"both windows spent waits for the later reset", harness, "rate_limit", windows(t0, 100, 100, 3*time.Hour), decide.ErrRateLimit, 90 * time.Hour, false, "seven_day"},
		{"a limit with no window spent has no reset time", harness, "rate_limit", windows(t0, 80, 41.5, 3*time.Hour), decide.ErrRateLimit, 0, true, ""},
		{"a limit with no reading has no reset time", harness, "rate_limit", nil, decide.ErrRateLimit, 0, true, ""},
		{"a spent window whose reset has passed gives no reset time", harness, "rate_limit", windows(t0, 100, 10, -time.Hour), decide.ErrRateLimit, 0, true, ""},
		{"an unlisted class stays unknown", harness, "server_error", windows(t0, 100, 100, 3*time.Hour), decide.ErrUnknown, 0, false, ""},
		{"words in the class stay unknown", harness, secret, nil, decide.ErrUnknown, 0, false, ""},
		{"a class that is not a string stays unknown", harness, map[string]any{"type": "rate_limit"}, nil, decide.ErrUnknown, 0, false, ""},
		{"no class stays unknown", harness, nil, windows(t0, 100, 100, 3*time.Hour), decide.ErrUnknown, 0, false, ""},
		{"codex at a limit", "codex", "usage_limit_exceeded", nil, decide.ErrRateLimit, 0, true, ""},
		{"codex policy block is restricted, never a limit", "codex", "cyber_policy", windows(t0, 100, 100, 3*time.Hour), decide.ErrRestricted, 0, false, ""},
		{"another harness's limit word stays unknown", "codex", "rate_limit", windows(t0, 100, 100, 3*time.Hour), decide.ErrUnknown, 0, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLimitsFixture(t, tc.harness)
			f.both(tc.harness, "session.started", 1, at(0), map[string]any{"source": "startup"}, map[string]any{"source": "startup"})
			f.both(tc.harness, "turn.started", 2, at(1), nil, map[string]any{"prompt_chars": 40})
			f.one(tierLine(tc.harness, 1, "tool.started", 3, at(2), map[string]any{"tool": secret, "call_id": secret}),
				tierLine(tc.harness, 1, "tool.ended", 4, at(3), map[string]any{"tool": secret, "ok": false, "error": "rate_limit"}),
				tierLine(tc.harness, 1, "files.changed", 5, at(3), map[string]any{"paths": []string{"/example/" + secret}}))
			if tc.reading != nil {
				f.one(tierLine(tc.harness, 1, "limits.observed", 6, at(4), tc.reading))
			}
			ended := map[string]any{"reason": "error"}
			if tc.class != nil {
				ended["error"] = tc.class
			}
			f.both(tc.harness, "turn.ended", 7, at(5), map[string]any{"reason": "error"}, ended)
			o := f.observe(at(6))
			if o.State != decide.Error || o.ErrorClass != tc.want {
				t.Fatalf("read as %s class %q (limits: %v), want error class %q", o.State, o.ErrorClass, limitsRefusal(f.a), tc.want)
			}
			if o.IdleUsageLimit {
				t.Error("an errored turn reads as an idle usage limit")
			}
			if o.ResetUnknown != tc.resetUnknown {
				t.Errorf("reset unknown is %v, want %v", o.ResetUnknown, tc.resetUnknown)
			}
			wantReset := time.Time{}
			if tc.reset != 0 {
				wantReset = t0.Add(tc.reset)
			}
			if !o.ResetsAt.Equal(wantReset) {
				t.Errorf("resets at %s, want %s", o.ResetsAt, wantReset)
			}
			if o.LimitWindow.Key != tc.window {
				t.Errorf("limit window %q, want %q", o.LimitWindow.Key, tc.window)
			}
			if tc.want == decide.ErrUnknown && (o.Evidence.Code != "unavailable" || !o.ResetsAt.IsZero()) {
				t.Errorf("an unknown class carries evidence %+v and reset %s", o.Evidence, o.ResetsAt)
			}
			record, err := os.ReadFile(filepath.Join(f.dir, LimitsStateFile))
			if err != nil {
				t.Fatal(err)
			}
			for _, kept := range []string{secret, "example-machine", "example-model", "a1b2", "call_id", "paths", "plan"} {
				if strings.Contains(string(record), kept) {
					t.Errorf("the limits record keeps %q: %s", kept, record)
				}
			}
		})
	}
}

func TestWithoutALimitsFileEveryErrorStaysUnknown(t *testing.T) {
	f := newFixture(t)
	f.append(line("session.started", 1, t0, nil), line("turn.started", 2, t0.Add(time.Second), nil),
		line("turn.ended", 3, t0.Add(2*time.Second), map[string]any{"reason": "error"}))
	o := f.observe(t0.Add(3 * time.Second))
	if o.State != decide.Error || o.ErrorClass != decide.ErrUnknown || o.ResetUnknown || !o.ResetsAt.IsZero() {
		t.Fatalf("a loop that did not opt in read %+v", o)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(f.a.statePath()), LimitsStateFile)); !os.IsNotExist(err) {
		t.Fatalf("a loop that did not opt in has a limits record: %v", err)
	}
}

func TestEventsFileStillRefusesTierOneWhenLimitsAreOn(t *testing.T) {
	f := newLimitsFixture(t, harness)
	f.append(lineFor(session, 1, "session.started", 1, t0, nil))
	if _, err := f.a.Observe(t.Context()); !errors.Is(err, ErrNotTierZero) {
		t.Fatalf("a tier-1 line in the tier-0 file: %v, want ErrNotTierZero", err)
	}
}

func TestIdleSessionAtASpentWindowReadsAsAtALimit(t *testing.T) {
	at := func(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }
	start := func(t *testing.T) *limitsFixture {
		f := newLimitsFixture(t, harness)
		f.both(harness, "session.started", 1, at(0), nil, nil)
		f.both(harness, "turn.started", 2, at(1), nil, nil)
		f.both(harness, "turn.ended", 3, at(2), map[string]any{"reason": "stop"}, map[string]any{"reason": "stop"})
		return f
	}
	limited := func(o decide.Observation) bool {
		return o.State == decide.Error && o.ErrorClass == decide.ErrRateLimit && o.IdleUsageLimit
	}
	t.Run("a spent window with a reset ahead", func(t *testing.T) {
		f := start(t)
		if o := f.observe(at(3)); o.State != decide.Idle {
			t.Fatalf("before any reading: %+v", o)
		}
		f.one(tierLine(harness, 1, "limits.observed", 4, at(4), windows(t0, 100, 20, 3*time.Hour)))
		o := f.observe(at(5))
		if !limited(o) || !o.ResetsAt.Equal(t0.Add(3*time.Hour)) || o.LimitWindow.Key != "five_hour" || o.Evidence.Code != "usage_limit_reached" {
			t.Fatalf("a spent window: %+v", o)
		}
		idle := map[string]any{"attention_id": "notif-1", "kind": "idle"}
		f.both(harness, "attention.needed", 5, t0.Add(3*time.Hour+time.Second), idle, idle)
		if o := f.observe(t0.Add(3*time.Hour + 2*time.Second)); o.State != decide.Idle || o.ErrorClass != decide.ErrNone {
			t.Fatalf("after the reset: %+v", o)
		}
	})
	t.Run("a later reading with room clears it", func(t *testing.T) {
		f := start(t)
		f.one(tierLine(harness, 1, "limits.observed", 4, at(4), windows(t0, 100, 20, 3*time.Hour)),
			tierLine(harness, 1, "limits.observed", 5, at(5), windows(t0, 12, 20, 3*time.Hour)))
		if o := f.observe(at(6)); o.State != decide.Idle {
			t.Fatalf("a reading with room: %+v", o)
		}
	})
	t.Run("a turn that ended well after the reading clears it", func(t *testing.T) {
		f := start(t)
		f.one(tierLine(harness, 1, "limits.observed", 4, at(4), windows(t0, 100, 20, 3*time.Hour)))
		f.both(harness, "turn.started", 5, at(5), nil, nil)
		f.both(harness, "turn.ended", 6, at(6), map[string]any{"reason": "stop"}, map[string]any{"reason": "stop"})
		if o := f.observe(at(7)); o.State != decide.Idle {
			t.Fatalf("a turn ended well after the reading: %+v", o)
		}
	})
	t.Run("a reset too far ahead is not believed", func(t *testing.T) {
		f := start(t)
		f.one(tierLine(harness, 1, "limits.observed", 4, at(4), windows(t0, 100, 20, 40*24*time.Hour)))
		if o := f.observe(at(5)); o.State != decide.Idle {
			t.Fatalf("a reset 40 days ahead: %+v", o)
		}
	})
	t.Run("another session's reading is not this session's", func(t *testing.T) {
		f := start(t)
		f.one(lineFor(other, 1, "limits.observed", 4, at(4), windows(t0, 100, 100, 3*time.Hour)))
		if o := f.observe(at(5)); o.State != decide.Idle {
			t.Fatalf("another session's reading: %+v", o)
		}
	})
	t.Run("a working session is not marked", func(t *testing.T) {
		f := start(t)
		f.one(tierLine(harness, 1, "limits.observed", 4, at(4), windows(t0, 100, 20, 3*time.Hour)))
		f.both(harness, "turn.started", 5, at(5), nil, nil)
		if o := f.observe(at(6)); o.State != decide.Active || o.ErrorClass != decide.ErrNone {
			t.Fatalf("a working session: %+v", o)
		}
	})
	t.Run("malformed windows are dropped", func(t *testing.T) {
		f := start(t)
		f.one(tierLine(harness, 1, "limits.observed", 4, at(4), map[string]any{"windows": []map[string]any{
			{"id": secret + " words", "used_percent": 100, "resets_at": at(3600).Format(time.RFC3339)},
			{"id": "five_hour", "used_percent": "100", "resets_at": at(3600).Format(time.RFC3339)},
			{"id": "seven_day", "used_percent": -1, "resets_at": at(3600).Format(time.RFC3339)},
			{"id": "weekly", "used_percent": 100, "resets_at": secret},
		}}))
		if o := f.observe(at(5)); o.State != decide.Idle {
			t.Fatalf("malformed windows: %+v (%v)", o, limitsRefusal(f.a))
		}
		record, _ := os.ReadFile(filepath.Join(f.dir, LimitsStateFile))
		if strings.Contains(string(record), secret) {
			t.Fatalf("the limits record keeps words from a malformed window: %s", record)
		}
	})
}

func TestClassBelongsOnlyToTheTurnThatCarriedIt(t *testing.T) {
	at := func(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }
	f := newLimitsFixture(t, harness)
	f.both(harness, "session.started", 1, at(0), nil, nil)
	f.both(harness, "turn.started", 2, at(1), nil, nil)
	f.both(harness, "turn.ended", 3, at(2), map[string]any{"reason": "error"}, map[string]any{"reason": "error", "error": "rate_limit"})
	if o := f.observe(at(3)); o.ErrorClass != decide.ErrRateLimit {
		t.Fatalf("the first errored turn: %+v", o)
	}
	f.append(tierLine(harness, 0, "turn.started", 4, at(4), nil), tierLine(harness, 0, "turn.ended", 5, at(5), map[string]any{"reason": "error"}))
	if o := f.observe(at(6)); o.State != decide.Error || o.ErrorClass != decide.ErrUnknown || o.ResetUnknown {
		t.Fatalf("a later errored turn the tier-1 file has not reported took the earlier class: %+v", o)
	}
	f.one(tierLine(harness, 1, "turn.started", 4, at(4), nil), tierLine(harness, 1, "turn.ended", 5, at(5), map[string]any{"reason": "error", "error": "server_error"}))
	if o := f.observe(at(7)); o.ErrorClass != decide.ErrUnknown {
		t.Fatalf("the later turn's own unlisted class: %+v", o)
	}
	f.both(harness, "attention.needed", 6, at(8), map[string]any{"attention_id": "notif-1", "kind": "error"}, map[string]any{"attention_id": "notif-1", "kind": "error", "message": secret})
	if o := f.observe(at(9)); o.State != decide.Error || o.ErrorClass != decide.ErrUnknown {
		t.Fatalf("an error notice with no turn end: %+v", o)
	}
}

func TestLimitsFileAboveTierOneIsNotRead(t *testing.T) {
	at := func(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }
	for _, tc := range []struct {
		name string
		line string
	}{
		{"tier 2", lineFor(session, 2, "turn.transcript", 3, at(2), map[string]any{"assistant": secret})},
		{"tier 3", lineFor(session, 3, "native", 3, at(2), map[string]any{"input": secret})},
		{"no tier", strings.Replace(lineFor(session, 1, "turn.started", 3, at(2), nil), `"tier":1,`, "", 1)},
		{"another protocol", strings.Replace(lineFor(session, 1, "turn.started", 3, at(2), nil), `"protocol":1`, `"protocol":2`, 1)},
		{"another session at tier 2", lineFor(other, 2, "turn.transcript", 3, at(2), map[string]any{"assistant": secret})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLimitsFixture(t, harness)
			f.both(harness, "session.started", 1, at(0), nil, nil)
			f.both(harness, "turn.started", 2, at(1), nil, nil)
			f.one(tc.line)
			f.both(harness, "turn.ended", 4, at(3), map[string]any{"reason": "error"}, map[string]any{"reason": "error", "error": "rate_limit"})
			for range 2 {
				o := f.observe(at(4))
				if o.State != decide.Error || o.ErrorClass != decide.ErrUnknown {
					t.Fatalf("read %+v, want the tier-0 reading with class unknown", o)
				}
				if !errors.Is(limitsRefusal(f.a), ErrAboveTierOne) {
					t.Fatalf("the limits file was %v, want ErrAboveTierOne", limitsRefusal(f.a))
				}
			}
			if record, err := os.ReadFile(filepath.Join(f.dir, LimitsStateFile)); err == nil && strings.Contains(string(record), "rate_limit") {
				t.Fatalf("a refused file left a class in the record: %s", record)
			}
		})
	}
}

func TestLimitsRecordIsBoundAndSurvivesAReplacedFile(t *testing.T) {
	at := func(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }
	f := newLimitsFixture(t, harness)
	f.both(harness, "session.started", 1, at(0), nil, nil)
	f.both(harness, "turn.started", 2, at(1), nil, nil)
	f.both(harness, "turn.ended", 3, at(2), map[string]any{"reason": "error"}, map[string]any{"reason": "error", "error": "rate_limit"})
	if o := f.observe(at(3)); o.ErrorClass != decide.ErrRateLimit {
		t.Fatalf("before the file is replaced: %+v", o)
	}
	var kept limitsState
	record, err := os.ReadFile(filepath.Join(f.dir, LimitsStateFile))
	if err != nil || json.Unmarshal(record, &kept) != nil || kept.ErrorClass != "rate_limit" || kept.Binding != f.a.binding() {
		t.Fatalf("the limits record: %s (%v)", record, err)
	}
	if err := os.WriteFile(f.limits, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if o := f.observe(at(4)); o.State != decide.Error || o.ErrorClass != decide.ErrUnknown {
		t.Fatalf("after the limits file was emptied the earlier class is still read: %+v", o)
	}
	if err := os.WriteFile(filepath.Join(f.dir, LimitsStateFile), []byte(`{"version":1,"binding":"`+f.a.binding()+`","errorClass":"`+secret+`","errorAt":"2026-11-23T09:00:02Z"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if o := f.observe(at(5)); o.ErrorClass != decide.ErrUnknown {
		t.Fatalf("a record naming a class outside the engine's is used: %+v", o)
	}
	moved := New(config.Sessionpipe{Session: harness + ":" + other, EventsFile: f.file, LimitsFile: f.limits}, f.dir)
	if s := moved.loadLimits(); s.Offset != 0 || s.ErrorClass != "" {
		t.Fatalf("another session reuses this session's limits record: %+v", s)
	}
}

func TestLimitsFileProblemsLeaveTheTierZeroReading(t *testing.T) {
	f := newLimitsFixture(t, harness)
	f.append(line("session.started", 1, t0, nil))
	if err := os.Remove(f.limits); err != nil {
		t.Fatal(err)
	}
	if o := f.observe(t0.Add(time.Second)); o.State != decide.Idle || limitsRefusal(f.a) == nil {
		t.Fatalf("a missing limits file: %+v (%v)", o, limitsRefusal(f.a))
	}
	if err := os.Mkdir(f.limits, 0o700); err != nil {
		t.Fatal(err)
	}
	if o := f.observe(t0.Add(2 * time.Second)); o.State != decide.Idle || !errors.Is(limitsRefusal(f.a), ErrLimitsNotRegular) {
		t.Fatalf("a folder as the limits file: %+v (%v)", o, limitsRefusal(f.a))
	}
}

func limitsRefusal(a *Adapter) error {
	_, _, err := a.readLimits(true)
	return err
}

func TestPeekReadsALimitAsACheckDoesAndKeepsNothing(t *testing.T) {
	at := func(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }
	for name, tc := range map[string]struct {
		end, limits map[string]any
		idle        bool
	}{
		"between turns at a spent window": {map[string]any{"reason": "stop"}, map[string]any{"reason": "stop"}, true},
		"a turn that ended at a limit":    {map[string]any{"reason": "error"}, map[string]any{"reason": "error", "error": "rate_limit"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLimitsFixture(t, harness)
			f.both(harness, "session.started", 1, at(0), nil, nil)
			f.both(harness, "turn.started", 2, at(1), nil, nil)
			records := func() string {
				t.Helper()
				var all strings.Builder
				for _, record := range []string{ReadStateFile, LimitsStateFile} {
					b, err := os.ReadFile(filepath.Join(f.dir, record))
					if err != nil && !os.IsNotExist(err) {
						t.Fatal(err)
					}
					all.Write(b)
				}
				return all.String()
			}
			peek := func() decide.Observation {
				t.Helper()
				before := records()
				f.a.CheckAt(at(6))
				o, err := f.a.Peek(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				if after := records(); after != before {
					t.Fatalf("a peek changed the records from %s to %s", before, after)
				}
				return o
			}
			peek()
			if _, err := os.Stat(f.dir); !os.IsNotExist(err) {
				t.Fatalf("a peek before any check made the state folder (%v)", err)
			}
			f.observe(at(2))
			f.both(harness, "turn.ended", 3, at(3), tc.end, tc.limits)
			f.one(tierLine(harness, 1, "limits.observed", 4, at(4), windows(t0, 100, 40, time.Hour)))
			peeked := peek()
			if peeked.ErrorClass != decide.ErrRateLimit || peeked.IdleUsageLimit != tc.idle || !peeked.ResetsAt.Equal(t0.Add(time.Hour)) {
				t.Fatalf("a peek read %+v, want a usage limit that resets at %s", peeked, t0.Add(time.Hour))
			}
			if checked := f.observe(at(6)); !reflect.DeepEqual(peeked, checked) {
				t.Fatalf("a peek read %+v and the check after it %+v", peeked, checked)
			}
		})
	}
}

func TestARefusedTurnIsStillReadAfterTheChatCloses(t *testing.T) {
	at := func(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }
	for _, tc := range []struct {
		name  string
		class string
		state decide.State
		want  decide.ErrorClass
	}{
		{"a policy block", "cyber_policy", decide.Error, decide.ErrRestricted},
		{"a usage limit", "usage_limit_exceeded", decide.Idle, decide.ErrNone},
		{"an unlisted error", "server_error", decide.Idle, decide.ErrNone},
	} {
		f := newLimitsFixture(t, "codex")
		f.both("codex", "session.started", 1, at(0), nil, nil)
		f.both("codex", "turn.started", 2, at(1), nil, nil)
		f.both("codex", "turn.ended", 3, at(2), map[string]any{"reason": "error"}, map[string]any{"reason": "error", "error": tc.class})
		f.both("codex", "session.ended", 4, at(3), map[string]any{"reason": "other"}, map[string]any{"reason": "other"})
		for range 2 {
			if o := f.observe(at(4)); !o.Gone || o.State != tc.state || o.ErrorClass != tc.want {
				t.Errorf("%s: read as %s class %q, gone %v; want %s class %q, gone", tc.name, o.State, o.ErrorClass, o.Gone, tc.state, tc.want)
			}
		}
	}
	f := newLimitsFixture(t, "codex")
	f.both("codex", "session.started", 1, at(0), nil, nil)
	f.both("codex", "turn.started", 2, at(1), nil, nil)
	f.both("codex", "turn.ended", 3, at(2), map[string]any{"reason": "error"}, map[string]any{"reason": "error", "error": "cyber_policy"})
	f.both("codex", "turn.started", 4, at(3), nil, nil)
	f.both("codex", "turn.ended", 5, at(4), map[string]any{"reason": "stop"}, map[string]any{"reason": "stop"})
	f.both("codex", "session.ended", 6, at(5), map[string]any{"reason": "other"}, map[string]any{"reason": "other"})
	if o := f.observe(at(6)); !o.Gone || o.State != decide.Idle || o.ErrorClass != decide.ErrNone {
		t.Errorf("a good turn after the policy block: read as %s class %q, gone %v; want a plain closed chat", o.State, o.ErrorClass, o.Gone)
	}
}

func TestReopenedRestrictionKeepsTheTurnUntilAnotherStarts(t *testing.T) {
	at := func(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }
	for _, end := range []string{"session.ended", "session.forgotten"} {
		f := newLimitsFixture(t, "codex")
		f.both("codex", "turn.started", 1, at(1), map[string]any{"turn_id": "example-turn"}, nil)
		f.both("codex", "turn.ended", 2, at(2), map[string]any{"reason": "error"}, map[string]any{"reason": "error", "error": "cyber_policy"})
		f.both("codex", end, 3, at(3), nil, nil)
		for _, gone := range []bool{true, false} {
			if o := f.observe(at(5)); o.Gone != gone || o.State != decide.Error || o.ErrorClass != decide.ErrRestricted || o.ErrorTurn != idToken("example-turn") {
				t.Fatalf("%s, want gone %v with matching restriction: %+v", end, gone, o)
			}
			if gone {
				f.both("codex", "session.started", 4, at(4), nil, nil)
			}
		}
		f.append(tierLine("codex", 0, "turn.started", 5, at(6), nil), tierLine("codex", 0, "turn.ended", 6, at(7), map[string]any{"reason": "stop"}))
		if o := f.observe(at(8)); o.Gone || o.State != decide.Idle || o.ErrorClass != decide.ErrNone || o.ErrorTurn != "" {
			t.Fatalf("successful later turn with delayed limits: %+v", o)
		}
	}
}
