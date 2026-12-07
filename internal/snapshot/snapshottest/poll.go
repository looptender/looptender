package snapshottest

import (
	"runtime"
	"sync"
	"sync/atomic"
)

type TB interface {
	Helper()
	Errorf(format string, args ...any)
	Failed() bool
}

func ReadersPoll(t TB, saves int, read func() error, save func(i int) error) {
	t.Helper()
	var stop atomic.Bool
	var wg sync.WaitGroup
	const readers = 4
	counts := make([]atomic.Int64, readers)
	for r := 0; r < readers; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for !stop.Load() {
				if err := read(); err != nil {
					t.Errorf("read while a save was in progress: %v", err)
					return
				}
				counts[r].Add(1)
			}
		}()
	}
	for i := 1; i <= saves && !t.Failed(); i++ {
		if err := save(i); err != nil {
			t.Errorf("save %d of %d while readers polled: %v", i, saves, err)
		}
	}
	for done := false; !done && !t.Failed(); runtime.Gosched() {
		done = true
		for r := range counts {
			done = done && counts[r].Load() >= 2
		}
	}
	stop.Store(true)
	wg.Wait()
}
