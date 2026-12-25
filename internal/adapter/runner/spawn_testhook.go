package runner

import (
	"os"
	"sync"
)

func ObserveSpawnsForTest(fn func(process *os.Process, workdir string)) func() {
	entry := &spawnTestObserver{fn: fn}
	spawnTestObservers.Lock()
	if spawnTestObservers.entries == nil {
		spawnTestObservers.entries = make(map[*spawnTestObserver]struct{})
	}
	spawnTestObservers.entries[entry] = struct{}{}
	spawnTestObservers.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			spawnTestObservers.Lock()
			delete(spawnTestObservers.entries, entry)
			spawnTestObservers.Unlock()
			entry.active.Wait()
		})
	}
}

type spawnTestObserver struct {
	fn     func(*os.Process, string)
	active sync.WaitGroup
}

var spawnTestObservers struct {
	sync.Mutex
	entries map[*spawnTestObserver]struct{}
}

func observeSpawnForTest(process *os.Process, workdir string) {
	spawnTestObservers.Lock()
	entries := make([]*spawnTestObserver, 0, len(spawnTestObservers.entries))
	for entry := range spawnTestObservers.entries {
		entry.active.Add(1)
		entries = append(entries, entry)
	}
	spawnTestObservers.Unlock()
	for _, entry := range entries {
		func() { defer entry.active.Done(); entry.fn(process, workdir) }()
	}
}

func WrapperAliveForTest(rec Record) bool { return alive(rec.PID) }
