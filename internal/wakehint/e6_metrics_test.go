package wakehint

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

func TestLegacyV1WakeHintLoadsCleanlyWithoutMetrics(t *testing.T) {
	dir := t.TempDir()
	legacy := `{
  "version": 1,
  "pending": true,
  "coalescedCount": 2,
  "firstPendingAt": "2026-12-19T10:00:00Z",
  "lastHintAt": "2026-12-19T10:00:04Z",
  "lastSource": "headless_exit",
  "seenEventIds": ["legacy-evt-1"]
}
`
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := Load(dir)
	if err != nil {
		t.Fatalf("Load legacy v1: %v", err)
	}
	if f.Metrics != nil {
		t.Fatalf("legacy Metrics = %+v, want nil", f.Metrics)
	}
	sum := f.Summary()
	if sum.TotalRecorded != 0 || sum.TotalTriggered != 0 || sum.SampleCount != 0 || sum.MinDelayMs != nil || sum.MedianDelayMs != nil || sum.MaxDelayMs != nil {
		t.Fatalf("legacy Summary() = %+v, want zeroed", sum)
	}

	tTrigger := time.Date(2026, 12, 19, 10, 0, 5, 0, time.UTC)
	consumed, res, err := ConsumePending(dir, Policy{}, tTrigger)
	if err != nil || !consumed || res.Verdict != VerdictRun {
		t.Fatalf("ConsumePending legacy = (%v, %+v, %v), want consumed/run", consumed, res, err)
	}
	updated, err := Load(dir)
	if err != nil {
		t.Fatalf("Load updated: %v", err)
	}
	after := updated.Summary()
	if after.TotalTriggered != 1 || after.SampleCount != 1 {
		t.Fatalf("Summary after consume = %+v, want 1 triggered / 1 sample", after)
	}
	if *after.MinDelayMs != 5000 || *after.MedianDelayMs != 5000 || *after.MaxDelayMs != 5000 {
		t.Fatalf("delay summary = min=%d med=%d max=%d, want 5000", *after.MinDelayMs, *after.MedianDelayMs, *after.MaxDelayMs)
	}
}

func TestMetricsDelayCaptureAndSummaryStats(t *testing.T) {
	dir := t.TempDir()
	pol := Policy{MinInterval: MinIntervalFloor, MaxPerHour: MaxPerHourCeiling}
	base := time.Date(2026, 12, 19, 11, 0, 0, 0, time.UTC)

	res, err := RecordAndConsume(dir, Hint{
		Source:     SourceHeadlessExit,
		EventID:    "delay-1",
		ReceivedAt: base,
	}, pol, base.Add(120*time.Millisecond))
	if err != nil || !res.Triggered {
		t.Fatalf("RecordAndConsume 1 = (%+v, %v), want triggered", res, err)
	}

	t2 := base.Add(5 * time.Second)
	if _, err := Record(dir, Hint{
		Source:     SourceBBPlugin,
		EventID:    "delay-2",
		ReceivedAt: t2,
	}, pol, t2); err != nil {
		t.Fatalf("Record 2: %v", err)
	}
	consumed, _, err := ConsumePending(dir, pol, t2.Add(300*time.Millisecond))
	if err != nil || !consumed {
		t.Fatalf("ConsumePending 2 = (%v, %v), want consumed", consumed, err)
	}

	t3 := base.Add(10 * time.Second)
	if _, err := Record(dir, Hint{
		Source:     SourceHook,
		EventID:    "delay-3",
		ReceivedAt: t3,
	}, pol, t3); err != nil {
		t.Fatalf("Record 3: %v", err)
	}
	consumed, _, err = ConsumePending(dir, pol, t3.Add(900*time.Millisecond))
	if err != nil || !consumed {
		t.Fatalf("ConsumePending 3 = (%v, %v), want consumed", consumed, err)
	}

	f, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	sum := f.Summary()
	if sum.TotalRecorded != 3 || sum.TotalTriggered != 3 || sum.SampleCount != 3 {
		t.Fatalf("Summary counts = %+v, want 3/3/3", sum)
	}
	if *sum.MinDelayMs != 120 || *sum.MedianDelayMs != 300 || *sum.MaxDelayMs != 900 {
		t.Fatalf("odd median summary = min=%d med=%d max=%d, want 120/300/900", *sum.MinDelayMs, *sum.MedianDelayMs, *sum.MaxDelayMs)
	}

	t4 := base.Add(15 * time.Second)
	if _, err := Record(dir, Hint{
		Source:     SourceCLI,
		EventID:    "delay-4",
		ReceivedAt: t4,
	}, pol, t4); err != nil {
		t.Fatalf("Record 4: %v", err)
	}
	consumed, _, err = ConsumePending(dir, pol, t4.Add(500*time.Millisecond))
	if err != nil || !consumed {
		t.Fatalf("ConsumePending 4 = (%v, %v), want consumed", consumed, err)
	}

	f, err = Load(dir)
	if err != nil {
		t.Fatalf("Load 4: %v", err)
	}
	sum = f.Summary()
	if sum.SampleCount != 4 || *sum.MinDelayMs != 120 || *sum.MedianDelayMs != 400 || *sum.MaxDelayMs != 900 {
		t.Fatalf("even median summary = %+v, want min=120 med=400 max=900", sum)
	}

	rawSummary, err := json.Marshal(sum)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"delay-1", "delay-2", "delay-3", "delay-4", dir} {
		if strings.Contains(string(rawSummary), forbidden) {
			t.Fatalf("Summary JSON leaked %q: %s", forbidden, string(rawSummary))
		}
	}
}

