package decide

import (
	"testing"
	"time"
)

func TestALaneStaysUnlessItStoppedAtALimitAnotherModelHelpsWith(t *testing.T) {
	now := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	base := LaneFacts{Verified: true, Errored: true, InputKnown: true, ClassKnown: true, Class: ErrRateLimit, ResetsAt: now.Add(48 * time.Hour), Window: LimitWindow{Key: "seven_day_opus"}}
	for name, c := range map[string]struct {
		edit func(*LaneFacts)
		own  bool
		want LaneStay
	}{
		"a limit of one model":              {func(*LaneFacts) {}, false, ""},
		"a limit with no reset time":        {func(f *LaneFacts) { f.ResetsAt, f.Window = time.Time{}, LimitWindow{} }, false, ""},
		"not verified":                      {func(f *LaneFacts) { f.Verified = false }, false, LaneStayUnread},
		"working":                           {func(f *LaneFacts) { f.Errored = false }, false, LaneStayNotAtLimit},
		"BB's own retry is queued":          {func(f *LaneFacts) { f.Queued = 1 }, true, LaneStayOwnRetry},
		"a message is queued":               {func(f *LaneFacts) { f.Queued = 1 }, false, LaneStayQueued},
		"a message beside BB's own retry":   {func(f *LaneFacts) { f.Queued = 2 }, false, LaneStayQueued},
		"it asks a person":                  {func(f *LaneFacts) { f.WaitingOnPerson = true }, false, LaneStayPerson},
		"whether it asks is not known":      {func(f *LaneFacts) { f.InputKnown = false }, false, LaneStayUnread},
		"its log could not be read":         {func(f *LaneFacts) { f.ClassKnown = false }, false, LaneStayUnread},
		"a refusal":                         {func(f *LaneFacts) { f.Class = ErrRefused }, false, LaneStayNotAtLimit},
		"a restriction":                     {func(f *LaneFacts) { f.Class = ErrRestricted }, false, LaneStayNotAtLimit},
		"an unknown error":                  {func(f *LaneFacts) { f.Class = ErrUnknown }, false, LaneStayNotAtLimit},
		"the provider is still retrying":    {func(f *LaneFacts) { f.Retrying = true }, false, LaneStayRetrying},
		"the reset has passed":              {func(f *LaneFacts) { f.ResetsAt = now }, false, LaneStayResetPassed},
		"the reset is near":                 {func(f *LaneFacts) { f.ResetsAt = now.Add(20 * time.Minute) }, false, LaneStayResetSoon},
		"a limit of the whole login":        {func(f *LaneFacts) { f.Window = LimitWindow{Key: "seven_day"} }, false, LaneStayAccountLimit},
		"a five-hour limit, all of a login": {func(f *LaneFacts) { f.Window = LimitWindow{Key: "five_hour"} }, false, LaneStayAccountLimit},
	} {
		f := base
		c.edit(&f)
		if got := LaneStaysAtLimit(f, c.own, now, 30*time.Minute); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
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
		got, stay := NextLaneStep(c.steps, c.model, c.tried)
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
