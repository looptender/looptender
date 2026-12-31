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
		"f": {Phase: state.LaneMoveNotSetBack, On: "example-small", Was: "example-large", From: "example-small", To: "example-tiny", Left: "example-chosen"},
		"g": {Phase: state.LaneMoveChanging, From: "example-large", To: "example-small", Left: "example-small"},
		"h": {Phase: state.LaneMoveUndoing, From: "example-large", To: "example-small"},
	}}
	for name, c := range map[string]struct {
		rec  *state.LaneMoves
		err  error
		want []string
	}{
		"a record": {rec, nil, []string{"moves down this loop's list to example-small", "same provider and login", "lanes do not yet move to another provider", "as last recorded, not read from BB now", "moved: 2 put on example-small, from example-large, staying there after the reset",
			"left alone: 2 (BB has its own retry queued on it)", "left alone: 1 (its model was changed, and it is not known whether", "left on example-small: 1, not told to continue; the next check that may act finishes the move or sets the lane back",
			"left on example-chosen: 1, not told to continue; look at it in BB", "left on a model that could not be read: 1, not told to continue", "2 of at most 20 moves used"}},
		"nothing yet":      {nil, nil, []string{"no lane has been looked at yet"}},
		"a damaged record": {nil, errors.New("example"), []string{"no lane is moved: the record (lane-moves.json) cannot be read, contradicts itself or is not this build's; it is kept"}},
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
		decide.LaneStayReplaced, decide.LaneStayNotSeen, decide.LaneStayUnknown, decide.LaneStayNotSetBack, decide.LaneStayTurnUnread, decide.LaneStayProvider, decide.LaneStayMoved, decide.LaneStayEffortUnread} {
		if laneStayWords[why] == "" {
			t.Errorf("%s has no words", why)
		}
	}
	if len(laneStayWords) != 28 {
		t.Errorf("%d reasons have words, and 28 are checked here", len(laneStayWords))
	}
}

func TestThePlanSaysThatLanesMoveWithTheStep(t *testing.T) {
	l := config.Loop{Agent: config.Agent{Adapter: "bb", Provider: "claude-code", BB: &config.BB{Thread: "thr_example", Model: "example-large"}}, Errors: config.ErrorRules{FailoverOn: []string{"rate_limit"}}}
	c := config.Candidate{ID: "small", Agent: config.Agent{Adapter: "bb", Provider: "claude-code", BB: &config.BB{Thread: "thr_example", SwitchInPlace: true, Model: "example-small", Lanes: config.LanesSame}}}
	if got := limitsStepLanes(l, c, limitsKindSame, "claude-code", 0, 0); got.What != "stay" || !strings.Contains(got.Text, "changes to this model") {
		t.Fatalf("%+v", got)
	}
	for want, edit := range map[string]func(*config.Loop){
		"moving at a usage limit is off":         func(l *config.Loop) { l.Errors.FailoverOn = nil },
		"runs first is not recorded":             func(l *config.Loop) { l.BB = &config.BB{Thread: "thr_example"} },
		"provider is not recorded or is another": func(l *config.Loop) { l.Provider = "" },
	} {
		off := l
		edit(&off)
		if got := limitsStepLanes(off, c, limitsKindSame, "claude-code", 0, 0); got.What != "stay" || !strings.HasPrefix(got.Text, "Lanes stay where they are.") || !strings.Contains(got.Text, want) {
			t.Errorf("%s: %+v", want, got)
		}
	}
	c.BB.Lanes = ""
	if got := limitsStepLanes(l, c, limitsKindSame, "claude-code", 0, 0); !strings.Contains(got.Text, "each on its own model") {
		t.Fatalf("%+v", got)
	}
}
