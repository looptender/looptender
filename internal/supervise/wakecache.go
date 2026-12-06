package supervise

import (
	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/wakecache"
)

// loadWakeCache returns the record for the loop's configured cache lifetime:
// the saved one, a new one when there is none or the saved one was made with
// another lifetime, and nil when the saved one cannot be read (it is then
// left as it is and nothing is counted).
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

// recordWakeCache runs once the adapter accepted an ordinary idle wake. It
// labels the wake from the time the previous turn ended, when the adapter
// knows it, and counts it in state.WakeCacheName. The wake has been sent:
// nothing here can withhold, move or change it, and no decision reads the
// record. A dry run counts nothing.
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

// relabelWakeCache replaces the latest idle wake's label with one made from
// the token counts of the turn that wake started, when those counts have a
// shape wakecache.ByTokens reads. u is a turn this check recorded for the
// first time. It is that wake's turn only when the wake was sent at an
// earlier check and nothing has been sent since, which lastSend says.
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
