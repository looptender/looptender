package wakehint

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestParseSource(t *testing.T) {
	cases := []struct {
		raw  string
		want Source
		ok   bool
	}{
		{raw: "headless_exit", want: SourceHeadlessExit, ok: true},
		{raw: "bb_plugin", want: SourceBBPlugin, ok: true},
		{raw: "hook", want: SourceHook, ok: true},
		{raw: "cli", want: SourceCLI, ok: true},
		{raw: "scheduler", want: SourceScheduler, ok: true},
		{raw: "", ok: false},
		{raw: "CLI", ok: false},
		{raw: "prompt: please continue", ok: false},
		{raw: "webhook", ok: false},
		{raw: "hook\n", ok: false},
	}
	for _, tc := range cases {
		got, err := ParseSource(tc.raw)
		if tc.ok {
			if err != nil || got != tc.want {
				t.Fatalf("ParseSource(%q) = (%q, %v), want (%q, nil)", tc.raw, got, err, tc.want)
			}
		} else if err == nil {
			t.Fatalf("ParseSource(%q) succeeded with %q, want error", tc.raw, got)
		}
	}
}

func TestValidateEventID(t *testing.T) {
	cases := []struct {
		id string
		ok bool
	}{
		{id: "", ok: true},
		{id: "evt-001", ok: true},
		{id: "hook:2026.12.19_13:25:00-abc", ok: true},
		{id: strings.Repeat("a", MaxEventIDLen), ok: true},
		{id: strings.Repeat("a", MaxEventIDLen+1), ok: false},
		{id: "has space", ok: false},
		{id: "dir/traversal", ok: false},
		{id: "line\nbreak", ok: false},
		{id: "payload=hello", ok: false},
	}
	for _, tc := range cases {
		err := ValidateEventID(tc.id)
		if tc.ok && err != nil {
			t.Fatalf("ValidateEventID(%q) = %v, want nil", tc.id, err)
		}
		if !tc.ok && err == nil {
			t.Fatalf("ValidateEventID(%q) = nil, want error", tc.id)
		}
	}
}

func TestNormalizePolicy(t *testing.T) {
	p, err := NormalizePolicy(Policy{})
	if err != nil {
		t.Fatalf("default policy: %v", err)
	}
	if p.MinInterval != DefaultMinInterval || p.MaxPerHour != DefaultMaxPerHour {
		t.Fatalf("default policy = %+v, want %v/%d", p, DefaultMinInterval, DefaultMaxPerHour)
	}

	p, err = NormalizePolicy(Policy{MinInterval: 100 * time.Millisecond, MaxPerHour: 999})
	if err != nil {
		t.Fatalf("clamped policy: %v", err)
	}
	if p.MinInterval != MinIntervalFloor || p.MaxPerHour != MaxPerHourCeiling {
		t.Fatalf("clamped policy = %+v, want %v/%d", p, MinIntervalFloor, MaxPerHourCeiling)
	}

	if _, err := NormalizePolicy(Policy{MinInterval: -1 * time.Second}); err == nil {
		t.Fatal("negative min-interval succeeded, want error")
	}
	if _, err := NormalizePolicy(Policy{MaxPerHour: -1}); err == nil {
		t.Fatal("negative max-per-hour succeeded, want error")
	}
}

