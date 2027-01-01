package main

import (
	"bytes"
	"encoding/json"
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
	l := config.Loop{Agent: config.Agent{Adapter: "bb", Provider: "claude-code", BB: &config.BB{Thread: "thr_example", Model: "example-large"}}, Errors: config.ErrorRules{FailoverOn: []string{"rate_limit"}, Backoff: config.Duration{Duration: 10 * time.Minute}}}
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
		"d": {Phase: state.LaneMoveUnknown, From: "example-large", To: "example-small", On: "example-small", Was: "example-large", Stays: decide.LaneStayNotSeen},
		"e": {Phase: state.LaneMoveFailed, On: "example-small", Was: "example-large", From: "example-small", To: "example-tiny"},
		"f": {Phase: state.LaneMoveNotSetBack, On: "example-small", Was: "example-large", From: "example-small", To: "example-tiny", Left: "example-chosen"},
		"g": {Phase: state.LaneMoveChanging, From: "example-large", To: "example-small", Left: "example-small"},
		"h": {Phase: state.LaneMoveUndoing, From: "example-large", To: "example-small"},
		"i": {Phase: state.LaneMoveChanging, From: "example-large", To: "example-tiny", Left: "example-tiny", Stays: decide.LaneStayUnread},
	}}
	for name, c := range map[string]struct {
		rec  *state.LaneMoves
		err  error
		want []string
	}{
		"a record": {rec, nil, []string{"moves down this loop's list to example-small", "same provider and login", "lanes do not yet move to another provider", "as last recorded, not read from BB now", "moved: 2 put on example-small, from example-large\n", "goes back to the model and effort it had, unless the step says lanes_return: stay",
			"left alone: 2 (BB has its own retry queued on it, and that comes soon or could not be cancelled)", "left alone: 1 (it was not seen working since this was turned on)", "left on example-small: 1, not told to continue; the next check that may act finishes the move or sets the lane back",
			"look at it in BB: 1 left on example-chosen; something else changed on it", "left on a model that could not be read: 1, not told to continue", "look at it in BB: 1 left on example-small; it is not known whether it was told to continue", "left on example-tiny: 1, not told to continue; the last check could not read it, so it is tried again no sooner than 10m0s later and other lanes go first", "2 of at most 20 moves used"}},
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
	for _, why := range []decide.LaneStay{decide.LaneStayBeforeReset, decide.LaneStayStillLimited, decide.LaneStayNoCheck, decide.LaneStayPersonChose, decide.LaneStayReturnOff, decide.LaneStayNotTaken, decide.LaneStayNotIdle, decide.LaneStayNotListed, decide.LaneStayDayCap, decide.LaneStayNotSetBack} {
		if laneNotBackWords[why] == "" {
			t.Errorf("%s has no words for a lane that is not put back", why)
		}
	}
	for _, why := range []decide.LaneStay{decide.LaneStayUnread, decide.LaneStayNotAtLimit, decide.LaneStayOwnRetry, decide.LaneStayQueued, decide.LaneStayPerson, decide.LaneStayRetrying,
		decide.LaneStayResetPassed, decide.LaneStayResetSoon, decide.LaneStayAccountLimit, decide.LaneStayBusy, decide.LaneStayOtherProvider, decide.LaneStayModelUnread, decide.LaneStayModelChanged,
		decide.LaneStayNotListed, decide.LaneStayLastStep, decide.LaneStayStepsNotReady, decide.LaneStayTried, decide.LaneStayDayCap, decide.LaneStaySendAllowance, decide.LaneStayOtherLoop,
		decide.LaneStayReplaced, decide.LaneStayNotSeen, decide.LaneStayUnknown, decide.LaneStayNotSetBack, decide.LaneStayTurnUnread, decide.LaneStayProvider, decide.LaneStayMoved, decide.LaneStayEffortUnread,
		decide.LaneStayStillLimited, decide.LaneStayNoCheck, decide.LaneStaySettling, decide.LaneStayNotTold} {
		if laneStayWords[why] == "" {
			t.Errorf("%s has no words", why)
		}
	}
	if len(laneStayWords) != 32 || len(laneNotBackWords) != 10 {
		t.Errorf("%d and %d reasons have words, and 32 and 10 are checked here", len(laneStayWords), len(laneNotBackWords))
	}
}

