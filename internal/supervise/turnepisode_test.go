package supervise

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

func failedTurn(turn string, output bool) decide.Observation {
	return decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown, ErrorTurn: turn, ErrorTurnOutput: output}
}

// A session that worked between two checks and failed again starts a new
// error episode: a turn the previous errored check did not see, that produced
// agent output before it failed. The re-prompt count starts over, the backoff
// after the latest re-prompt is kept, and only one such restart is made until
// the episode ends on recovery evidence, so a session that keeps answering a
// little and failing still reaches its hold. max_reprompts is 2, backoff 10m.
func TestWorkedTurnBetweenChecksStartsANewEpisodeOnce(t *testing.T) {
	w := newWorld(t, true, false)
	p := w.primary(failedTurn("thr_example/bb-turn-1", false))
	for i, c := range []struct {
		minute     int
		obs        decide.Observation
		action     string
		reprompts  int
		newEpisode string
	}{
		{0, failedTurn("thr_example/bb-turn-1", false), "reprompt", 1, ""},
		{5, failedTurn("thr_example/bb-turn-4", true), "none", 0, NewEpisodeTurnWorked}, // worked, failed again; backoff kept
		{8, failedTurn("thr_example/bb-turn-4", true), "none", 0, ""},                   // the same turn again: nothing new
		{10, failedTurn("thr_example/bb-turn-4", true), "reprompt", 1, ""},
		{15, decide.Observation{State: decide.Active}, "none", 1, ""},      // our re-prompt made it active: not recovery
		{20, failedTurn("thr_example/bb-turn-9", true), "reprompt", 2, ""}, // a second worked turn: no second restart
		{30, failedTurn("thr_example/bb-turn-12", true), "await_user", 2, ""},
	} {
		p.obs = c.obs
		r := runTick(t, w, t0.Add(time.Duration(c.minute)*time.Minute))
		st, _ := state.Load(w.dir)
		if r.Action != c.action || st.Reprompts != c.reprompts || r.NewEpisode != c.newEpisode {
			t.Fatalf("check %d (+%dm): %s (%s) reprompts=%d newEpisode=%q", i, c.minute, r.Action, r.Reason, st.Reprompts, r.NewEpisode)
		}
	}
	rec, err := state.LoadTurnEpisode(w.dir)
	if ctl, _ := control.Load(w.dir); err != nil || !ctl.AwaitingUser || len(p.sent) != 3 || rec.Episodes != 1 || !rec.Restarted {
		t.Fatalf("hold=%+v sends=%d record=%+v %v", ctl, len(p.sent), rec, err)
	}
}

// Ambiguous evidence keeps the current episode. Each case re-prompts once at
// an errored check and then, five minutes later inside the backoff, sees the
// session in error again; only a named new turn with agent output, after a
// named turn on the previous errored check, starts the count over. A merely
// active check in between keeps both the count and the earlier turn.
func TestOnlyANamedNewTurnWithOutputStartsANewEpisode(t *testing.T) {
	refused := failedTurn("thr_example/bb-turn-4", true)
	refused.ErrorClass = decide.ErrRefused
	for _, tc := range []struct {
		name      string
		first     decide.Observation
		between   *decide.Observation
		second    decide.Observation
		restarted bool
	}{
		{"new turn with output", failedTurn("thr_example/bb-turn-1", false), nil, failedTurn("thr_example/bb-turn-4", true), true},
		{"new turn with output after an active check", failedTurn("thr_example/bb-turn-1", false), &decide.Observation{State: decide.Active}, failedTurn("thr_example/bb-turn-4", true), true},
		{"same turn with output", failedTurn("thr_example/bb-turn-1", true), nil, failedTurn("thr_example/bb-turn-1", true), false},
		{"new turn, output not known", failedTurn("thr_example/bb-turn-1", false), nil, failedTurn("thr_example/bb-turn-4", false), false},
		{"new turn, previous turn unnamed", failedTurn("", false), nil, failedTurn("thr_example/bb-turn-4", true), false},
		{"turn unnamed now", failedTurn("thr_example/bb-turn-1", false), nil, failedTurn("", true), false},
		{"declined turn", failedTurn("thr_example/bb-turn-1", false), nil, refused, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t, true, false)
			p := w.primary(tc.first)
			if r := runTick(t, w, t0); r.Action != "reprompt" {
				t.Fatalf("%+v", r)
			}
			if tc.between != nil {
				p.obs = *tc.between
				runTick(t, w, t0.Add(2*time.Minute))
			}
			p.obs = tc.second
			r := runTick(t, w, t0.Add(5*time.Minute))
			st, _ := state.Load(w.dir)
			rec, _ := state.LoadTurnEpisode(w.dir)
			restarted := r.NewEpisode == NewEpisodeTurnWorked && st.Reprompts == 0 && rec.Episodes == 1
			if restarted != tc.restarted || (!tc.restarted && (r.NewEpisode != "" || rec.Episodes != 0)) {
				t.Fatalf("restarted=%v want %v: %s (%s) reprompts=%d newEpisode=%q", restarted, tc.restarted, r.Action, r.Reason, st.Reprompts, r.NewEpisode)
			}
			if len(p.sent) != 1 && tc.second.ErrorClass != decide.ErrRefused {
				t.Fatalf("sent %d inside the backoff", len(p.sent))
			}
			if !st.LastRepromptAt.Equal(t0) {
				t.Fatalf("backoff not kept: last re-prompt %v", st.LastRepromptAt)
			}
		})
	}
}

