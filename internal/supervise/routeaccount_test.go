package supervise

import (
	"testing"
	"time"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

// A check by a supervisor started from a BB Claude thread records which
// Claude directory its environment names, as a digest and never a path,
// with the time the environment was captured: the supervisor's start. One
// started any other way records nothing.
func TestCheckRecordsTheObservedAccountDirectory(t *testing.T) {
	w := newWorld(t, true, false)
	dir := t.TempDir()
	started := t0.Add(-time.Hour)
	routeAccountCapturedAt = func() time.Time { return started }
	t.Cleanup(func() { routeAccountCapturedAt = func() time.Time { return processStart } })
	w.primary(decide.Observation{State: decide.Idle})
	// Each of these environments says nothing about BB's Claude threads.
	for name, env := range map[string][3]string{
		"not a BB thread":                {"", "1", dir},
		"a BB thread of another agent":   {"thr_example0001", "", dir},
		"no directory named":             {"thr_example0001", "1", ""},
		"a directory that is not a path": {"thr_example0001", "1", "relative"},
	} {
		t.Setenv("BB_THREAD_ID", env[0])
		t.Setenv("CLAUDECODE", env[1])
		t.Setenv("CLAUDE_CONFIG_DIR", env[2])
		runTick(t, w, t0)
		if rec, err := state.LoadRouteAccount(w.dir); rec != nil || err != nil {
			t.Fatalf("%s: recorded %+v %v", name, rec, err)
		}
	}
	t.Setenv("BB_THREAD_ID", "thr_example0001")
	t.Setenv("CLAUDECODE", "1")
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	runTick(t, w, t0.Add(time.Minute))
	rec, err := state.LoadRouteAccount(w.dir)
	if err != nil || rec == nil {
		t.Fatalf("%+v %v", rec, err)
	}
	o, ok := rec.For("claude-code")
	if !ok || o.DirectoryDigest != state.RouteDirectoryDigest(rec.Key, "claude-code", dir) || o.Source != state.RouteAccountFromSupervisor || !o.ObservedAt.Equal(started) {
		t.Fatalf("%+v", o)
	}
	if len(rec.Observations) != 1 {
		t.Fatalf("something was inferred for another provider: %+v", rec.Observations)
	}
	// The same supervisor checks for more than a day. Its environment is
	// what it was at its start, so the observation keeps that time: it is
	// never made to look recent.
	for _, later := range []time.Duration{10 * time.Minute, 3 * time.Hour, 25 * time.Hour, 49 * time.Hour} {
		runTick(t, w, t0.Add(later))
		rec, _ = state.LoadRouteAccount(w.dir)
		if o, _ := rec.For("claude-code"); !o.ObservedAt.Equal(started) {
			t.Fatalf("after %s the observation claims %s", later, o.ObservedAt)
		}
	}
	// A thread's own note, taken later, is kept: the supervisor's older
	// environment does not overwrite it.
	other := t.TempDir()
	if _, err := state.NoteRouteAccount(w.dir, "claude-code", other, state.RouteAccountFromThread, t0.Add(50*time.Hour), t0.Add(50*time.Hour)); err != nil {
		t.Fatal(err)
	}
	runTick(t, w, t0.Add(51*time.Hour))
	rec, _ = state.LoadRouteAccount(w.dir)
	if o, _ := rec.For("claude-code"); o.Source != state.RouteAccountFromThread || o.DirectoryDigest != state.RouteDirectoryDigest(rec.Key, "claude-code", other) {
		t.Fatalf("%+v", o)
	}
}

// A supervisor started from a Claude thread says nothing about how BB runs
// Codex threads: for a Codex route nothing is recorded, not even "the
// default login" because CODEX_HOME is unset there.
func TestCheckInfersNothingForAnotherProvider(t *testing.T) {
	w := newWorld(t, true, false)
	t.Setenv("BB_THREAD_ID", "thr_example0001")
	t.Setenv("CLAUDECODE", "1")
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	t.Setenv("CODEX_HOME", "")
	tk := &tick{now: t0, loop: w.cfg.Loop}
	agent := w.cfg.Loop.Agent
	agent.Provider = "codex"
	tk.noteRouteAccount(agent)
	t.Setenv("CODEX_HOME", t.TempDir())
	tk.noteRouteAccount(agent)
	if rec, err := state.LoadRouteAccount(w.dir); rec != nil || err != nil {
		t.Fatalf("recorded for a Codex route from a Claude thread: %+v %v", rec, err)
	}
}