func TestStatusKeepsLanesForAPersonWhateverElseIsTrue(t *testing.T) {
	now := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	l := config.Loop{Agent: config.Agent{Adapter: "bb", Provider: "claude-code", BB: &config.BB{Thread: "thr_example", Model: "example-large"}}, Errors: config.ErrorRules{FailoverOn: []string{"rate_limit"}, Backoff: config.Duration{Duration: 10 * time.Minute}}}
	small := config.Candidate{ID: "small", Agent: config.Agent{Adapter: "bb", Provider: "claude-code", BB: &config.BB{Thread: "thr_example", SwitchInPlace: true, Model: "example-small", Lanes: config.LanesSame}}}
	shown := func(fb *config.Fallbacks, l config.Loop, rec *state.LaneMoves, err error) (string, *laneMovesStatus) {
		var out bytes.Buffer
		s := describeLaneMoves(l, fb, rec, err, now)
		printLaneMoves(&out, s)
		raw, jerr := json.Marshal(s)
		back := &laneMovesStatus{}
		if jerr != nil || json.Unmarshal(raw, back) != nil {
			t.Fatal(jerr)
		}
		return out.String(), back
	}
	for on, fb := range map[bool]*config.Fallbacks{true: {Candidates: []config.Candidate{small}}, false: {}} {
		for _, stays := range []decide.LaneStay{"", decide.LaneStayNotSeen, decide.LaneStayUnread, decide.LaneStayQueued, decide.LaneStayUnknown, decide.LaneStayNotSetBack} {
			for reason, m := range map[string]state.LaneMove{
				"unknown_outcome": {Phase: state.LaneMoveUnknown, From: "example-large", To: "example-small", On: "example-small", Was: "example-large"},
				"not_set_back":    {Phase: state.LaneMoveNotSetBack, From: "example-large", To: "example-small", Left: "example-small"},
			} {
				m.Stays = stays
				out, s := shown(fb, l, &state.LaneMoves{Lanes: map[string]state.LaneMove{"a": m}}, nil)
				if !strings.Contains(out, "look at it in BB: 1 left on example-small; ") || !strings.Contains(out, "tell it to continue yourself") || !strings.Contains(out, "; shown until a day after the lane works again or is gone\n") {
					t.Errorf("on %v, %s, %q: %s", on, reason, stays, out)
				}
				if s.On != on || len(s.ForPerson) != 1 || s.ForPerson[0].Reason != reason || s.ForPerson[0].Lanes != 1 || s.ForPerson[0].On != "example-small" || !strings.HasSuffix(s.ForPerson[0].Text, "; shown until a day after the lane works again or is gone") {
					t.Errorf("on %v, %s, %q: %+v", on, reason, stays, s)
				}
			}
		}
		waits := &state.LaneMoves{Lanes: map[string]state.LaneMove{"a": {Phase: state.LaneMoveChanging, Shown: state.LaneOptions{Model: "example-small", Effort: "medium"}, Stays: decide.LaneStayUnread}}}
		out, s := shown(fb, l, waits, nil)
		if !strings.Contains(out, "left on example-small: 1, not told to continue; the last check could not read it") || !strings.Contains(out, "two more tries, look at it in BB") || strings.Contains(out, "the next check that may act") {
			t.Errorf("on %v: %s", on, out)
		}
		if len(s.LeftOn) != 1 || !s.LeftOn[0].Unread || !s.LeftOn[0].Finishes {
			t.Errorf("on %v: %+v", on, s)
		}
	}
	out, _ := shown(&config.Fallbacks{}, l, nil, errors.New("example"))
	if !strings.Contains(out, "moving lanes is off, and the record of earlier moves (lane-moves.json) cannot be read") {
		t.Errorf("a damaged record with moves off: %s", out)
	}
	bare := l
	bare.BB = &config.BB{Thread: "thr_example"}
	if out, _ := shown(&config.Fallbacks{}, bare, &state.LaneMoves{Lanes: map[string]state.LaneMove{"a": {Phase: state.LaneMoveChanging}}}, nil); !strings.Contains(out, "no check finishes it") {
		t.Errorf("no model on record: %s", out)
	}
	for name, x := range map[string]struct {
		worked, gone time.Duration
		shown        bool
	}{
		"works since an hour":      {worked: time.Hour, shown: true},
		"works since a day":        {worked: 24 * time.Hour},
		"gone for an hour":         {gone: time.Hour, shown: true},
		"gone for a day":           {gone: 24 * time.Hour},
		"never seen working since": {shown: true},
	} {
		m := state.LaneMove{Phase: state.LaneMoveUnknown, From: "example-large", To: "example-small", On: "example-small", Was: "example-large", Stays: decide.LaneStayUnknown}
		if x.worked > 0 {
			m.WorkedAt = now.Add(-x.worked)
		}
		if x.gone > 0 {
			m.GoneAt = now.Add(-x.gone)
		}
		rec := &state.LaneMoves{Lanes: map[string]state.LaneMove{"a": m}}
		out, s := shown(&config.Fallbacks{Candidates: []config.Candidate{small}}, l, rec, nil)
		if strings.Contains(out, "look at it in BB: 1") != x.shown || (len(s.ForPerson) == 1) != x.shown || (len(s.LeftAlone) == 1) == x.shown {
			t.Errorf("%s: %s", name, out)
		}
		if (describeLaneMoves(l, &config.Fallbacks{}, rec, nil, now) != nil) != x.shown {
			t.Errorf("%s: with moves off", name)
		}
	}
	settled := &state.LaneMoves{Lanes: map[string]state.LaneMove{"a": {Phase: state.LaneMoveMoved, On: "example-small", Was: "example-large"}}}
	if describeLaneMoves(l, &config.Fallbacks{}, settled, nil, now) != nil || describeLaneMoves(l, &config.Fallbacks{}, nil, nil, now) != nil {
		t.Error("a finished move is shown with moves off")
	}
}

