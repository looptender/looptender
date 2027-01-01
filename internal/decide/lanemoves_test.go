package decide

import (
	"testing"
	"time"
)

func TestALaneStaysUnlessItStoppedAtALimitAnotherModelHelpsWith(t *testing.T) {
	now := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	for name, c := range map[string]struct {
		edit func(*ParkedLane)
		want LaneStay
	}{
		"a limit of one model":       {func(*ParkedLane) {}, ""},
		"a limit with no reset time": {func(p *ParkedLane) { p.Facts.ResetsAt, p.Blocked = time.Time{}, nil }, ""},
		"not verified":               {func(p *ParkedLane) { p.Facts.Verified = false }, LaneStayUnread},
		"working":                    {func(p *ParkedLane) { p.Facts.Errored = false }, LaneStayNotAtLimit},
		"BB's own retry is queued":   {func(p *ParkedLane) { p.Facts.Queued, p.Options.Queued, p.OnlyOwnRetry = 1, 1, true }, ""},
		"its own retry, and the reset is near": {func(p *ParkedLane) {
			p.Facts.Queued, p.Options.Queued, p.OnlyOwnRetry, p.Facts.ResetsAt = 1, 1, true, now.Add(20*time.Minute)
		}, LaneStayOwnRetry},
		"its own retry soon, and no reset": {func(p *ParkedLane) {
			p.Facts.Queued, p.Options.Queued, p.OnlyOwnRetry, p.Facts.ResetsAt, p.Retry.SendAt = 1, 1, true, time.Time{}, now.Add(20*time.Minute)
		}, LaneStayOwnRetry},
		"its own retry later, and no reset": {func(p *ParkedLane) {
			p.Facts.Queued, p.Options.Queued, p.OnlyOwnRetry, p.Facts.ResetsAt, p.Retry.SendAt = 1, 1, true, time.Time{}, now.Add(2*time.Hour)
		}, ""},
		"its own retry and a refusal": {func(p *ParkedLane) {
			p.Facts.Queued, p.Options.Queued, p.OnlyOwnRetry, p.Facts.Class = 1, 1, true, ErrRefused
		}, LaneStayOwnRetry},
		"its own retry and one more row":    {func(p *ParkedLane) { p.Facts.Queued, p.OnlyOwnRetry = 2, true }, LaneStayOwnRetry},
		"idle once the retry was cancelled": {func(p *ParkedLane) { p.Released, p.Facts.Errored, p.Options.State = true, false, Idle }, ""},
		"idle":                              {func(p *ParkedLane) { p.Facts.Errored, p.Options.State = false, Idle }, LaneStayNotAtLimit},
		"a message is queued":               {func(p *ParkedLane) { p.Facts.Queued = 1 }, LaneStayQueued},
		"a message queued since":            {func(p *ParkedLane) { p.Options.Queued = 1 }, LaneStayBusy},
		"it asks a person":                  {func(p *ParkedLane) { p.Facts.WaitingOnPerson = true }, LaneStayPerson},
		"whether it asks is not known":      {func(p *ParkedLane) { p.Facts.InputKnown = false }, LaneStayUnread},
		"its log could not be read":         {func(p *ParkedLane) { p.Facts.ClassKnown = false }, LaneStayUnread},
		"its counts are not shown":          {func(p *ParkedLane) { p.Counted = false }, LaneStayUnread},
		"its options are not shown":         {func(p *ParkedLane) { p.Options.OptionsKnown = false }, LaneStayUnread},
		"the failed turn is not known":      {func(p *ParkedLane) { p.Failure.Turn = FailedTurn{} }, LaneStayTurnUnread},
		"a refusal":                         {func(p *ParkedLane) { p.Failure.Class = ErrRefused }, LaneStayNotAtLimit},
		"a restriction":                     {func(p *ParkedLane) { p.Failure.Class = ErrRestricted }, LaneStayNotAtLimit},
		"an unknown error":                  {func(p *ParkedLane) { p.Failure.Class = ErrUnknown }, LaneStayNotAtLimit},
		"a network error":                   {func(p *ParkedLane) { p.Failure.Class = ErrNetwork }, LaneStayNotAtLimit},
		"the provider still retries":        {func(p *ParkedLane) { p.Facts.Retrying = true }, LaneStayRetrying},
		"a background agent runs":           {func(p *ParkedLane) { p.Options.Background = 1 }, LaneStayBusy},
		"another provider":                  {func(p *ParkedLane) { p.Options.Provider = "example-other" }, LaneStayOtherProvider},
		"no provider":                       {func(p *ParkedLane) { p.Options.Provider = "" }, LaneStayProvider},
		"the reset has passed":              {func(p *ParkedLane) { p.Facts.ResetsAt = now }, LaneStayResetPassed},
		"the reset is near":                 {func(p *ParkedLane) { p.Facts.ResetsAt = now.Add(20 * time.Minute) }, LaneStayResetSoon},
		"a limit of the whole login": {func(p *ParkedLane) {
			p.Blocked = append(p.Blocked, BlockedLimit{Window: LimitWindow{Key: "five_hour"}, ResetsAt: now.Add(time.Hour)})
		}, LaneStayAccountLimit},
		"a limit of the whole login that has reset": {func(p *ParkedLane) {
			p.Blocked = append(p.Blocked, BlockedLimit{Window: LimitWindow{Key: "five_hour"}, ResetsAt: now})
		}, ""},
		"another model now":           {func(p *ParkedLane) { p.Options.Model = "example-small" }, LaneStayModelChanged},
		"another variant now":         {func(p *ParkedLane) { p.Options.Model = "example-large[1m]" }, LaneStayModelChanged},
		"another effort now":          {func(p *ParkedLane) { p.Options.Reasoning = "high" }, LaneStayModelChanged},
		"no effort now":               {func(p *ParkedLane) { p.Options.Reasoning = "" }, LaneStayEffortUnread},
		"no effort on the turn":       {func(p *ParkedLane) { p.Failure.Effort = "" }, LaneStayEffortUnread},
		"no model on the failed turn": {func(p *ParkedLane) { p.Failure.Model = "" }, LaneStayModelUnread},
	} {
		p := ParkedLane{
			Facts:   LaneFacts{Verified: true, Errored: true, InputKnown: true, ClassKnown: true, Class: ErrRateLimit, ResetsAt: now.Add(48 * time.Hour)},
			Options: ThreadOptions{Read: true, OptionsKnown: true, State: Error, Provider: "example", Model: "example-large", Reasoning: "medium"},
			Counted: true,
			Failure: LaneFailure{Turn: FailedTurn{Request: "example", Start: 2, Error: 4}, Class: ErrRateLimit, Model: "example-large", Effort: "medium"},
			Blocked: []BlockedLimit{{Window: LimitWindow{Key: "seven_day_opus"}, ResetsAt: now.Add(48 * time.Hour)}},
		}
		c.edit(&p)
		if got := LaneStaysAtLimit(p, "example", now, 30*time.Minute); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
		if c.want != "" && !c.want.Known() {
			t.Errorf("%s: %q is not a known reason", name, c.want)
		}
	}
	if got := LaneParked(ParkedLane{Facts: LaneFacts{Verified: true, Errored: true, InputKnown: true, ClassKnown: true}, Counted: true, Options: ThreadOptions{Read: true, OptionsKnown: true, State: Error, Provider: "example"},
		Failure: LaneFailure{Turn: FailedTurn{Request: "example", Start: 2, Error: 4}, Class: ErrRateLimit}}, ""); got != LaneStayProvider {
		t.Errorf("a loop with no provider: %q", got)
	}
}

