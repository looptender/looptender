package supervise

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/bb"
	"github.com/looptender/looptender/internal/adapter/factory"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/state"
)

func TestBBTickRefreshesConcurrencyCacheOnlyWhenActiveAndRateLimited(t *testing.T) {
	base := t.TempDir()
	for _, k := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "APPDATA", "LOCALAPPDATA", "KEEPGOING_REGISTRY_DIR"} {
		if k == "KEEPGOING_REGISTRY_DIR" {
			t.Setenv(k, "")
		} else {
			t.Setenv(k, filepath.Join(base, k))
		}
	}
	t.Setenv("LOOPTENDER_REGISTRY_DIR", filepath.Join(base, "registry"))
	setHost(t, true, 1)

	var concurrencyCalls atomic.Int32
	cfg := &config.Config{
		Version: 1,
		Loop: config.Loop{
			Name:     "bb-cache-loop",
			StateDir: filepath.Join(base, "state"),
			Prompt:   "Continue the fictional work.",
			Agent:    config.Agent{Adapter: "bb", Provider: "codex", BB: &config.BB{Thread: "thr_example1"}},
			Progress: config.Progress{MinWakeInterval: config.Duration{Duration: time.Hour}, StallAfter: config.Duration{Duration: 30 * time.Minute}},
			Errors:   config.ErrorRules{MaxReprompts: 3, Backoff: config.Duration{Duration: 10 * time.Minute}},
		},
	}
	opts := Options{
		Now: t0,
		NewAdapter: factory.Func(func(ag config.Agent, stateDir, _ string) (adapter.Adapter, error) {
			return bb.NewWithRunner(*ag.BB, func(_ context.Context, _ string, args ...string) ([]byte, error) {
				if len(args) >= 2 && args[0] == "concurrency-limit" && args[1] == "status" {
					concurrencyCalls.Add(1)
					return []byte(`{"globalLimit":null,"hosts":[{"id":"host_example123","name":"Example Host","status":"connected","effectiveLimit":14,"automaticLimit":14}]}`), nil
				}
				if len(args) >= 2 && args[0] == "thread" && args[1] == "show" {
					return []byte(`{"thread":{"status":"idle"},"environment":{"hostId":"host_example123"}}`), nil
				}
				if len(args) >= 2 && args[0] == "thread" && args[1] == "list" {
					return []byte(`[]`), nil
				}
				if len(args) >= 2 && args[0] == "thread" && args[1] == "log" {
					return []byte(`[]`), nil
				}
				return []byte(`{"ok":true}`), nil
			}).WithStateDir(stateDir), nil
		}),
	}

	// Held (disabled) tick and --dry-run tick must never query concurrency-limit or write bb-concurrency.json.
	if err := control.Save(cfg.Loop.StateDir, control.File{Enabled: false}); err != nil {
		t.Fatal(err)
	}
	if _, err := Tick(context.Background(), cfg, opts); err != nil {
		t.Fatal(err)
	}
	if concurrencyCalls.Load() != 0 {
		t.Fatalf("disabled tick called concurrency-limit %d time(s)", concurrencyCalls.Load())
	}
	if _, err := os.Stat(filepath.Join(cfg.Loop.StateDir, state.BBConcurrencyFileName)); !os.IsNotExist(err) {
		t.Fatalf("disabled tick created %s", state.BBConcurrencyFileName)
	}

	if err := control.Save(cfg.Loop.StateDir, control.File{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	dryOpts := opts
	dryOpts.DryRun = true
	if _, err := Tick(context.Background(), cfg, dryOpts); err != nil {
		t.Fatal(err)
	}
	if concurrencyCalls.Load() != 0 {
		t.Fatalf("dry-run tick called concurrency-limit %d time(s)", concurrencyCalls.Load())
	}

	// Enabled non-dry-run tick observes BB and caches bb-concurrency.json.
	if _, err := Tick(context.Background(), cfg, opts); err != nil {
		t.Fatal(err)
	}
	if concurrencyCalls.Load() != 1 {
		t.Fatalf("active tick expected 1 concurrency-limit call, got %d", concurrencyCalls.Load())
	}
	rec, err := state.LoadBBConcurrency(cfg.Loop.StateDir)
	if err != nil || rec == nil || rec.EffectiveLimit != 14 || rec.HostID != "host_example123" || !rec.CheckedAt.Equal(t0) {
		t.Fatalf("unexpected cached record: %+v (%v)", rec, err)
	}

	// A repeat tick within the refresh window does not re-query concurrency-limit.
	opts.Now = t0.Add(5 * time.Minute)
	if _, err := Tick(context.Background(), cfg, opts); err != nil {
		t.Fatal(err)
	}
	if concurrencyCalls.Load() != 1 {
		t.Fatalf("rate-limited repeat tick should not re-query, got %d calls", concurrencyCalls.Load())
	}

	// After the interval (15m), the cache refreshes again.
	opts.Now = t0.Add(20 * time.Minute)
	if _, err := Tick(context.Background(), cfg, opts); err != nil {
		t.Fatal(err)
	}
	if concurrencyCalls.Load() != 2 {
		t.Fatalf("expected refresh after interval, got %d calls", concurrencyCalls.Load())
	}
}