func TestStatusSaysUntilWhenLanesWaitForTheWholeLogin(t *testing.T) {
	now := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	l := config.Loop{Agent: config.Agent{Adapter: "bb", Provider: "claude-code", BB: &config.BB{Thread: "thr_example", Model: "example-large"}}, Errors: config.ErrorRules{FailoverOn: []string{"rate_limit"}},
		SwitchBack: config.SwitchBack{RetryEvery: config.Duration{Duration: 30 * time.Minute}}}
	fb := &config.Fallbacks{Candidates: []config.Candidate{{ID: "small", Agent: config.Agent{Adapter: "bb", Provider: "claude-code", BB: &config.BB{Thread: "thr_example", SwitchInPlace: true, Model: "example-small", Lanes: config.LanesSame}}}}}
	limit := state.LoginLimit{Provider: "claude-code", Window: decide.LimitWindow{Key: "five_hour"}, SeenAt: now.Add(-10 * time.Minute)}
	known, other := limit, limit
	known.ResetsAt, other.Provider = now.Add(2*time.Hour), "example-other"
	for name, c := range map[string]struct {
		limit state.LoginLimit
		at    time.Time
		want  string
	}{
		"a reset":          {known, now, "lanes wait until 2030-01-01T14:00:00Z (its reset), because the whole claude-code login is at its 5-hour limit, as a lane's log showed at 2030-01-01T11:50:00Z; sooner if a newer turn on it finishes"},
		"no reset":         {limit, now, "lanes wait until 2030-01-01T12:20:00Z (no reset was reported, so lanes are tried again then)"},
		"past its reset":   {known, now.Add(2 * time.Hour), ""},
		"another provider": {other, now, ""},
	} {
		rec := &state.LaneMoves{Logins: []state.LoginLimit{c.limit}}
		var out bytes.Buffer
		s := describeLaneMoves(l, fb, rec, nil, c.at)
		printLaneMoves(&out, s)
		if (len(s.LoginLimits) == 1) != (c.want != "") || !strings.Contains(out.String(), c.want) || strings.Contains(out.String(), "lanes wait until") != (c.want != "") {
			t.Errorf("%s: %+v\n%s", name, s.LoginLimits, out.String())
		}
		if describeLaneMoves(l, &config.Fallbacks{}, rec, nil, c.at) != nil {
			t.Errorf("%s: shown with moves off", name)
		}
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

func TestStatusSaysWhichLanesWentBackAndWhyOthersDidNot(t *testing.T) {
	now := time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC)
	l := config.Loop{Agent: config.Agent{Adapter: "bb", Provider: "claude-code", BB: &config.BB{Thread: "thr_example", Model: "example-large"}}, Errors: config.ErrorRules{FailoverOn: []string{"rate_limit"}}}
	fb := &config.Fallbacks{Candidates: []config.Candidate{{ID: "small", Agent: config.Agent{Adapter: "bb", Provider: "claude-code", BB: &config.BB{Thread: "thr_example", SwitchInPlace: true, Model: "example-small", Lanes: config.LanesSame}}}}}
	back := func(ago time.Duration) state.LaneMove {
		return state.LaneMove{Phase: state.LaneMoveReturned, Return: state.LaneReturn{At: now.Add(-ago), From: "example-small", To: "example-large"}}
	}
	moved := func(why decide.LaneStay) state.LaneMove {
		return state.LaneMove{Phase: state.LaneMoveMoved, On: "example-small", Was: "example-large", Return: state.LaneReturn{Stays: why}}
	}
	going := func(why decide.LaneStay, updating bool) state.LaneMove {
		m := moved(why)
		m.Shown, m.Return.Open, m.Return.Updating = state.LaneOptions{Model: "example-large", Effort: "high"}, true, updating
		return m
	}
	rec := &state.LaneMoves{Lanes: map[string]state.LaneMove{"a": back(time.Hour), "b": back(23 * time.Hour), "c": back(24 * time.Hour), "d": moved(decide.LaneStayBeforeReset), "e": moved(decide.LaneStayQueued),
		"f": {Phase: state.LaneMoveTheirs, Return: state.LaneReturn{Stays: decide.LaneStayPersonChose}}, "g": going("", false), "h": going(decide.LaneStayUnread, true),
		"i": {Phase: state.LaneMoveFailed, Released: true, Stays: decide.LaneStayTried},
		"j": {Phase: state.LaneMoveContinued, From: "example-tiny", To: "example-tiny", At: now.Add(-time.Hour)}, "k": {Phase: state.LaneMoveContinued, From: "example-tiny", To: "example-tiny", At: now.Add(-24 * time.Hour)}}}
	for on, want := range map[bool][]string{
		true: {"moved: 4 put on example-small, from example-large\n", "put back in the last 24 hours: 2 on example-large, from example-small\n", "not put back: 1 (the limit that moved it has not reset)", "not put back: 1 (a message is queued on it)",
			"not put back: 1 (its model, effort or permission was changed by something else, so it is never put back)", "not finished: 1 left on example-large; the next check that may act finishes it; nothing is sent",
			"not finished: 1 left on a model that could not be read; the last check could not read the lane", "BB's own retry was cancelled for it: 1; it does not go on by itself", "told to continue in the last 24 hours, after a limit passed: 1 on example-tiny\n"},
		false: {"moving lanes is off", "not finished: 1 left on example-large"},
	} {
		list := fb
		if !on {
			list = &config.Fallbacks{}
		}
		var out bytes.Buffer
		printLaneMoves(&out, describeLaneMoves(l, list, rec, nil, now))
		for _, w := range want {
			if !strings.Contains(out.String(), w) {
				t.Errorf("on %v lacks %q:\n%s", on, w, out.String())
			}
		}
		if !on && strings.Contains(out.String(), "put back") {
			t.Errorf("off: %s", out.String())
		}
	}
}
