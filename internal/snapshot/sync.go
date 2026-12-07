package snapshot

import (
	"os"
	"sync/atomic"
	"testing"
)

var skipSync atomic.Bool

func Sync(f *os.File) error {
	if skipSync.Load() {
		return nil
	}
	return f.Sync()
}

//go:noinline
func SkipSyncInTests() {
	if !testing.Testing() {
		panic("snapshot: SkipSyncInTests called outside a test binary")
	}
	skipSync.Store(true)
}
