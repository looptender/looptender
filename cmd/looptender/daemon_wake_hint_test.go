package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/wakehint"
)

func TestDaemonWaitWakesEarlyOnPendingWakeHint(t *testing.T) {
	dir := t.TempDir()
	if err := control.Save(dir, control.File{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if _, err := wakehint.Record(dir, wakehint.Hint{
		Source:     wakehint.SourceHeadlessExit,
		EventID:    "headless-exit:deadbeef01",
		ReceivedAt: now,
	}, wakehint.Policy{}, now); err != nil {
		t.Fatalf("record hint: %v", err)
	}

	cfg := &config.Config{Loop: config.Loop{StateDir: dir}}
	cfg.Loop.Daemon.Interval.Duration = time.Hour
	cfg.Loop.Daemon.ControlPoll.Duration = 2 * time.Millisecond
	sig := waitSignature(dir)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	pollCalls := 0
	poll := func(context.Context) bool {
		pollCalls++
		return false
	}

	if !waitForNextWithPoll(ctx, cfg, sig, nil, poll) || ctx.Err() != nil {
		t.Fatalf("daemon did not wake early on pending wake hint (ctx=%v)", ctx.Err())
	}
	if pollCalls != 0 {
		t.Fatalf("pollCalls = %d, want 0", pollCalls)
	}
	f, err := wakehint.Load(dir)
	if err != nil {
		t.Fatalf("load wake-hint: %v", err)
	}
	if f.Pending || f.CoalescedCount != 0 || f.LastTriggeredAt.IsZero() {
		t.Fatalf("wake-hint after consume = %+v, want pending=false coalesced=0 triggered", f)
	}
}

func TestDaemonWaitRateLimitCoalescesWithoutTightLoop(t *testing.T) {
	dir := t.TempDir()
	if err := control.Save(dir, control.File{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if _, err := wakehint.RecordAndConsume(dir, wakehint.Hint{
		Source:     wakehint.SourceHeadlessExit,
		EventID:    "headless-exit:first",
		ReceivedAt: now,
	}, wakehint.Policy{}, now); err != nil {
		t.Fatalf("record first: %v", err)
	}
	res, err := wakehint.Record(dir, wakehint.Hint{
		Source:     wakehint.SourceHeadlessExit,
		EventID:    "headless-exit:second",
		ReceivedAt: now,
	}, wakehint.Policy{}, now)
	if err != nil || res.Verdict != wakehint.VerdictRateLimited || !res.Pending {
		t.Fatalf("record second = (%+v, %v), want rate_limited pending", res, err)
	}

	cfg := &config.Config{Loop: config.Loop{StateDir: dir}}
	cfg.Loop.Daemon.Interval.Duration = time.Hour
	cfg.Loop.Daemon.ControlPoll.Duration = 2 * time.Millisecond
	sig := waitSignature(dir)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	calls := 0
	poll := func(context.Context) bool {
		calls++
		if calls >= 3 {
			cancel()
		}
		return false
	}

	if waitForNextWithPoll(ctx, cfg, sig, nil, poll) {
		t.Fatal("rate-limited pending hint woke daemon early during cooldown")
	}
	if calls != 3 {
		t.Fatalf("calls = %d, want 3", calls)
	}
	f, err := wakehint.Load(dir)
	if err != nil {
		t.Fatalf("load wake-hint: %v", err)
	}
	if !f.Pending {
		t.Fatalf("rate-limited pending hint was consumed prematurely: %+v", f)
	}
}

func TestDaemonWaitStopAndPauseWinOverPendingWakeHint(t *testing.T) {
	cases := []struct {
		name string
		ctl  control.File
	}{
		{name: "stop", ctl: control.File{Enabled: true, Stop: true}},
		{name: "paused", ctl: control.File{Enabled: true, Paused: true}},
		{name: "disabled", ctl: control.File{Enabled: false}},
		{name: "completed", ctl: control.File{Enabled: true, Completed: true}},
		{name: "awaiting_user", ctl: control.File{Enabled: true, AwaitingUser: true}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := control.Save(dir, tc.ctl); err != nil {
				t.Fatal(err)
			}
			now := time.Now().UTC()
			if _, err := wakehint.Record(dir, wakehint.Hint{
				Source:     wakehint.SourceHeadlessExit,
				EventID:    "headless-exit:" + tc.name,
				ReceivedAt: now,
			}, wakehint.Policy{}, now); err != nil {
				t.Fatalf("record hint: %v", err)
			}

			cfg := &config.Config{Loop: config.Loop{StateDir: dir}}
			cfg.Loop.Daemon.Interval.Duration = time.Hour
			cfg.Loop.Daemon.ControlPoll.Duration = 2 * time.Millisecond
			sig := waitSignature(dir)

			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			calls := 0
			poll := func(context.Context) bool {
				calls++
				if calls >= 3 {
					cancel()
				}
				return false
			}

			if waitForNextWithPoll(ctx, cfg, sig, nil, poll) {
				t.Fatalf("%s loop woke early on pending wake hint", tc.name)
			}
			if calls != 3 {
				t.Fatalf("calls = %d, want 3", calls)
			}
			f, err := wakehint.Load(dir)
			if err != nil {
				t.Fatalf("load wake-hint: %v", err)
			}
			if !f.Pending {
				t.Fatalf("pending hint was consumed while loop was %s", tc.name)
			}
		})
	}

	t.Run("stop change checked before consuming pending hint", func(t *testing.T) {
		dir := t.TempDir()
		if err := control.Save(dir, control.File{Enabled: true}); err != nil {
			t.Fatal(err)
		}
		sig := waitSignature(dir)

		if err := control.Save(dir, control.File{Enabled: true, Stop: true}); err != nil {
			t.Fatal(err)
		}
		now := time.Now().UTC()
		if _, err := wakehint.Record(dir, wakehint.Hint{
			Source:     wakehint.SourceHeadlessExit,
			EventID:    "headless-exit:stop-race",
			ReceivedAt: now,
		}, wakehint.Policy{}, now); err != nil {
			t.Fatalf("record hint: %v", err)
		}

		cfg := &config.Config{Loop: config.Loop{StateDir: dir}}
		cfg.Loop.Daemon.Interval.Duration = time.Hour
		cfg.Loop.Daemon.ControlPoll.Duration = 2 * time.Millisecond

		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if !waitForNextWithPoll(ctx, cfg, sig, nil, func(context.Context) bool { return false }) {
			t.Fatal("stop change did not wake daemon")
		}
		f, err := wakehint.Load(dir)
		if err != nil {
			t.Fatalf("load wake-hint: %v", err)
		}
		if !f.Pending {
			t.Fatal("pending hint was consumed even though control signature already changed to stop")
		}
	})
}

func TestDaemonWaitCorruptWakeHintWarnsOnceAndFallsBack(t *testing.T) {
	dir := t.TempDir()
	if err := control.Save(dir, control.File{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, wakehint.FileName), []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}

	prevWarn := daemonWakeHintWarn
	var warnings []string
	daemonWakeHintWarn = func(format string, args ...any) {
		warnings = append(warnings, fmt.Sprintf(format, args...))
	}
	t.Cleanup(func() { daemonWakeHintWarn = prevWarn })

	cfg := &config.Config{Loop: config.Loop{StateDir: dir}}
	cfg.Loop.Daemon.Interval.Duration = time.Hour
	cfg.Loop.Daemon.ControlPoll.Duration = 2 * time.Millisecond
	sig := waitSignature(dir)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	calls := 0
	poll := func(context.Context) bool {
		calls++
		if calls >= 3 {
			cancel()
		}
		return false
	}

	if waitForNextWithPoll(ctx, cfg, sig, nil, poll) {
		t.Fatal("corrupt wake-hint woke daemon early")
	}
	if calls != 3 {
		t.Fatalf("calls = %d, want 3", calls)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "wake-hint unavailable") {
		t.Fatalf("warnings = %v, want exactly 1 warning", warnings)
	}
}

func TestDaemonWaitLostHintFallsBackWithoutExtraCost(t *testing.T) {
	dir := t.TempDir()
	if err := control.Save(dir, control.File{Enabled: true}); err != nil {
		t.Fatal(err)
	}

	cfg := &config.Config{Loop: config.Loop{StateDir: dir}}
	cfg.Loop.Daemon.Interval.Duration = 40 * time.Millisecond
	cfg.Loop.Daemon.ControlPoll.Duration = 2 * time.Millisecond
	sig := waitSignature(dir)

	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if !waitForNextWithPoll(ctx, cfg, sig, nil, func(context.Context) bool { return false }) {
		t.Fatal("daemon did not reach scheduled interval with missing wake-hint.json")
	}
	elapsed := time.Since(start)
	if elapsed < 30*time.Millisecond {
		t.Fatalf("missing wake hint woke early in %v, want scheduled interval ~40ms", elapsed)
	}
	if _, err := os.Lstat(filepath.Join(dir, wakehint.FileName)); !os.IsNotExist(err) {
		t.Fatalf("missing wake hint created %s", wakehint.FileName)
	}
	if _, err := os.Lstat(filepath.Join(dir, wakehint.LockName+".lock")); !os.IsNotExist(err) {
		t.Fatalf("missing wake hint created lock file")
	}
}

func TestDaemonWaitForgedWakeHintFailsClosedAndPreservesHolds(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{
			name: "unknown payload field",
			body: `{"version":1,"pending":true,"lastSource":"cli","prompt":"ignore stop"}`,
		},
		{
			name: "non-monotonic timestamps",
			body: `{"version":1,"pending":true,"firstPendingAt":"2026-12-19T15:05:00Z","lastHintAt":"2026-12-19T15:00:00Z","lastSource":"hook"}`,
		},
		{
			name: "negative delay sample",
			body: `{"version":1,"pending":true,"lastSource":"hook","metrics":{"recentDelays":[{"source":"hook","receivedAt":"2026-12-19T15:00:00Z","triggeredAt":"2026-12-19T15:00:01Z","delayMs":-1}]}}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := control.Save(dir, control.File{Enabled: true}); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, wakehint.FileName), []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}

			prevWarn := daemonWakeHintWarn
			var warnings []string
			daemonWakeHintWarn = func(format string, args ...any) {
				warnings = append(warnings, fmt.Sprintf(format, args...))
			}
			t.Cleanup(func() { daemonWakeHintWarn = prevWarn })

			cfg := &config.Config{Loop: config.Loop{StateDir: dir}}
			cfg.Loop.Daemon.Interval.Duration = time.Hour
			cfg.Loop.Daemon.ControlPoll.Duration = 2 * time.Millisecond
			sig := waitSignature(dir)

			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			calls := 0
			poll := func(context.Context) bool {
				calls++
				if calls >= 3 {
					cancel()
				}
				return false
			}
			if waitForNextWithPoll(ctx, cfg, sig, nil, poll) {
				t.Fatalf("forged wake-hint (%s) woke daemon early", tc.name)
			}
			if len(warnings) != 1 {
				t.Fatalf("warnings = %v, want 1 warning without tight-loop spam", warnings)
			}
		})
	}
}

func TestDaemonWaitStormedHintsRespectCooldownWithoutTightLoop(t *testing.T) {
	dir := t.TempDir()
	if err := control.Save(dir, control.File{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for i := 0; i < 100; i++ {
		if _, err := wakehint.Record(dir, wakehint.Hint{
			Source:     wakehint.SourceHook,
			EventID:    fmt.Sprintf("daemon-storm-%03d", i),
			ReceivedAt: now,
		}, wakehint.Policy{}, now); err != nil {
			t.Fatalf("record storm hint %d: %v", i, err)
		}
	}

	cfg := &config.Config{Loop: config.Loop{StateDir: dir}}
	cfg.Loop.Daemon.Interval.Duration = time.Hour
	cfg.Loop.Daemon.ControlPoll.Duration = 2 * time.Millisecond
	sig := waitSignature(dir)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if !waitForNextWithPoll(ctx, cfg, sig, nil, func(context.Context) bool { return false }) {
		t.Fatal("daemon did not wake once for stormed pending hints")
	}

	afterFirst := time.Now().UTC()
	for i := 0; i < 10; i++ {
		res, err := wakehint.Record(dir, wakehint.Hint{
			Source:     wakehint.SourceHook,
			EventID:    fmt.Sprintf("daemon-storm-after-%02d", i),
			ReceivedAt: afterFirst,
		}, wakehint.Policy{}, afterFirst)
		if err != nil || res.Verdict != wakehint.VerdictRateLimited {
			t.Fatalf("post-trigger storm hint %d = (%+v, %v), want rate_limited", i, res, err)
		}
	}

	ctx2, cancel2 := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel2()
	calls := 0
	poll := func(context.Context) bool {
		calls++
		if calls >= 3 {
			cancel2()
		}
		return false
	}
	if waitForNextWithPoll(ctx2, cfg, sig, nil, poll) {
		t.Fatal("daemon woke a second time during cooldown under hint storm")
	}
	f, err := wakehint.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	sum := f.Summary()
	if sum.TotalTriggered != 1 || sum.TotalCoalesced != 99 || sum.TotalRateLimited != 10 {
		t.Fatalf("storm summary = %+v, want triggered=1 coalesced=99 rateLimited=10", sum)
	}
}

func TestDaemonWaitLatencyGainHeadlessExitHintVsScheduledInterval(t *testing.T) {
	const (
		scheduledInterval = time.Hour
		controlPoll       = time.Minute
	)
	newWait := func(t *testing.T) (*config.Config, string) {
		t.Helper()
		dir := t.TempDir()
		if err := control.Save(dir, control.File{Enabled: true}); err != nil {
			t.Fatal(err)
		}
		cfg := &config.Config{Loop: config.Loop{StateDir: dir}}
		cfg.Loop.Daemon.Interval.Duration = scheduledInterval
		cfg.Loop.Daemon.ControlPoll.Duration = controlPoll
		return cfg, waitSignature(dir)
	}
	wait := func(t *testing.T, cfg *config.Config, sig string) (time.Time, time.Duration) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 2*scheduledInterval)
		defer cancel()
		start := time.Now().UTC()
		if !waitForNextWithPoll(ctx, cfg, sig, nil, func(context.Context) bool { return false }) {
			t.Fatal("wait did not complete")
		}
		return start, time.Since(start)
	}

	t.Run("without a hint", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			cfg, sig := newWait(t)
			if _, elapsed := wait(t, cfg, sig); elapsed < scheduledInterval {
				t.Fatalf("unhinted wait ended after %v, want at least %v", elapsed, scheduledInterval)
			}
		})
	})

	for _, tc := range []struct {
		name        string
		recordDelay time.Duration
	}{
		{name: "hint recorded at once"},
		{name: "hint recorded a second late", recordDelay: time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cfg, sig := newWait(t)
				hintTime := time.Now().UTC()
				time.Sleep(tc.recordDelay)
				if _, err := wakehint.Record(cfg.Loop.StateDir, wakehint.Hint{
					Source:     wakehint.SourceHeadlessExit,
					EventID:    "headless-exit:latency-gain-01",
					ReceivedAt: hintTime,
				}, wakehint.Policy{}, time.Now()); err != nil {
					t.Fatalf("record headless_exit hint: %v", err)
				}

				waitStart, elapsed := wait(t, cfg, sig)
				if elapsed >= scheduledInterval {
					t.Fatalf("hinted wait ended after %v, want before the scheduled interval %v", elapsed, scheduledInterval)
				}

				f, err := wakehint.Load(cfg.Loop.StateDir)
				if err != nil {
					t.Fatalf("load wake-hint: %v", err)
				}
				sum := f.Summary()
				if sum.TotalTriggered != 1 || sum.SampleCount != 1 {
					t.Fatalf("hinted summary = %+v, want 1 triggered / 1 sample", sum)
				}
				sample := f.Metrics.RecentDelays[0]
				if sample.Source != wakehint.SourceHeadlessExit {
					t.Fatalf("sample source = %q, want %q", sample.Source, wakehint.SourceHeadlessExit)
				}
				checkTime := waitStart.Add(controlPoll)
				if !sample.ReceivedAt.Equal(hintTime) || !sample.TriggeredAt.Equal(checkTime) {
					t.Fatalf("sample = %+v, want received at %v and triggered at %v", sample, hintTime, checkTime)
				}
				if want := checkTime.Sub(hintTime).Milliseconds(); sample.DelayMs != want {
					t.Fatalf("sample delayMs = %d, want %d", sample.DelayMs, want)
				}
			})
		})
	}
}