func TestEvaluateTable(t *testing.T) {
	base := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)

	fullHour := make([]time.Time, 0, DefaultMaxPerHour)
	for i := 0; i < DefaultMaxPerHour; i++ {
		fullHour = append(fullHour, base.Add(-59*time.Minute).Add(time.Duration(i)*30*time.Second))
	}

	expiredHour := make([]time.Time, 0, DefaultMaxPerHour)
	for i := 0; i < DefaultMaxPerHour; i++ {
		expiredHour = append(expiredHour, base.Add(-2*time.Hour).Add(time.Duration(i)*time.Second))
	}

	cases := []struct {
		name              string
		prev              File
		hint              Hint
		policy            Policy
		now               time.Time
		wantVerdict       Verdict
		wantPending       bool
		wantCoalesced     int
		wantRecorded      bool
		wantRetryPositive bool
		wantErr           bool
	}{
		{
			name:         "fresh hint returns run",
			prev:         File{Version: Version},
			hint:         Hint{Source: SourceHook, EventID: "ev-1", ReceivedAt: base},
			now:          base,
			wantVerdict:  VerdictRun,
			wantPending:  true,
			wantRecorded: true,
		},
		{
			name: "pending hint coalesces distinct source",
			prev: File{
				Version:        Version,
				Pending:        true,
				FirstPendingAt: base.Add(-3 * time.Second),
				LastHintAt:     base.Add(-3 * time.Second),
				LastSource:     SourceHook,
			},
			hint:          Hint{Source: SourceBBPlugin, EventID: "ev-2", ReceivedAt: base},
			now:           base,
			wantVerdict:   VerdictCoalesced,
			wantPending:   true,
			wantCoalesced: 1,
			wantRecorded:  true,
		},
		{
			name: "min interval cooldown returns rate_limited",
			prev: File{
				Version:         Version,
				Pending:         false,
				LastTriggeredAt: base.Add(-5 * time.Second),
				RecentTriggers:  []time.Time{base.Add(-5 * time.Second)},
			},
			hint:              Hint{Source: SourceScheduler, EventID: "ev-3", ReceivedAt: base},
			now:               base,
			wantVerdict:       VerdictRateLimited,
			wantPending:       true,
			wantCoalesced:     1,
			wantRecorded:      true,
			wantRetryPositive: true,
		},
		{
			name: "hourly cap returns rate_limited even after min interval",
			prev: File{
				Version:         Version,
				Pending:         false,
				LastTriggeredAt: base.Add(-2 * time.Minute),
				RecentTriggers:  fullHour,
			},
			hint:              Hint{Source: SourceCLI, EventID: "ev-4", ReceivedAt: base},
			now:               base,
			wantVerdict:       VerdictRateLimited,
			wantPending:       true,
			wantCoalesced:     1,
			wantRecorded:      true,
			wantRetryPositive: true,
		},
		{
			name: "expired hourly triggers allow run again",
			prev: File{
				Version:         Version,
				Pending:         false,
				LastTriggeredAt: base.Add(-90 * time.Minute),
				RecentTriggers:  expiredHour,
			},
			hint:         Hint{Source: SourceHeadlessExit, EventID: "ev-5", ReceivedAt: base},
			now:          base,
			wantVerdict:  VerdictRun,
			wantPending:  true,
			wantRecorded: true,
		},
		{
			name: "duplicate event id returns duplicate without incrementing coalesced",
			prev: File{
				Version:        Version,
				Pending:        true,
				CoalescedCount: 2,
				SeenEventIDs:   []string{"ev-dup"},
			},
			hint:          Hint{Source: SourceHook, EventID: "ev-dup", ReceivedAt: base},
			now:           base,
			wantVerdict:   VerdictDuplicate,
			wantPending:   true,
			wantCoalesced: 2,
			wantRecorded:  false,
		},
		{
			name: "expired hint at exact boundary is not recorded",
			prev: File{
				Version:        Version,
				Pending:        false,
				CoalescedCount: 0,
			},
			hint:         Hint{Source: SourceHook, EventID: "ev-exp", ReceivedAt: base, ExpiresAt: base},
			now:          base,
			wantVerdict:  VerdictExpired,
			wantPending:  false,
			wantRecorded: false,
		},
		{
			name:        "expired hint in past is not recorded",
			prev:        File{Version: Version},
			hint:        Hint{Source: SourceCLI, EventID: "ev-exp-past", ReceivedAt: base, ExpiresAt: base.Add(-1 * time.Second)},
			now:         base,
			wantVerdict: VerdictExpired,
		},
		{
			name:    "invalid source returns error",
			prev:    File{Version: Version},
			hint:    Hint{Source: Source("arbitrary-text"), ReceivedAt: base},
			now:     base,
			wantErr: true,
		},
		{
			name:    "invalid event id returns error",
			prev:    File{Version: Version},
			hint:    Hint{Source: SourceCLI, EventID: "bad event id", ReceivedAt: base},
			now:     base,
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			next, res, err := Evaluate(tc.prev, tc.hint, tc.policy, tc.now)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("Evaluate succeeded (%+v), want error", res)
				}
				return
			}
			if err != nil {
				t.Fatalf("Evaluate error: %v", err)
			}
			if res.Verdict != tc.wantVerdict {
				t.Fatalf("Verdict = %q, want %q", res.Verdict, tc.wantVerdict)
			}
			if res.Pending != tc.wantPending || next.Pending != tc.wantPending {
				t.Fatalf("Pending = (%v, %v), want %v", res.Pending, next.Pending, tc.wantPending)
			}
			if res.CoalescedCount != tc.wantCoalesced || next.CoalescedCount != tc.wantCoalesced {
				t.Fatalf("CoalescedCount = (%d, %d), want %d", res.CoalescedCount, next.CoalescedCount, tc.wantCoalesced)
			}
			if res.Recorded != tc.wantRecorded {
				t.Fatalf("Recorded = %v, want %v", res.Recorded, tc.wantRecorded)
			}
			if tc.wantRetryPositive && res.RetryAfter <= 0 {
				t.Fatalf("RetryAfter = %v, want > 0", res.RetryAfter)
			}
			if !tc.wantRetryPositive && res.RetryAfter != 0 {
				t.Fatalf("RetryAfter = %v, want 0", res.RetryAfter)
			}
		})
	}
}

