package bb

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
)

func TestLargeRosterBoundedDiscovery(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprint("unreadable=", fail), func(t *testing.T) {
			var ids []map[string]string
			for i := range 151 {
				ids = append(ids, map[string]string{"id": fmt.Sprintf("thr_lane%d", i)})
			}
			list, _ := json.Marshal(ids)
			var active, peak, shows, queries atomic.Int32
			started := make(chan struct{})
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			a := NewWithRunner(config.BB{Thread: "thr_parent"}, func(ctx context.Context, _ string, args ...string) ([]byte, error) {
				if args[1] == "list" {
					return list, nil
				}
				n := active.Add(1)
				defer active.Add(-1)
				for p := peak.Load(); n > p; p = peak.Load() {
					if peak.CompareAndSwap(p, n) {
						break
					}
				}
				if args[1] == "show" {
					switch shows.Add(1) {
					case 1:
						select {
						case <-started:
						case <-ctx.Done():
							return nil, ctx.Err()
						}
					case 2:
						close(started)
					}
					return fmt.Appendf(nil, `{"thread":{"id":%q,"parentThreadId":"thr_parent","status":"idle"}}`, args[2]), nil
				}
				queries.Add(1)
				if args[3] == "thr_lane150" {
					return []byte(`[{"threadId":"thr_lane150","status":"pending"}]`), nil
				}
				if fail && args[3] == "thr_lane149" {
					return []byte("null"), nil
				}
				return []byte("[]"), nil
			})
			_, unknown, pending, _, healthy := a.childWork(ctx)
			if unknown != fail || a.directChildren.Complete == fail || len(healthy) != 151 || len(pending) != 1 || pending[0] != "thr_lane150" || queries.Load() != 151 || peak.Load() < 2 || peak.Load() > 4 || active.Load() != 0 {
				t.Fatalf("unknown=%v complete=%v healthy=%d pending=%v queries=%d peak=%d", unknown, a.directChildren.Complete, len(healthy), pending, queries.Load(), peak.Load())
			}
		})
	}
}

func TestChildRosterCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var calls atomic.Int32
	a := NewWithRunner(config.BB{Thread: "thr_parent"}, func(ctx context.Context, _ string, args ...string) ([]byte, error) {
		if args[1] == "list" {
			return []byte(`[{"id":"thr_a"},{"id":"thr_b"},{"id":"thr_c"},{"id":"thr_d"},{"id":"thr_e"}]`), nil
		}
		if calls.Add(1) == 1 {
			cancel()
		}
		<-ctx.Done()
		return nil, ctx.Err()
	})
	_, unknown, _, _, _ := a.childWork(ctx)
	if !unknown || a.directChildren.Complete || calls.Load() > 4 {
		t.Fatalf("unknown=%v complete=%v calls=%d", unknown, a.directChildren.Complete, calls.Load())
	}
}

func TestChildRosterBackgroundScans(t *testing.T) {
	for _, tc := range []struct {
		name    string
		pending []string
		logs    int32
	}{
		{"cancel during first scan", nil, 1},
		{"confirmed input skips scans", []string{"thr_b", "thr_d"}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var logs atomic.Int32
			a := NewWithRunner(config.BB{Thread: "thr_parent"}, func(ctx context.Context, _ string, args ...string) ([]byte, error) {
				switch args[1] {
				case "list":
					return []byte(`[
 {"id":"thr_a","activity":{"activeBackgroundCommandCount":1}},
 {"id":"thr_d"},
 {"id":"thr_c","activity":{"activeWorkflowCount":1}},
 {"id":"thr_b","activity":{"activeBackgroundAgentCount":1}}]`), nil
				case "show":
					return fmt.Appendf(nil, `{"thread":{"id":%q,"parentThreadId":"thr_parent","status":"idle"}}`, args[2]), nil
				case "interactions":
					if slices.Contains(tc.pending, args[3]) {
						return fmt.Appendf(nil, `[{"threadId":%q,"status":"pending"}]`, args[3]), nil
					}
				case "log":
					logs.Add(1)
					cancel()
					return nil, ctx.Err()
				}
				return []byte("[]"), nil
			})
			active, unknown, pending, _, healthy := a.childWork(ctx)
			if logs.Load() != tc.logs || !unknown || active != 0 || len(healthy) != 4 || !slices.Equal(pending, tc.pending) {
				t.Fatalf("logs=%d unknown=%v complete=%v healthy=%v pending=%v", logs.Load(), unknown, a.directChildren.Complete, healthy, pending)
			}
			if _, ok := decide.LaneRoster(a.directChildren); ok {
				t.Fatal("incomplete activity accepted for lane progress")
			}
			for _, id := range pending {
				if !a.directChildren.States[id].PendingInteraction {
					t.Fatalf("missing pending interaction for %s", id)
				}
			}
		})
	}
}

