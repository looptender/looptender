package bb

import (
	"context"
	"encoding/json"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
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