func TestSeenEventIDsRingBound(t *testing.T) {
	base := time.Date(2026, 12, 19, 11, 0, 0, 0, time.UTC)
	state := File{Version: Version}
	for i := 0; i < MaxSeenEventIDs+5; i++ {
		ts := base.Add(time.Duration(i) * time.Minute)
		id := fmt.Sprintf("ev-%03d", i)
		next, res, err := Evaluate(state, Hint{Source: SourceHook, EventID: id, ReceivedAt: ts}, Policy{}, ts)
		if err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
		if res.Verdict != VerdictRun {
			t.Fatalf("step %d verdict = %q, want run", i, res.Verdict)
		}
		state = MarkTriggered(next, ts)
	}
	if len(state.SeenEventIDs) != MaxSeenEventIDs {
		t.Fatalf("len(SeenEventIDs) = %d, want %d", len(state.SeenEventIDs), MaxSeenEventIDs)
	}
	if state.SeenEventIDs[0] != "ev-005" {
		t.Fatalf("oldest retained event = %q, want ev-005", state.SeenEventIDs[0])
	}
	if state.SeenEventIDs[MaxSeenEventIDs-1] != fmt.Sprintf("ev-%03d", MaxSeenEventIDs+4) {
		t.Fatalf("newest retained event = %q", state.SeenEventIDs[MaxSeenEventIDs-1])
	}
}

func TestRecordConsumePersistenceAndPermissions(t *testing.T) {
	dir := t.TempDir()
	t0 := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

	res, err := Record(dir, Hint{Source: SourceCLI, EventID: "exp-1", ReceivedAt: t0, ExpiresAt: t0.Add(-1 * time.Second)}, Policy{}, t0)
	if err != nil {
		t.Fatalf("expired record: %v", err)
	}
	if res.Verdict != VerdictExpired || res.Recorded {
		t.Fatalf("expired result = %+v", res)
	}
	if _, err := os.Stat(filepath.Join(dir, FileName)); !os.IsNotExist(err) {
		t.Fatalf("expired hint should not create %s", FileName)
	}

	res, err = Record(dir, Hint{Source: SourceHook, EventID: "ev-1", ReceivedAt: t0}, Policy{}, t0)
	if err != nil {
		t.Fatalf("first record: %v", err)
	}
	if res.Verdict != VerdictRun || !res.Pending || !res.Recorded {
		t.Fatalf("first result = %+v", res)
	}

	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dir, FileName))
		if err != nil {
			t.Fatalf("stat %s: %v", FileName, err)
		}
		if mode := info.Mode().Perm(); mode != 0o600 {
			t.Fatalf("file mode = %04o, want 0600", mode)
		}
	}

	res, err = Record(dir, Hint{Source: SourceHook, EventID: "ev-1", ReceivedAt: t0.Add(time.Second)}, Policy{}, t0.Add(time.Second))
	if err != nil {
		t.Fatalf("duplicate record: %v", err)
	}
	if res.Verdict != VerdictDuplicate || res.Recorded || res.CoalescedCount != 0 {
		t.Fatalf("duplicate result = %+v", res)
	}

	res, err = Record(dir, Hint{Source: SourceBBPlugin, EventID: "ev-2", ReceivedAt: t0.Add(2 * time.Second)}, Policy{}, t0.Add(2*time.Second))
	if err != nil {
		t.Fatalf("coalesce record: %v", err)
	}
	if res.Verdict != VerdictCoalesced || res.CoalescedCount != 1 {
		t.Fatalf("coalesce result = %+v", res)
	}

	loaded, err := Load(dir)
	if err != nil {
		t.Fatalf("load after restart: %v", err)
	}
	if !loaded.Pending || loaded.CoalescedCount != 1 || loaded.LastSource != SourceBBPlugin {
		t.Fatalf("loaded = %+v", loaded)
	}

	consumed, ok, err := Consume(dir, t0.Add(3*time.Second))
	if err != nil || !ok {
		t.Fatalf("consume = (%+v, %v, %v), want ok", consumed, ok, err)
	}
	if consumed.Pending || consumed.CoalescedCount != 0 || !consumed.LastTriggeredAt.Equal(t0.Add(3*time.Second)) {
		t.Fatalf("consumed = %+v", consumed)
	}

	res, err = RecordAndConsume(dir, Hint{Source: SourceScheduler, EventID: "ev-3", ReceivedAt: t0.Add(10 * time.Second)}, Policy{}, t0.Add(10*time.Second))
	if err != nil {
		t.Fatalf("rate-limited record: %v", err)
	}
	if res.Verdict != VerdictRateLimited || res.Triggered || !res.Pending {
		t.Fatalf("rate-limited result = %+v", res)
	}

	_, ok, err = Consume(dir, t0.Add(20*time.Second))
	if err != nil || !ok {
		t.Fatalf("consume pending after cooldown = (%v, %v)", ok, err)
	}

	res, err = RecordAndConsume(dir, Hint{Source: SourceHeadlessExit, EventID: "ev-4", ReceivedAt: t0.Add(40 * time.Second)}, Policy{}, t0.Add(40*time.Second))
	if err != nil {
		t.Fatalf("run+consume after cooldown: %v", err)
	}
	if res.Verdict != VerdictRun || !res.Triggered || res.Pending {
		t.Fatalf("run+consume result = %+v", res)
	}
}

