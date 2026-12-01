package supervise

import (
	"testing"
	"time"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

// A check by a supervisor started from a BB thread records which account
// directory its environment names for the route's provider, as a digest and
// never a path. One started any other way records nothing: its environment
// says nothing about BB.
func TestCheckRecordsTheObservedAccountDirectory(t *testing.T) {
	w := newWorld(t, true, false)
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	t.Setenv("BB_THREAD_ID", "")
	w.primary(decide.Observation{State: decide.Idle})
	runTick(t, w, t0)
	if rec, err := state.LoadRouteAccount(w.dir); rec != nil || err != nil {
		t.Fatalf("recorded outside a BB thread: %+v %v", rec, err)
	}
	t.Setenv("BB_THREAD_ID", "thr_example0001")
	runTick(t, w, t0.Add(time.Minute))
	rec, err := state.LoadRouteAccount(w.dir)
	if err != nil || rec == nil {
		t.Fatalf("%+v %v", rec, err)
	}
	o, ok := rec.For("claude-code")
	if !ok || o.Selection != "explicit_directory" || o.DirectoryDigest != state.RouteDirectoryDigest(rec.Key, "claude-code", dir) || o.Source != state.RouteAccountFromSupervisor || !o.ObservedAt.Equal(t0.Add(time.Minute)) {
		t.Fatalf("%+v", o)
	}
	// BB moved to another directory: the next check says so.
	other := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", other)
	runTick(t, w, t0.Add(2*time.Minute))
	rec, _ = state.LoadRouteAccount(w.dir)
	if o, _ := rec.For("claude-code"); o.DirectoryDigest != state.RouteDirectoryDigest(rec.Key, "claude-code", other) {
		t.Fatalf("%+v", o)
	}
	// The variable unset: the provider's default login.
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	runTick(t, w, t0.Add(3*time.Minute))
	rec, _ = state.LoadRouteAccount(w.dir)
	if o, _ := rec.For("claude-code"); o.Selection != "inherited" || o.DirectoryDigest != "" {
		t.Fatalf("%+v", o)
	}
}
