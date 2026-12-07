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
		{5, failedTurn("thr_example/bb-turn-4", true), "none", 0, NewEpisodeTurnWorked},
		{8, failedTurn("thr_example/bb-turn-4", true), "none", 0, ""},
		{10, failedTurn("thr_example/bb-turn-4", true), "reprompt", 1, ""},
		{15, decide.Observation{State: decide.Active}, "none", 1, ""},
		{20, failedTurn("thr_example/bb-turn-9", true), "reprompt", 2, ""},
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

func TestRecoveryAllowsTheNextEpisodeItsOwnRestart(t *testing.T) {
	w := newWorld(t, true, false)
	p := w.primary(failedTurn("thr_example/bb-turn-1", false))
	steps := []struct {
		minute int
		obs    decide.Observation
	}{
		{0, failedTurn("thr_example/bb-turn-1", false)},
		{5, failedTurn("thr_example/bb-turn-4", true)},
		{10, decide.Observation{State: decide.Idle}},
		{20, failedTurn("thr_example/bb-turn-9", false)},
		{40, failedTurn("thr_example/bb-turn-12", true)},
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
			if err := os.Mkdir(p, 0o700); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t, true, false)
			p := w.primary(failedTurn("thr_example/bb-turn-1", false))
			runTick(t, w, t0)
			tc.prepare(t, w.dir)
			p.obs = failedTurn("thr_example/bb-turn-4", true)
			r := runTick(t, w, t0.Add(5*time.Minute))
			if st, _ := state.Load(w.dir); r.NewEpisode != "" || st.Reprompts != 1 || r.Action != "none" {
				t.Fatalf("%s (%s) reprompts=%d newEpisode=%q", r.Action, r.Reason, st.Reprompts, r.NewEpisode)
			}
		})
	}
}

func TestNoRestartWithoutASavedMark(t *testing.T) {
	w := newWorld(t, true, false)
	p := w.primary(failedTurn("thr_example/bb-turn-1", false))
	runTick(t, w, t0)
	saveTurnEpisode = func(string, state.TurnEpisode) error { return errors.New("fictional write failure") }
	t.Cleanup(func() { saveTurnEpisode = state.SaveTurnEpisode })
	p.obs = failedTurn("thr_example/bb-turn-4", true)
	r := runTick(t, w, t0.Add(5*time.Minute))
	if st, _ := state.Load(w.dir); r.NewEpisode != "" || st.Reprompts != 1 {
		t.Fatalf("%s (%s) reprompts=%d newEpisode=%q", r.Action, r.Reason, st.Reprompts, r.NewEpisode)
	}
}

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
			runTick(t, w, t0)
			p.obs = failedTurn("thr_example/bb-turn-4", true)
			if r := runTick(t, w, t0.Add(5*time.Minute)); r.NewEpisode != NewEpisodeTurnWorked {
				t.Fatalf("no first restart: %+v", r)
			}
			runTick(t, w, t0.Add(10*time.Minute))
			corrupt(t, w.dir)
			at := 20 * time.Minute
			if tc.recover {
				p.obs = decide.Observation{State: decide.Idle}
				runTick(t, w, t0.Add(at))
				at += 10 * time.Minute
				p.obs = failedTurn("thr_example/bb-turn-9", false)
				runTick(t, w, t0.Add(at))
			} else {
				p.obs = failedTurn("thr_example/bb-turn-9", false)
				runTick(t, w, t0.Add(at))
			}
			p.obs = failedTurn("thr_example/bb-turn-12", true)
			r := runTick(t, w, t0.Add(at+5*time.Minute))
			if got := r.NewEpisode == NewEpisodeTurnWorked; got != tc.restarted {
				t.Fatalf("restarted=%v want %v: %s (%s)", got, tc.restarted, r.Action, r.Reason)
			}
		})
	}
}