func TestHourlyWindowExpiryPersisted(t *testing.T) {
	dir := t.TempDir()
	t0 := time.Date(2026, 12, 19, 13, 0, 0, 0, time.UTC)
	pol := Policy{MinInterval: MinIntervalFloor, MaxPerHour: 2}

	for i := 0; i < 2; i++ {
		ts := t0.Add(time.Duration(i*5) * time.Second)
		res, err := RecordAndConsume(dir, Hint{Source: SourceCLI, EventID: fmt.Sprintf("h-%d", i), ReceivedAt: ts}, pol, ts)
		if err != nil || res.Verdict != VerdictRun {
			t.Fatalf("trigger %d = (%+v, %v), want run", i, res, err)
		}
	}

	res, err := RecordAndConsume(dir, Hint{Source: SourceCLI, EventID: "h-2", ReceivedAt: t0.Add(10 * time.Second)}, pol, t0.Add(10*time.Second))
	if err != nil || res.Verdict != VerdictRateLimited {
		t.Fatalf("3rd within hour = (%+v, %v), want rate_limited", res, err)
	}

	if _, _, err := Consume(dir, t0.Add(11*time.Second)); err != nil {
		t.Fatalf("clear pending: %v", err)
	}

	afterHour := t0.Add(time.Hour + time.Minute)
	res, err = RecordAndConsume(dir, Hint{Source: SourceCLI, EventID: "h-3", ReceivedAt: afterHour}, pol, afterHour)
	if err != nil || res.Verdict != VerdictRun {
		t.Fatalf("after 1h window = (%+v, %v), want run", res, err)
	}
}

func TestCorruptWakeHintFailsClosed(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{name: "invalid json", body: "{not-json"},
		{name: "unknown payload field", body: `{"version":1,"pending":false,"prompt":"inject"}`},
		{name: "unsupported version", body: `{"version":99,"pending":false}`},
		{name: "invalid source", body: `{"version":1,"pending":false,"lastSource":"rogue"}`},
		{name: "trailing json", body: `{"version":1,"pending":false}{"extra":1}`},
	}
	t0 := time.Date(2026, 12, 19, 14, 0, 0, 0, time.UTC)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, FileName), []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(dir); err == nil {
				t.Fatalf("Load(%s) = nil, want error", tc.name)
			}
			if _, err := Record(dir, Hint{Source: SourceCLI, ReceivedAt: t0}, Policy{}, t0); err == nil {
				t.Fatalf("Record(%s) = nil, want error", tc.name)
			}
			if _, _, err := Consume(dir, t0); err == nil {
				t.Fatalf("Consume(%s) = nil, want error", tc.name)
			}
		})
	}
}

