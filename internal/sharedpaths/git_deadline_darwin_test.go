package sharedpaths

import (
	"context"
	"errors"
	"testing"
	"time"
)

// Exercise the same outer fence used by runOwned, without launching a process.
// The callback represents event drain/reap and runs deferred closures before
// returning, just as runOwnedCommand does. Native OS settlement is separate.
func TestSharedPathsCommandDeadlineThroughClosure(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, stage := range []string{"event-drain", "reap", "pipe-close", "kqueue-close"} {
		for _, delta := range []time.Duration{-time.Nanosecond, 0, time.Nanosecond} {
			t.Run(stage+"/"+delta.String(), func(t *testing.T) {
				now := start
				b := budget{end: start.Add(20 * time.Second), now: func() time.Time { return now }}
				closures := 0
				out, err := withCommandBudget(context.Background(), b, func(local budget) (commandResult, error) {
					if !local.end.Equal(start.Add(5 * time.Second)) {
						t.Fatal("command did not retain its own deadline")
					}
					defer func() {
						closures++
						if stage == "kqueue-close" {
							now = local.end.Add(delta)
						}
					}()
					defer func() {
						closures++
						if stage == "pipe-close" {
							now = local.end.Add(delta)
						}
					}()
					now = local.end.Add(-time.Millisecond)
					if stage == "event-drain" || stage == "reap" {
						now = local.end.Add(delta)
					}
					return commandResult{out: []byte("complete"), code: 0, settled: true}, nil
				})
				if closures != 2 {
					t.Fatal("cleanup did not finish before result")
				}
				if delta < 0 {
					if err != nil || string(out.out) != "complete" {
						t.Fatal("on-time result refused", err)
					}
				} else if err == nil || out.out != nil || !out.settled {
					t.Fatal("expired result survived the final command fence")
				}
			})
		}
	}
}

func TestSharedPathsCommandBudgetFailureAndTotalBound(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, total := range []time.Duration{2 * time.Second, 20 * time.Second} {
		for _, mode := range []string{"deadline", "cancel-during-close", "close-error", "unknown-settlement"} {
			t.Run(total.String()+"/"+mode, func(t *testing.T) {
				now := start
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				b := budget{end: start.Add(total), now: func() time.Time { return now }}
				out, err := withCommandBudget(ctx, b, func(local budget) (out commandResult, err error) {
					want := start.Add(5 * time.Second)
					if b.end.Before(want) {
						want = b.end
					}
					if !local.end.Equal(want) {
						t.Fatal("extended enclosing budget")
					}
					defer func() {
						switch mode {
						case "deadline":
							now = want
						case "cancel-during-close":
							cancel()
						case "close-error":
							err = errors.New("fictional closure failure")
						}
					}()
					if mode == "unknown-settlement" {
						return commandResult{out: []byte("partial"), code: -1, settled: false}, errUnavailable
					}
					return commandResult{out: []byte("complete"), code: 0, settled: true}, nil
				})
				if err == nil || out.out != nil {
					t.Fatal("failure retained command output")
				}
				if mode == "unknown-settlement" && out.settled {
					t.Fatal("unknown settlement was promoted")
				}
			})
		}
	}
	for _, mode := range []string{"expired", "cancelled", "missing-clock"} {
		b := budget{end: start.Add(time.Second), now: func() time.Time { return start }}
		ctx, cancel := context.WithCancel(context.Background())
		if mode == "expired" {
			b.end = start
		}
		if mode == "cancelled" {
			cancel()
		}
		if mode == "missing-clock" {
			b.now = nil
		}
		called := false
		_, err := withCommandBudget(ctx, b, func(budget) (commandResult, error) { called = true; return commandResult{}, nil })
		cancel()
		if err == nil || called {
			t.Fatal("invalid command admission invoked body")
		}
	}
}
