package main

import (
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
)

func stubAccountsInUse(t *testing.T, ids *atomic.Value) {
	t.Helper()
	accountUsageInUseNow = accountUsageInUseCache{}
	accountUsageInUseSource = func(string, time.Time) map[string]bool {
		m, _ := ids.Load().(map[string]bool)
		return m
	}
	t.Cleanup(func() {
		accountUsageInUseSource = accountUsageAccountsInUse
		accountUsageInUseNow = accountUsageInUseCache{}
	})
}

func TestUsageInUseAccountIsReadEveryFiveMinutes(t *testing.T) {
	dir, e := signedInFixture(t, "codex")
	var inUse atomic.Value
	inUse.Store(map[string]bool{e.ID: true})
	stubAccountsInUse(t, &inUse)
	at := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	for usageDefaultJitter(e.ID, at) == 0 {
		at = at.Add(time.Second)
	}
	w := startUsageWorker(t, dir, at)
	waitUsage(t, func() bool { p, _ := accounts.LoadUsagePolling(dir); return len(p.Entries) == 1 })
	w.advance(accountUsageDefaultJitter + time.Second)
	waitUsage(t, func() bool { return w.calls.Load() == 1 })
	waitUsage(t, func() bool {
		p, _ := accounts.LoadUsagePolling(dir)
		return p.Entries[0].AttemptAt != nil && p.Entries[0].NextAt.Before(w.now().Add(accountUsageDefaultCadence))
	})
	p, _ := usageRecords(t, dir)
	if next := p.Entries[0].NextAt.Sub(w.now()); next < accountUsageInUseCadence || next > accountUsageInUseCadence+accountUsageInUseJitter {
		t.Fatalf("next read of an account in use in %v", next)
	}
	w.advance(accountUsageCadence / 2)
	if w.calls.Load() != 1 {
		t.Fatal("an account in use was read sooner than five minutes")
	}
	w.advance(accountUsageCadence/2 + accountUsageInUseJitter + time.Second)
	waitUsage(t, func() bool { return w.calls.Load() == 2 })

	inUse.Store(map[string]bool{})
	w.advance(accountUsageInUseCadence + accountUsageInUseJitter + time.Second)
	waitUsage(t, func() bool { return w.calls.Load() == 3 })
	w.advance(accountUsageInUseCadence + accountUsageInUseJitter + time.Second)
	w.advance(accountUsageInUseCadence)
	if w.calls.Load() != 3 {
		t.Fatalf("an idle account was read at the in-use cadence: %d", w.calls.Load())
	}
	w.advance(accountUsageDefaultCadence)
	waitUsage(t, func() bool { return w.calls.Load() == 4 })
}

func TestUsageDueAtPullsAnIdleScheduleForwardOnlyWhileHealthy(t *testing.T) {
	at := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	p := accounts.UsagePoll{ID: "fictional-account", AttemptAt: &at, NextAt: at.Add(accountUsageDefaultCadence)}
	if got := accountUsageDueAt(p, false); !got.Equal(p.NextAt) {
		t.Fatalf("idle: %v", got)
	}
	if got := accountUsageDueAt(p, true); !got.Equal(at.Add(usageInUseDelay(p.ID, at))) {
		t.Fatalf("in use: %v", got)
	}
	p.Failures = 1
	if got := accountUsageDueAt(p, true); !got.Equal(p.NextAt) {
		t.Fatalf("backoff shortened by use: %v", got)
	}
	p.Failures, p.NextAt = 0, at.Add(time.Minute)
	if got := accountUsageDueAt(p, true); !got.Equal(p.NextAt) {
		t.Fatalf("an earlier schedule was pushed back: %v", got)
	}
	p.AttemptAt = nil
	if got := accountUsageDueAt(p, true); !got.Equal(p.NextAt) {
		t.Fatalf("never attempted: %v", got)
	}
}

func TestUsageInUseReadsAreSpreadWithinOneMinuteAfterFiveMinutes(t *testing.T) {
	at := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	due := func(id string, started time.Time) time.Duration {
		p := accounts.UsagePoll{ID: id, AttemptAt: &started, NextAt: started.Add(accountUsageDefaultCadence)}
		return accountUsageDueAt(p, true).Sub(started)
	}
	spread := map[time.Duration]bool{}
	for i := range 300 {
		started := at.Add(time.Duration(i%7) * time.Second)
		id := "fictional-account-" + strconv.Itoa(i)
		d := due(id, started)
		if d < accountUsageInUseCadence {
			t.Fatalf("%s read again %v after its last read started; want at least five minutes", id, d)
		}
		if d > accountUsageInUseCadence+accountUsageInUseJitter {
			t.Fatalf("%s read again %v after its last read started; want at most six minutes", id, d)
		}
		if started.Equal(at) {
			spread[d] = true
		}
	}
	if len(spread) < 10 {
		t.Fatalf("accounts read at the same instant are due at %d distinct times", len(spread))
	}
	if a, b := due("fictional-account-rocket", at), due("fictional-account-comet", at); a == b {
		t.Fatalf("two accounts read at the same instant are both due %v later", a)
	}
}

func TestUsageInUseComesFromRunningLoops(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	accountsDir, regDir := isolateAccountUseTestUserDir(t, root)
	t.Setenv("BB_THREAD_ID", "")
	now := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	var running, paused, idle accounts.Entry
	if err := accounts.Update(accountsDir, func(f *accounts.File) error {
		for i, label := range []string{"Running", "Paused", "Idle"} {
			dir := filepath.Join(root, "claude-"+label)
			e := accounts.NewEntry(*f, accounts.Entry{
				Label: label, Provider: "claude-code", Mode: "explicit_directory",
				CLI: filepath.Join(root, "never-exec-claude"), Directory: dir, Workdir: root,
			}, "", now.Add(-time.Hour), nil)
			f.Entries = append(f.Entries, e)
			switch i {
			case 0:
				running = e
			case 1:
				paused = e
			default:
				idle = e
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		id   string
		ctl  control.File
	}{
		{"loop-running", running.ID, control.File{Enabled: true}},
		{"loop-paused", paused.ID, control.File{Enabled: true, Paused: true}},
	} {
		cfg, st := writeTestLoopConfig(t, filepath.Join(root, "loops", c.name), c.name, c.id)
		if _, err := registry.Add(regDir, c.name, cfg, st); err != nil {
			t.Fatal(err)
		}
		if err := control.Save(st, c.ctl); err != nil {
			t.Fatal(err)
		}
	}
	got := accountUsageLoopAccounts(accountsDir, now)
	if !got[running.ID] || got[paused.ID] || got[idle.ID] || len(got) != 1 {
		t.Fatalf("in use %v; want only the running loop's account", got)
	}
}