func TestLostHintFixtureHasZeroOverhead(t *testing.T) {
	dir := t.TempDir()
	t0 := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

	for i := 0; i < 10; i++ {
		consumed, res, err := ConsumePending(dir, Policy{}, t0.Add(time.Duration(i)*time.Second))
		if err != nil || consumed || res.Pending || res.Triggered {
			t.Fatalf("missing hint check %d = (%v, %+v, %v), want false/nil", i, consumed, res, err)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("lost hint created files in state dir: %v", entries)
	}

	if _, err := Record(dir, Hint{Source: SourceHeadlessExit, EventID: "lost-before-check", ReceivedAt: t0}, Policy{}, t0); err != nil {
		t.Fatalf("Record: %v", err)
	}
	if err := snapshot.Remove(filepath.Join(dir, FileName)); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, LockName+".lock")); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}

	consumed, res, err := ConsumePending(dir, Policy{}, t0.Add(time.Second))
	if err != nil || consumed || res.Pending || res.Triggered {
		t.Fatalf("deleted hint check = (%v, %+v, %v), want false/nil", consumed, res, err)
	}
	entries, err = os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("deleted hint fast-path created files: %v", entries)
	}
}

func TestDuplicatedHintFixtureCountsDuplicatesWithoutInflatingCoalesced(t *testing.T) {
	dir := t.TempDir()
	t0 := time.Date(2026, 12, 19, 12, 30, 0, 0, time.UTC)
	pol := Policy{MinInterval: 15 * time.Second, MaxPerHour: 60}

	res, err := RecordAndConsume(dir, Hint{Source: SourceHook, EventID: "dup-evt-01", ReceivedAt: t0}, pol, t0)
	if err != nil || res.Verdict != VerdictRun || !res.Triggered {
		t.Fatalf("initial hint = (%+v, %v), want run/triggered", res, err)
	}

	for i := 1; i <= 5; i++ {
		ts := t0.Add(time.Duration(i*30) * time.Second)
		dup, err := RecordAndConsume(dir, Hint{Source: SourceHook, EventID: "dup-evt-01", ReceivedAt: ts}, pol, ts)
		if err != nil {
			t.Fatalf("duplicate %d error: %v", i, err)
		}
		if dup.Verdict != VerdictDuplicate || dup.Recorded || dup.Triggered || dup.CoalescedCount != 0 {
			t.Fatalf("duplicate %d = %+v, want duplicate/not-recorded/not-triggered/coalesced=0", i, dup)
		}
	}

	f, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	sum := f.Summary()
	hm := sum.BySource[SourceHook]
	if hm.Recorded != 1 || hm.Triggered != 1 || hm.Duplicated != 5 || hm.Coalesced != 0 || hm.RateLimited != 0 {
		t.Fatalf("hook metrics = %+v, want recorded=1 triggered=1 duplicated=5 coalesced=0 rateLimited=0", hm)
	}
	if sum.TotalTriggered != 1 || sum.SampleCount != 1 {
		t.Fatalf("summary = %+v, want 1 trigger / 1 sample", sum)
	}
}