func TestChildRecoveryUsesConsistentLanes(t *testing.T) {
	const background = `{"id":"thr_work","activity":{"activeBackgroundAgentCount":1}}`
	const flagged = `{"id":"thr_failed","hasPendingInteraction":true}`
	for _, tc := range []struct {
		name, work, failed string
		full, overflow     bool
	}{
		{"counts and pending", background, flagged, false, false},
		{"malformed rows", `{"id":"thr_work","activity":null}`, `{"id":"thr_failed","hasPendingInteraction":null}`, false, false},
		{"status and duplicate", `{"id":"thr_work","status":"active"}`, `{"id":"thr_failed"},` + flagged, false, false},
		{"changed full listing", background, flagged, true, false},
		{"changed overflowing listing", background, flagged, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lists := 0
			a := NewWithRunner(config.BB{Thread: "thr_parent"}, func(_ context.Context, _ string, args ...string) ([]byte, error) {
				switch args[1] {
				case "list":
					lists++
					rows := []string{tc.work, tc.failed, `{"id":"thr_good"}`, `{"id":"thr_retry"}`}
					if tc.full {
						if lists == 1 {
							rows[0], rows[1] = `{"id":"thr_work"}`, `{"id":"thr_failed"}`
						}
						for len(rows) < 200 {
							rows = append(rows, fmt.Sprintf(`{"id":"thr_example_%d"}`, len(rows)))
						}
						if tc.overflow && lists == 2 {
							rows = append(rows, `{"id":"thr_extra"}`)
						}
					} else {
						rows = append(rows, "false")
					}
					return []byte("[" + strings.Join(rows, ",") + "]"), nil
				case "show":
					if args[2] == "thr_extra" {
						t.Error("inspected overflow lane")
					}
					status := "idle"
					switch args[2] {
					case "thr_good":
						status = "active"
					case "thr_failed", "thr_retry":
						status = "error"
					}
					return fmt.Appendf(nil, `{"thread":{"id":%q,"parentThreadId":"thr_parent","status":%q,"activeBackgroundAgentCount":0}}`, args[2], status), nil
				case "interactions":
					return []byte("[]"), nil
				case "log":
					return []byte("[" + at(`{"type":"turn/completed","data":{"status":"completed"}}`, now.Add(-time.Minute)) + "]"), nil
				}
				t.Errorf("unexpected read %v", args)
				return nil, fmt.Errorf("unexpected read")
			})
			a.CheckAt(now)
			active, unknown, waiting, errored, healthy := a.childWork(context.Background())
			if !unknown || a.directChildren.Complete || len(waiting) != 0 || (lists == 2) != tc.full || active != 1 || !slices.Equal(a.activeChildIDs, []string{"thr_good"}) || !slices.Equal(errored, []string{"thr_retry"}) || !slices.Contains(healthy, "thr_good") || slices.Contains(healthy, "thr_work") {
				t.Fatalf("unverified=%t lists=%d active=%v errored=%v healthy=%v waiting=%v", unknown, lists, a.activeChildIDs, errored, healthy, waiting)
			}
		})
	}
}
