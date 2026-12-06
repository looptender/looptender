package supervise

import (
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
	st, _ := state.Load(w.dir)
	if ctl, _ := control.Load(w.dir); !ctl.AwaitingUser || len(p.sent) != 3 || st.TurnEpisodes != 1 || !st.TurnRestarted {
		t.Fatalf("hold=%+v sends=%d state=%+v", ctl, len(p.sent), st)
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
			restarted := r.NewEpisode == NewEpisodeTurnWorked && st.Reprompts == 0 && st.TurnEpisodes == 1
			if restarted != tc.restarted || (!tc.restarted && (r.NewEpisode != "" || st.TurnEpisodes != 0)) {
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
	if st, _ := state.Load(w.dir); st.TurnEpisodes != 2 || st.Reprompts != 1 || !st.LastRepromptAt.Equal(t0.Add(40*time.Minute)) {
		t.Fatalf("%+v", st)
	}
}
