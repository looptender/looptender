package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