func TestOnlyAnotherVerifiedTurnIsAnotherFailure(t *testing.T) {
	turn := FailedTurn{Request: "example", Start: 2, Error: 4}
	for _, c := range []struct {
		other FailedTurn
		same  bool
	}{{turn, true}, {FailedTurn{"example", 2, 6}, true}, {FailedTurn{"example", 7, 9}, false}, {FailedTurn{"another", 2, 4}, false}, {FailedTurn{}, false}, {FailedTurn{"example", 2, 0}, false}} {
		if turn.SameTurn(c.other) != c.same {
			t.Errorf("%+v", c.other)
		}
	}
	if (FailedTurn{}).SameTurn(FailedTurn{}) {
		t.Error("two unknown turns are not one turn")
	}
}

func TestTheNextLaneStepIsTheFirstReadyOneFurtherDown(t *testing.T) {
	steps := func(edit func([]LaneStep)) []LaneStep {
		s := []LaneStep{
			{ID: "primary", Model: "example-large", Group: "a"},
			{ID: "middle", Model: "example-middle", Group: "b", MovesLanes: true, Ready: true},
			{ID: "small", Model: "example-small", Group: "c", MovesLanes: true, Ready: true},
		}
		if edit != nil {
			edit(s)
		}
		return s
	}
	never := func(string) bool { return false }
	family := []LaneStep{{ID: "primary", Model: "claude-opus-example"}, {ID: "older", Model: "claude-opus-example-older", MovesLanes: true, Ready: true}, {ID: "other", Model: "claude-sonnet-example", MovesLanes: true, Ready: true}}
	if got, stay := NextLaneStep(family, "claude-opus-example", SpentModels{Families: []string{"opus"}}, never); got.ID != "other" || stay != "" {
		t.Errorf("past the family that is blocked: %q %q", got.ID, stay)
	}
	if got, stay := NextLaneStep(family, "claude-opus-example", SpentModels{All: true}, never); got.ID != "" || stay != LaneStayStepsNotReady {
		t.Errorf("with every model blocked: %q %q", got.ID, stay)
	}
	for name, c := range map[string]struct {
		steps []LaneStep
		model string
		tried func(string) bool
		want  string
		stay  LaneStay
	}{
		"from the first model":           {steps(nil), "example-large", never, "middle", ""},
		"another spelling of its model":  {steps(nil), "Example-Large[1m]", never, "middle", ""},
		"from the middle":                {steps(nil), "example-middle", never, "small", ""},
		"never up from the last":         {steps(nil), "example-small", never, "", LaneStayLastStep},
		"a model not on the list":        {steps(nil), "example-other", never, "", LaneStayNotListed},
		"no model":                       {steps(nil), "", never, "", LaneStayNotListed},
		"the middle does not move lanes": {steps(func(s []LaneStep) { s[1].MovesLanes = false }), "example-large", never, "small", ""},
		"the middle shares its limit":    {steps(func(s []LaneStep) { s[1].Group = "a" }), "example-large", never, "small", ""},
		"the middle is not ready":        {steps(func(s []LaneStep) { s[1].Ready = false }), "example-large", never, "small", ""},
		"none is ready":                  {steps(func(s []LaneStep) { s[1].Ready, s[2].Ready = false, false }), "example-large", never, "", LaneStayStepsNotReady},
		"the middle was tried":           {steps(nil), "example-large", func(id string) bool { return id == "middle" }, "small", ""},
		"all were tried":                 {steps(nil), "example-large", func(string) bool { return true }, "", LaneStayTried},
		"none moves lanes":               {steps(func(s []LaneStep) { s[1].MovesLanes, s[2].MovesLanes = false, false }), "example-large", never, "", LaneStayLastStep},
	} {
		got, stay := NextLaneStep(c.steps, c.model, SpentModels{}, c.tried)
		if got.ID != c.want || stay != c.stay {
			t.Errorf("%s: %q %q, want %q %q", name, got.ID, stay, c.want, c.stay)
		}
	}
}

