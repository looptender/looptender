package decide

import (
	"testing"
	"time"
)

func TestWhereALaneGoesBackTo(t *testing.T) {
	now := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	policy := ReturnPolicy{MinAfter: time.Hour, RetryEvery: 30 * time.Minute, RetryMax: 4 * time.Hour, MaxProbesPerDay: 4}
	free := LaneWayBack{At: now.Add(-5 * time.Hour), ResetsAt: now, GoesBack: true, Listed: true}
	with := func(edit func(*LaneWayBack)) LaneWayBack {
		w := free
		edit(&w)
		return w
	}
	shut := with(func(w *LaneWayBack) { w.ResetsAt = now.Add(time.Minute) })
	open := func(since, worked time.Duration) LaneWayBack {
		return with(func(w *LaneWayBack) { w.ResetsAt, w.At, w.WorkedAt = time.Time{}, now.Add(-since), now.Add(-worked) })
	}
	for name, c := range map[string]struct {
		ways  []LaneWayBack
		inDay int
		at    int
		why   LaneStay
	}{
		"nowhere":                            {nil, 0, -1, ""},
		"the reset has passed":               {[]LaneWayBack{free}, 9, 0, ""},
		"it has not":                         {[]LaneWayBack{shut}, 0, -1, LaneStayBeforeReset},
		"something newer shows it limited":   {[]LaneWayBack{with(func(w *LaneWayBack) { w.Limited = true })}, 0, -1, LaneStayStillLimited},
		"it left the list":                   {[]LaneWayBack{with(func(w *LaneWayBack) { w.Listed = false })}, 0, -1, LaneStayNotListed},
		"the step says stay":                 {[]LaneWayBack{with(func(w *LaneWayBack) { w.GoesBack = false })}, 0, -1, LaneStayReturnOff},
		"both are free":                      {[]LaneWayBack{free, free}, 0, 0, ""},
		"only the nearer one":                {[]LaneWayBack{shut, free}, 0, 1, ""},
		"only the further one":               {[]LaneWayBack{free, shut}, 0, 0, ""},
		"the further one past a stay":        {[]LaneWayBack{free, with(func(w *LaneWayBack) { w.GoesBack = false })}, 0, -1, LaneStayReturnOff},
		"no reset, and a check since":        {[]LaneWayBack{open(2*time.Hour, time.Minute)}, 0, 0, ""},
		"no reset, too early":                {[]LaneWayBack{open(50*time.Minute, time.Minute)}, 0, -1, LaneStayNoCheck},
		"no reset, a check from before":      {[]LaneWayBack{open(3*time.Hour, 150*time.Minute)}, 0, -1, LaneStayNoCheck},
		"no reset, never checked":            {[]LaneWayBack{with(func(w *LaneWayBack) { w.ResetsAt = time.Time{} })}, 0, -1, LaneStayNoCheck},
		"no reset, spaced after two returns": {[]LaneWayBack{open(90*time.Minute, time.Minute)}, 3, -1, LaneStayNoCheck},
		"no reset, long enough after them":   {[]LaneWayBack{open(121*time.Minute, time.Second)}, 3, 0, ""},
		"no reset, past the day's cap":       {[]LaneWayBack{open(5*time.Hour, time.Minute)}, 4, -1, LaneStayDayCap},
	} {
		if at, why := ChooseLaneReturn(c.ways, policy, c.inDay, now); at != c.at || why != c.why {
			t.Errorf("%s: %d %q, want %d %q", name, at, why, c.at, c.why)
		}
	}
}