func TestSymlinkWakeHintFailsClosed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink test requires unix permissions")
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "other.json")
	if err := os.WriteFile(target, []byte(`{"version":1,"pending":false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, FileName)); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil {
		t.Fatal("Load(symlink) = nil, want error")
	}
	if _, _, err := ConsumePending(dir, Policy{}, time.Now().UTC()); err == nil {
		t.Fatal("ConsumePending(symlink) = nil, want error")
	}
}

func TestConsumePending(t *testing.T) {
	t.Run("missing file fast path creates no lock or file", func(t *testing.T) {
		dir := t.TempDir()
		t0 := time.Date(2026, 12, 19, 15, 0, 0, 0, time.UTC)
		consumed, res, err := ConsumePending(dir, Policy{}, t0)
		if err != nil || consumed || res.Pending || res.Triggered {
			t.Fatalf("ConsumePending(missing) = (%v, %+v, %v), want false/nil", consumed, res, err)
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Fatalf("missing file fast path created files: %v", entries)
		}
	})

	t.Run("consumes pending hint then enforces cooldown and hourly cap", func(t *testing.T) {
		dir := t.TempDir()
		t0 := time.Date(2026, 12, 19, 15, 0, 0, 0, time.UTC)
		pol := Policy{MinInterval: 10 * time.Second, MaxPerHour: 2}

		if _, err := Record(dir, Hint{Source: SourceHeadlessExit, EventID: "headless-exit:1", ReceivedAt: t0}, pol, t0); err != nil {
			t.Fatalf("Record 1: %v", err)
		}
		consumed, res, err := ConsumePending(dir, pol, t0.Add(time.Second))
		if err != nil || !consumed || res.Verdict != VerdictRun || res.Pending || !res.Triggered {
			t.Fatalf("ConsumePending 1 = (%v, %+v, %v), want consumed/run", consumed, res, err)
		}
		if runtime.GOOS != "windows" {
			info, err := os.Stat(filepath.Join(dir, FileName))
			if err != nil {
				t.Fatal(err)
			}
			if mode := info.Mode().Perm(); mode != 0o600 {
				t.Fatalf("file mode = %04o, want 0600", mode)
			}
		}

		consumed, res, err = ConsumePending(dir, pol, t0.Add(2*time.Second))
		if err != nil || consumed || res.Pending {
			t.Fatalf("ConsumePending(not pending) = (%v, %+v, %v), want false", consumed, res, err)
		}

		if _, err := Record(dir, Hint{Source: SourceHeadlessExit, EventID: "headless-exit:2", ReceivedAt: t0.Add(5 * time.Second)}, pol, t0.Add(5*time.Second)); err != nil {
			t.Fatalf("Record 2: %v", err)
		}
		consumed, res, err = ConsumePending(dir, pol, t0.Add(6*time.Second))
		if err != nil || consumed || res.Verdict != VerdictRateLimited || !res.Pending || res.RetryAfter <= 0 {
			t.Fatalf("ConsumePending(cooldown) = (%v, %+v, %v), want false/rate_limited/pending", consumed, res, err)
		}

		consumed, res, err = ConsumePending(dir, pol, t0.Add(11*time.Second))
		if err != nil || !consumed || res.Verdict != VerdictRun || res.Pending {
			t.Fatalf("ConsumePending(after cooldown) = (%v, %+v, %v), want consumed/run", consumed, res, err)
		}

		if _, err := Record(dir, Hint{Source: SourceHeadlessExit, EventID: "headless-exit:3", ReceivedAt: t0.Add(30 * time.Second)}, pol, t0.Add(30*time.Second)); err != nil {
			t.Fatalf("Record 3: %v", err)
		}
		consumed, res, err = ConsumePending(dir, pol, t0.Add(31*time.Second))
		if err != nil || consumed || res.Verdict != VerdictRateLimited || !res.Pending || res.RetryAfter <= 0 {
			t.Fatalf("ConsumePending(hourly cap) = (%v, %+v, %v), want false/rate_limited/pending", consumed, res, err)
		}

		afterHour := t0.Add(time.Hour + 2*time.Second)
		consumed, res, err = ConsumePending(dir, pol, afterHour)
		if err != nil || !consumed || res.Verdict != VerdictRun || res.Pending {
			t.Fatalf("ConsumePending(after hour) = (%v, %+v, %v), want consumed/run", consumed, res, err)
		}
	})

	t.Run("corrupt file returns error", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, FileName), []byte("{corrupt"), 0o600); err != nil {
			t.Fatal(err)
		}
		consumed, _, err := ConsumePending(dir, Policy{}, time.Date(2026, 12, 19, 15, 0, 0, 0, time.UTC))
		if err == nil || consumed {
			t.Fatalf("ConsumePending(corrupt) = (%v, %v), want false/error", consumed, err)
		}
	})
}