func TestALaneMoveNeverRaisesTheEffort(t *testing.T) {
	for _, c := range [][3]string{{"high", "low", "low"}, {"low", "high", "low"}, {"medium", "", "medium"}, {"", "high", ""}, {"medium", "medium", "medium"}, {"strange", "low", "strange"}} {
		if got := LaneEffort(c[0], c[1]); got != c[2] {
			t.Errorf("a lane at %q and a step at %q: %q, want %q", c[0], c[1], got, c[2])
		}
	}
}

func TestASavedLaneStepStandsOnlyWhereAFreshChoiceCouldTakeIt(t *testing.T) {
	step := func(id, group string) LaneStep {
		return LaneStep{ID: id, Model: "example-" + id, Group: group, MovesLanes: true, Ready: true}
	}
	a, b, c := step("a", "a"), step("b", "b"), step("c", "c")
	off, unready, same := c, c, c
	off.MovesLanes, unready.Ready, same.Group = false, false, "b"
	for name, x := range map[string]struct {
		steps []LaneStep
		spent SpentModels
		want  bool
	}{
		"below the lane's own":       {[]LaneStep{a, b, c}, SpentModels{}, true},
		"with a ready step between":  {[]LaneStep{a, b, step("d", "d"), c}, SpentModels{}, true},
		"above the lane's own":       {[]LaneStep{a, c, b}, SpentModels{}, false},
		"the lane's own is gone":     {[]LaneStep{a, c}, SpentModels{}, false},
		"the step is gone":           {[]LaneStep{a, b}, SpentModels{}, false},
		"in the group of its own":    {[]LaneStep{a, b, same}, SpentModels{}, false},
		"it does not move lanes now": {[]LaneStep{a, b, off}, SpentModels{}, false},
		"it is not ready":            {[]LaneStep{a, b, unready}, SpentModels{}, false},
		"the whole login is spent":   {[]LaneStep{a, b, c}, SpentModels{All: true}, false},
	} {
		if s, ok := LaneStepStands(x.steps, "example-b", "c", x.spent); ok != x.want || ok && s.ID != "c" {
			t.Errorf("%s: %+v %v", name, s, ok)
		}
	}
}

