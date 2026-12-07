package supervise

import (
	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/wakecache"
)

func (t *tick) loadWakeCache() *state.WakeCache {
	lifetime := t.loop.Progress.CacheLifetime()
	f, err := state.LoadWakeCache(t.loop.StateDir)
	if err != nil {
		return nil
	}
	if f == nil || f.LifetimeNs != int64(lifetime) {
		f = &state.WakeCache{LifetimeNs: int64(lifetime)}
	}
	return f
}

func (t *tick) saveWakeCache(f *state.WakeCache) {
	if err := state.SaveWakeCache(t.loop.StateDir, f); err != nil {
		t.warn("the record of idle wakes and the prompt cache could not be saved: %v", err)
	}
}

func (t *tick) recordWakeCache(a adapter.Adapter) {
	if t.opts.DryRun {
		return
	}
	f := t.loadWakeCache()
	if f == nil {
		return
	}
	label, source := wakecache.Unknown, wakecache.NoSource
	if r, ok := a.(adapter.TurnEndReader); ok {
		if ended, ok := r.LastTurnEndedAt(); ok {
			if label = wakecache.ByTimes(ended, t.now, t.loop.Progress.CacheLifetime()); label != wakecache.Unknown {
				source = wakecache.FromTimes
			}
		}
	}
	f.Note(t.now, label, source)
	t.saveWakeCache(f)
}

func (t *tick) relabelWakeCache(u adapter.TurnUsage) {
	label := wakecache.ByTokens(u.Input, u.CachedInput, u.CacheWriteInput)
	if t.opts.DryRun || label == wakecache.Unknown {
		return
	}
	f, err := state.LoadWakeCache(t.loop.StateDir)
	if err != nil || f == nil || f.Last == nil || !f.Last.At.Before(t.now) || !t.st.LastSendAttemptAt.Equal(f.Last.At) {
		return
	}
	if f.Relabel(label) {
		t.saveWakeCache(f)
	}
}