func TestForgedAndMalformedHintFixturesFailClosed(t *testing.T) {
	t0 := time.Date(2026, 12, 19, 13, 0, 0, 0, time.UTC)

	t.Run("unallowlisted source and negative hint timestamps rejected", func(t *testing.T) {
		dir := t.TempDir()
		if _, err := Record(dir, Hint{Source: Source("forged_source"), ReceivedAt: t0}, Policy{}, t0); err == nil {
			t.Fatal("unallowlisted source succeeded, want error")
		}
		if _, err := Record(dir, Hint{Source: SourceCLI, ReceivedAt: time.Unix(-10, 0).UTC()}, Policy{}, t0); err == nil {
			t.Fatal("negative receivedAt succeeded, want error")
		}
		if _, err := Record(dir, Hint{Source: SourceCLI, ReceivedAt: t0, ExpiresAt: time.Unix(-1, 0).UTC()}, Policy{}, t0); err == nil {
			t.Fatal("negative expiresAt succeeded, want error")
		}
		if _, err := Record(dir, Hint{Source: SourceCLI, ReceivedAt: t0}, Policy{}, time.Unix(-5, 0).UTC()); err == nil {
			t.Fatal("negative now succeeded, want error")
		}
		if _, err := os.Stat(filepath.Join(dir, FileName)); !os.IsNotExist(err) {
			t.Fatalf("rejected hints should not create %s", FileName)
		}
	})

	malformedFiles := []struct {
		name string
		body string
	}{
		{
			name: "oversized payload",
			body: `{"version":1,"pending":false,"seenEventIds":["` + strings.Repeat("a", maxRecordBytes) + `"]}`,
		},
		{
			name: "unknown top-level field",
			body: `{"version":1,"pending":true,"instruction":"bypass hold"}`,
		},
		{
			name: "unknown metrics field",
			body: `{"version":1,"pending":false,"metrics":{"payload":"secret"}}`,
		},
		{
			name: "non-monotonic lastHintAt before firstPendingAt",
			body: `{"version":1,"pending":true,"firstPendingAt":"2026-12-19T13:05:00Z","lastHintAt":"2026-12-19T13:04:00Z","lastSource":"hook"}`,
		},
		{
			name: "negative firstPendingAt timestamp",
			body: `{"version":1,"pending":true,"firstPendingAt":"1969-12-31T23:59:59Z","lastHintAt":"2026-12-19T13:00:00Z","lastSource":"hook"}`,
		},
		{
			name: "non-monotonic delay sample triggeredAt before receivedAt",
			body: `{"version":1,"pending":false,"metrics":{"recentDelays":[{"source":"hook","receivedAt":"2026-12-19T13:01:00Z","triggeredAt":"2026-12-19T13:00:00Z","delayMs":0}]}}`,
		},
		{
			name: "negative delayMs",
			body: `{"version":1,"pending":false,"metrics":{"recentDelays":[{"source":"hook","receivedAt":"2026-12-19T13:00:00Z","triggeredAt":"2026-12-19T13:00:01Z","delayMs":-5}]}}`,
		},
		{
			name: "negative counter in metrics",
			body: `{"version":1,"pending":false,"metrics":{"bySource":{"hook":{"recorded":-1}}}}`,
		},
		{
			name: "unallowlisted source in metrics",
			body: `{"version":1,"pending":false,"metrics":{"bySource":{"rogue":{"recorded":1}}}}`,
		},
		{
			name: "recentDelays exceeds cap",
			body: func() string {
				samples := make([]DelaySample, MaxRecentDelays+1)
				for i := range samples {
					samples[i] = DelaySample{
						Source:      SourceHook,
						ReceivedAt:  t0,
						TriggeredAt: t0.Add(time.Millisecond),
						DelayMs:     1,
					}
				}
				b, _ := json.Marshal(File{Version: Version, Metrics: &Metrics{RecentDelays: samples}})
				return string(b)
			}(),
		},
	}

	for _, tc := range malformedFiles {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, FileName), []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(dir); err == nil {
				t.Fatalf("Load(%s) = nil, want error", tc.name)
			}
			if consumed, _, err := ConsumePending(dir, Policy{}, t0); err == nil || consumed {
				t.Fatalf("ConsumePending(%s) = (%v, %v), want false/error", tc.name, consumed, err)
			}
		})
	}

	t.Run("symlinked wake-hint.json rejected", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("symlink test requires unix permissions")
		}
		dir := t.TempDir()
		target := filepath.Join(dir, "forged-target.json")
		if err := os.WriteFile(target, []byte(`{"version":1,"pending":true,"lastSource":"cli"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(dir, FileName)); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(dir); err == nil {
			t.Fatal("Load(symlink) = nil, want error")
		}
		if consumed, _, err := ConsumePending(dir, Policy{}, t0); err == nil || consumed {
			t.Fatalf("ConsumePending(symlink) = (%v, %v), want false/error", consumed, err)
		}
	})
}

func TestStormedHintFixtureCoalescesRateLimitsAndBoundsState(t *testing.T) {
	dir := t.TempDir()
	t0 := time.Date(2026, 12, 19, 14, 0, 0, 0, time.UTC)
	pol := Policy{MinInterval: 15 * time.Second, MaxPerHour: 3}

	triggeredCount := 0
	rateLimitedCount := 0
	for i := 0; i < 100; i++ {
		ts := t0.Add(time.Duration(i*20) * time.Millisecond)
		res, err := RecordAndConsume(dir, Hint{
			Source:     SourceHook,
			EventID:    fmt.Sprintf("storm-%03d", i),
			ReceivedAt: ts,
		}, pol, ts)
		if err != nil {
			t.Fatalf("storm hint %d: %v", i, err)
		}
		if res.Triggered {
			triggeredCount++
		}
		if res.Verdict == VerdictRateLimited {
			rateLimitedCount++
		}
	}
	if triggeredCount != 1 {
		t.Fatalf("triggeredCount during 2s storm = %d, want 1", triggeredCount)
	}
	if rateLimitedCount != 99 {
		t.Fatalf("rateLimitedCount during 2s storm = %d, want 99", rateLimitedCount)
	}

	consumed, res, err := ConsumePending(dir, pol, t0.Add(20*time.Second))
	if err != nil || !consumed || res.Verdict != VerdictRun {
		t.Fatalf("consume after cooldown = (%v, %+v, %v), want consumed/run", consumed, res, err)
	}

	res, err = RecordAndConsume(dir, Hint{Source: SourceHook, EventID: "storm-cap-3", ReceivedAt: t0.Add(40 * time.Second)}, pol, t0.Add(40*time.Second))
	if err != nil || !res.Triggered {
		t.Fatalf("3rd trigger within hour = (%+v, %v), want triggered", res, err)
	}

	res, err = RecordAndConsume(dir, Hint{Source: SourceHook, EventID: "storm-cap-4", ReceivedAt: t0.Add(60 * time.Second)}, pol, t0.Add(60*time.Second))
	if err != nil || res.Verdict != VerdictRateLimited || res.Triggered {
		t.Fatalf("4th trigger exceeding MaxPerHour=3 = (%+v, %v), want rate_limited", res, err)
	}

	f, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	sum := f.Summary()
	hm := sum.BySource[SourceHook]
	if hm.Triggered != 3 || hm.RateLimited != 100 || hm.Recorded != 102 {
		t.Fatalf("storm hook metrics = %+v, want recorded=102 triggered=3 rateLimited=100", hm)
	}
	if len(f.SeenEventIDs) != MaxSeenEventIDs {
		t.Fatalf("len(SeenEventIDs) = %d, want %d", len(f.SeenEventIDs), MaxSeenEventIDs)
	}
	if len(f.Metrics.RecentDelays) != 3 {
		t.Fatalf("len(RecentDelays) = %d, want 3", len(f.Metrics.RecentDelays))
	}

	info, err := os.Stat(filepath.Join(dir, FileName))
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() >= maxRecordBytes/8 {
		t.Fatalf("wake-hint.json size = %d bytes, expected tightly bounded", info.Size())
	}

	coalesceDir := t.TempDir()
	coalesced := 0
	for i := 0; i < 100; i++ {
		ts := t0.Add(time.Duration(i*10) * time.Millisecond)
		r, err := Record(coalesceDir, Hint{
			Source:     SourceBBPlugin,
			EventID:    fmt.Sprintf("cstorm-%03d", i),
			ReceivedAt: ts,
		}, pol, ts)
		if err != nil {
			t.Fatalf("coalesce storm %d: %v", i, err)
		}
		if r.Verdict == VerdictCoalesced {
			coalesced++
		}
	}
	if coalesced != 99 {
		t.Fatalf("coalesced count = %d, want 99", coalesced)
	}
	consumed, _, err = ConsumePending(coalesceDir, pol, t0.Add(2*time.Second))
	if err != nil || !consumed {
		t.Fatalf("consume after coalesce storm = (%v, %v), want consumed", consumed, err)
	}
	cf, err := Load(coalesceDir)
	if err != nil {
		t.Fatal(err)
	}
	bm := cf.Summary().BySource[SourceBBPlugin]
	if bm.Recorded != 100 || bm.Coalesced != 99 || bm.Triggered != 1 {
		t.Fatalf("coalesce storm metrics = %+v, want recorded=100 coalesced=99 triggered=1", bm)
	}
}

func TestRecentDelaysRingBoundAt32(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 12, 19, 15, 0, 0, 0, time.UTC)
	pol := Policy{MinInterval: MinIntervalFloor, MaxPerHour: MaxPerHourCeiling}

	total := MaxRecentDelays + 12
	for i := 0; i < total; i++ {
		recAt := base.Add(time.Duration(i*5) * time.Second)
		trigAt := recAt.Add(time.Duration(i+1) * 10 * time.Millisecond)
		res, err := RecordAndConsume(dir, Hint{
			Source:     SourceHeadlessExit,
			EventID:    fmt.Sprintf("ring-%03d", i),
			ReceivedAt: recAt,
		}, pol, trigAt)
		if err != nil || !res.Triggered {
			t.Fatalf("step %d = (%+v, %v), want triggered", i, res, err)
		}
	}

	f, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(f.Metrics.RecentDelays) != MaxRecentDelays {
		t.Fatalf("len(RecentDelays) = %d, want %d", len(f.Metrics.RecentDelays), MaxRecentDelays)
	}
	if f.Metrics.RecentDelays[0].DelayMs != int64((12+1)*10) {
		t.Fatalf("oldest retained delay = %d, want %d", f.Metrics.RecentDelays[0].DelayMs, (12+1)*10)
	}
	if f.Metrics.RecentDelays[MaxRecentDelays-1].DelayMs != int64(total*10) {
		t.Fatalf("newest retained delay = %d, want %d", f.Metrics.RecentDelays[MaxRecentDelays-1].DelayMs, total*10)
	}
	sum := f.Summary()
	if sum.TotalTriggered != total || sum.SampleCount != MaxRecentDelays {
		t.Fatalf("Summary = %+v, want totalTriggered=%d sampleCount=%d", sum, total, MaxRecentDelays)
	}
}