func TestALaneThatIsParkedForAChangeHasNothingQueued(t *testing.T) {
	p := ParkedLane{Facts: LaneFacts{Verified: true, Errored: true, InputKnown: true, ClassKnown: true, Class: ErrRateLimit, Queued: 1}, OnlyOwnRetry: true, Counted: true,
		Options: ThreadOptions{Read: true, OptionsKnown: true, State: Error, Queued: 1, Provider: "example"}, Failure: LaneFailure{Turn: FailedTurn{Request: "example", Start: 2, Error: 4}, Class: ErrRateLimit}}
	if got := LaneParked(p, "example"); got != LaneStayOwnRetry {
		t.Fatalf("%q", got)
	}
}

func TestWhatIsQueuedOnALaneSaysWhyItStays(t *testing.T) {
	now := time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC)
	limited := LaneFacts{Verified: true, Errored: true, InputKnown: true, ClassKnown: true, Class: ErrRateLimit, Queued: 1}
	at := func(in time.Duration, queued int) LaneFacts {
		f := limited
		f.ResetsAt, f.Queued = now.Add(in), queued
		return f
	}
	for name, c := range map[string]struct {
		facts   LaneFacts
		own     bool
		want    LaneStay
		release bool
	}{
		"nothing":                         {at(5*time.Hour, 0), false, "", false},
		"its own retry, long before":      {at(5*time.Hour, 1), true, "", true},
		"its own retry, the reset is due": {at(10*time.Minute, 1), true, LaneStayOwnRetry, false},
		"a message":                       {at(5*time.Hour, 1), false, LaneStayQueued, false},
	} {
		why, release := LaneQueueStays(c.facts, c.own, c.facts.ResetsAt, now, 30*time.Minute)
		if why != c.want || release != c.release {
			t.Errorf("%s: %q %v, want %q %v", name, why, release, c.want, c.release)
		}
	}
}