// Recovery evidence ends the episode and with it the one-restart limit, so a
// later episode can start over once on its own worked turn.
func TestRecoveryAllowsTheNextEpisodeItsOwnRestart(t *testing.T) {
	w := newWorld(t, true, false)
	p := w.primary(failedTurn("thr_example/bb-turn-1", false))
	steps := []struct {
		minute int
		obs    decide.Observation
	}{
		{0, failedTurn("thr_example/bb-turn-1", false)},
		{5, failedTurn("thr_example/bb-turn-4", true)}, // restart
		{10, decide.Observation{State: decide.Idle}},   // a clean turn end: the episode ends
		{20, failedTurn("thr_example/bb-turn-9", false)},
		{40, failedTurn("thr_example/bb-turn-12", true)}, // restart in the new episode, then a re-prompt past the backoff
	}
	for _, s := range steps {
		p.obs = s.obs
		runTick(t, w, t0.Add(time.Duration(s.minute)*time.Minute))
	}
	st, _ := state.Load(w.dir)
	if rec, _ := state.LoadTurnEpisode(w.dir); rec.Episodes != 2 || st.Reprompts != 1 || !st.LastRepromptAt.Equal(t0.Add(40*time.Minute)) {
		t.Fatalf("%+v %+v", rec, st)
	}
}

// The record lives outside state.json, which keeps the format an earlier
// build reads. Going back to such a build and forward again is safe: the
// earlier build leaves the record alone and never restarts an episode, and
// on return an unreadable record, or one from another version, gives no
// earlier turn, which keeps the episode; a restart whose mark cannot be
// saved is not made, so the one-restart bound cannot be lost.
func TestTurnEpisodeRecordFailsClosed(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prepare func(t *testing.T, dir string)
	}{
		{"unreadable record", func(t *testing.T, dir string) {
			if err := os.WriteFile(filepath.Join(dir, state.TurnEpisodeFileName), []byte("{not json"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"another version", func(t *testing.T, dir string) {
			if err := os.WriteFile(filepath.Join(dir, state.TurnEpisodeFileName), []byte(`{"version":2,"errorTurnSeen":"0123456789abcdef"}`), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"a directory in the record's place", func(t *testing.T, dir string) {
			p := filepath.Join(dir, state.TurnEpisodeFileName)
			os.Remove(p)
			if err := os.Mkdir(p, 0o700); err != nil { // neither read nor replaced
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t, true, false)
			p := w.primary(failedTurn("thr_example/bb-turn-1", false))
			runTick(t, w, t0) // re-prompt; the record names turn 1
			tc.prepare(t, w.dir)
			p.obs = failedTurn("thr_example/bb-turn-4", true)
			r := runTick(t, w, t0.Add(5*time.Minute))
			if st, _ := state.Load(w.dir); r.NewEpisode != "" || st.Reprompts != 1 || r.Action != "none" {
				t.Fatalf("%s (%s) reprompts=%d newEpisode=%q", r.Action, r.Reason, st.Reprompts, r.NewEpisode)
			}
		})
	}
}

// A restart whose mark cannot be saved is not made: otherwise a record that
// keeps failing to save would lose the one-restart bound at every check.
func TestNoRestartWithoutASavedMark(t *testing.T) {
	w := newWorld(t, true, false)
	p := w.primary(failedTurn("thr_example/bb-turn-1", false))
	runTick(t, w, t0) // re-prompt; the record names turn 1
	saveTurnEpisode = func(string, state.TurnEpisode) error { return errors.New("fictional write failure") }
	t.Cleanup(func() { saveTurnEpisode = state.SaveTurnEpisode })
	p.obs = failedTurn("thr_example/bb-turn-4", true)
	r := runTick(t, w, t0.Add(5*time.Minute))
	if st, _ := state.Load(w.dir); r.NewEpisode != "" || st.Reprompts != 1 {
		t.Fatalf("%s (%s) reprompts=%d newEpisode=%q", r.Action, r.Reason, st.Reprompts, r.NewEpisode)
	}
}

// An unreadable record must not refund the one-restart bound: it is replaced
// by one that counts the episode as already started over. Recovery ends the
// episode and replaces it too, so the next episode gets its own restart.
func TestUnreadableRecordKeepsTheOneRestartBound(t *testing.T) {
	corrupt := func(t *testing.T, dir string) {
		if err := os.WriteFile(filepath.Join(dir, state.TurnEpisodeFileName), []byte(`{"version":2}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name      string
		recover   bool
		restarted bool
	}{
		{"same episode: no second restart", false, false},
		{"after recovery: the next episode restarts", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t, true, false)
			p := w.primary(failedTurn("thr_example/bb-turn-1", false))
			runTick(t, w, t0)                                 // re-prompt
			p.obs = failedTurn("thr_example/bb-turn-4", true) // worked: the one restart
			if r := runTick(t, w, t0.Add(5*time.Minute)); r.NewEpisode != NewEpisodeTurnWorked {
				t.Fatalf("no first restart: %+v", r)
			}
			runTick(t, w, t0.Add(10*time.Minute)) // re-prompt again
			corrupt(t, w.dir)
			at := 20 * time.Minute
			if tc.recover {
				p.obs = decide.Observation{State: decide.Idle}
				runTick(t, w, t0.Add(at))
				at += 10 * time.Minute
				p.obs = failedTurn("thr_example/bb-turn-9", false)
				runTick(t, w, t0.Add(at)) // a new episode's first re-prompt
			} else {
				p.obs = failedTurn("thr_example/bb-turn-9", false)
				runTick(t, w, t0.Add(at)) // names turn 9 in the replacement record
			}
			p.obs = failedTurn("thr_example/bb-turn-12", true)
			r := runTick(t, w, t0.Add(at+5*time.Minute))
			if got := r.NewEpisode == NewEpisodeTurnWorked; got != tc.restarted {
				t.Fatalf("restarted=%v want %v: %s (%s)", got, tc.restarted, r.Action, r.Reason)
			}
		})
	}
}
