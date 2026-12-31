package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

func TestStatusSaysWhatHappensToLanesAtALimit(t *testing.T) {
	now := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	l := config.Loop{Agent: config.Agent{Adapter: "bb", Provider: "claude-code", BB: &config.BB{Thread: "thr_example", Model: "example-large"}}, Errors: config.ErrorRules{FailoverOn: []string{"rate_limit"}}}
	step := func(lanes string) *config.Fallbacks {
		return &config.Fallbacks{Candidates: []config.Candidate{{ID: "small", Agent: config.Agent{Adapter: "bb", Provider: "claude-code",
			BB: &config.BB{Thread: "thr_example", SwitchInPlace: true, Model: "example-small", Lanes: lanes}}}}}
	}
	if describeLaneMoves(l, step(""), nil, nil, now) != nil || describeLaneMoves(l, nil, nil, nil, now) != nil {
		t.Fatal("said without being turned on")
	}
	rec := &state.LaneMoves{DayStart: now.Add(-time.Hour), DayMoves: 2, Lanes: map[string]state.LaneMove{
		"a": {Phase: state.LaneMoveMoved, Step: "small", From: "example-large", To: "example-small", On: "example-small", Was: "example-large", At: now},
		"b": {Stays: decide.LaneStayOwnRetry},
		"c": {Stays: decide.LaneStayOwnRetry},
		"d": {Phase: state.LaneMoveUnknown},
		"e": {Phase: state.LaneMoveFailed, On: "example-small", Was: "example-large", From: "example-small", To: "example-tiny"},
		"f": {Phase: state.LaneMoveNotSetBack, On: "example-small", Was: "example-large", From: "example-small", To: "example-tiny"},
	}}
	for name, c := range map[string]struct {
		rec  *state.LaneMoves
		err  error
		want []string
	}{
		"a record": {rec, nil, []string{"moves down this loop's list to example-small", "same provider and login", "lanes do not yet move to another provider", "moved: 2 now on example-small, from example-large, staying there after the reset",
			"left alone: 2 (BB has its own retry queued on it)", "left alone: 1 (its model was changed, and it is not known whether", "2 of at most 20 moves used"}},
		"nothing yet":      {nil, nil, []string{"no lane has been looked at yet"}},
		"a damaged record": {nil, errors.New("example"), []string{"no lane is moved: the record (lane-moves.json) cannot be read"}},
	} {
		var out bytes.Buffer
		printLaneMoves(&out, describeLaneMoves(l, step(config.LanesSame), c.rec, c.err, now))
		for _, want := range c.want {
			if !strings.Contains(out.String(), want) {
				t.Errorf("%s: lacks %q:\n%s", name, want, out.String())
			}
		}
	}
	for _, why := range []decide.LaneStay{decide.LaneStayUnread, decide.LaneStayNotAtLimit, decide.LaneStayOwnRetry, decide.LaneStayQueued, decide.LaneStayPerson, decide.LaneStayRetrying,
		decide.LaneStayResetPassed, decide.LaneStayResetSoon, decide.LaneStayAccountLimit, decide.LaneStayBusy, decide.LaneStayOtherProvider, decide.LaneStayModelUnread, decide.LaneStayModelChanged,
		decide.LaneStayNotListed, decide.LaneStayLastStep, decide.LaneStayStepsNotReady, decide.LaneStayTried, decide.LaneStayDayCap, decide.LaneStaySendAllowance, decide.LaneStayOtherLoop,
		decide.LaneStayReplaced, decide.LaneStayNotSeen, decide.LaneStayUnknown, decide.LaneStayNotSetBack} {
		if laneStayWords[why] == "" {
			t.Errorf("%s has no words", why)
		}
	}
}

func TestThePlanSaysThatLanesMoveWithTheStep(t *testing.T) {
	c := config.Candidate{ID: "small", Agent: config.Agent{Adapter: "bb", Provider: "claude-code", BB: &config.BB{Thread: "thr_example", SwitchInPlace: true, Model: "example-small", Lanes: config.LanesSame}}}
	if got := limitsStepLanes(c, limitsKindSame, "claude-code", 0, 0); got.What != "stay" || !strings.Contains(got.Text, "changes to this model") {
		t.Fatalf("%+v", got)
	}
	c.BB.Lanes = ""
	if got := limitsStepLanes(c, limitsKindSame, "claude-code", 0, 0); !strings.Contains(got.Text, "each on its own model") {
		t.Fatalf("%+v", got)
	}
}