func TestOnlyAnIdleLaneMayGoBack(t *testing.T) {
	for name, c := range map[string]struct {
		edit func(*ParkedLane)
		want LaneStay
	}{
		"idle":                         {func(*ParkedLane) {}, ""},
		"not verified":                 {func(p *ParkedLane) { p.Facts.Verified = false }, LaneStayUnread},
		"queued":                       {func(p *ParkedLane) { p.Facts.Queued = 1 }, LaneStayQueued},
		"queued since":                 {func(p *ParkedLane) { p.Options.Queued = 1 }, LaneStayBusy},
		"waiting for a person":         {func(p *ParkedLane) { p.Facts.WaitingOnPerson = true }, LaneStayPerson},
		"in an error":                  {func(p *ParkedLane) { p.Facts.Errored, p.Options.State = true, Error }, LaneStayNotIdle},
		"working":                      {func(p *ParkedLane) { p.Options.State = Active }, LaneStayNotIdle},
		"whether it asks is not known": {func(p *ParkedLane) { p.Facts.InputKnown = false }, LaneStayUnread},
		"its log could not be read":    {func(p *ParkedLane) { p.Facts.ClassKnown = false }, LaneStayUnread},
		"its counts are not shown":     {func(p *ParkedLane) { p.Counted = false }, LaneStayUnread},
		"its options are not shown":    {func(p *ParkedLane) { p.Options.OptionsKnown = false }, LaneStayUnread},
		"retrying":                     {func(p *ParkedLane) { p.Facts.Retrying = true }, LaneStayRetrying},
		"a background agent runs":      {func(p *ParkedLane) { p.Options.Background = 1 }, LaneStayBusy},
		"another provider":             {func(p *ParkedLane) { p.Options.Provider = "example-other" }, LaneStayOtherProvider},
		"no provider":                  {func(p *ParkedLane) { p.Options.Provider = "" }, LaneStayProvider},
	} {
		p := ParkedLane{Facts: LaneFacts{Verified: true, InputKnown: true, ClassKnown: true}, Counted: true, Options: ThreadOptions{Read: true, OptionsKnown: true, State: Idle, Provider: "example"}}
		c.edit(&p)
		if got := LaneIdle(p, "example"); got != c.want || c.want != "" && !c.want.Known() {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestALimitWithNoResetIsFreshOnlyForTheRetryTime(t *testing.T) {
	now := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	opus := LimitWindow{Key: "seven_day_opus"}
	for name, c := range map[string]struct {
		limit BlockedLimit
		want  bool
	}{
		"a reset to come":              {BlockedLimit{opus, now.Add(time.Minute), now.Add(-time.Hour)}, true},
		"a reset that passed":          {BlockedLimit{opus, now, now}, false},
		"no reset, just now":           {BlockedLimit{opus, time.Time{}, now.Add(-29 * time.Minute)}, true},
		"no reset, long ago":           {BlockedLimit{opus, time.Time{}, now.Add(-30 * time.Minute)}, false},
		"no reset and not known since": {BlockedLimit{Window: opus}, true},
	} {
		if got := FreshLimits([]BlockedLimit{c.limit}, 30*time.Minute, now).Covers("claude-opus-example"); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestWhenALaneGoesOnWhereItIs(t *testing.T) {
	now := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	policy := ReturnPolicy{MinAfter: time.Hour, RetryEvery: 30 * time.Minute, RetryMax: 4 * time.Hour, MaxProbesPerDay: 4}
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	for name, c := range map[string]struct {
		way   LaneWayBack
		inDay int
		want  LaneStay
	}{
		"the reset has passed":                 {LaneWayBack{At: ago(5 * time.Hour), ResetsAt: ago(LaneSettles)}, 9, ""},
		"it passed just now":                   {LaneWayBack{At: ago(5 * time.Hour), ResetsAt: ago(LaneSettles - time.Second)}, 0, LaneStaySettling},
		"it has not":                           {LaneWayBack{At: ago(5 * time.Hour), ResetsAt: now.Add(time.Second)}, 0, LaneStayBeforeReset},
		"still limited":                        {LaneWayBack{At: ago(5 * time.Hour), ResetsAt: ago(time.Hour), Limited: true}, 0, LaneStayStillLimited},
		"no time of the failure":               {LaneWayBack{ResetsAt: ago(time.Hour)}, 0, LaneStayTurnUnread},
		"a failure in the future":              {LaneWayBack{At: now.Add(time.Second), ResetsAt: ago(time.Hour)}, 0, LaneStayTurnUnread},
		"a reset from before the failure":      {LaneWayBack{At: ago(5 * time.Hour), ResetsAt: ago(6 * time.Hour)}, 0, LaneStayNoCheck},
		"no reset and nothing has worked":      {LaneWayBack{At: ago(5 * time.Hour)}, 0, LaneStayNoCheck},
		"no reset and a turn worked too early": {LaneWayBack{At: ago(5 * time.Hour), WorkedAt: ago(5*time.Hour - time.Minute)}, 0, LaneStayNoCheck},
		"no reset and a later turn worked":     {LaneWayBack{At: ago(5 * time.Hour), WorkedAt: ago(time.Hour)}, 0, ""},
		"no reset and the day is used up":      {LaneWayBack{At: ago(5 * time.Hour), WorkedAt: ago(time.Hour)}, 4, LaneStayDayCap},
	} {
		c.way.GoesBack, c.way.Listed = true, true
		if got := LaneGoesOn(c.way, policy, c.inDay, now); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	if got := LaneGoesOn(LaneWayBack{At: ago(5 * time.Hour), ResetsAt: ago(time.Hour)}, policy, 0, now); got != LaneStayNotListed {
		t.Errorf("a model that may not be used: %q", got)
	}
}
