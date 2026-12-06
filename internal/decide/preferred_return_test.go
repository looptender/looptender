package decide

import (
	"testing"
	"time"
)

var rt0 = time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)

func returnPolicy() ReturnPolicy {
	return ReturnPolicy{MinAfter: time.Hour, RetryEvery: 30 * time.Minute, RetryMax: 4 * time.Hour, MinOnRoute: 30 * time.Minute, MaxProbesPerDay: 12}
}

func TestReturnBackoffDoublesToTheCap(t *testing.T) {
	p := returnPolicy()
	want := []time.Duration{0, 30 * time.Minute, time.Hour, 2 * time.Hour, 4 * time.Hour, 4 * time.Hour, 4 * time.Hour}
	for failed, w := range want {
		if got := ReturnBackoff(p, failed); got != w {
			t.Errorf("failed=%d: %v, want %v", failed, got, w)
		}
	}
	p.RetryMax = 0 // unset: never capped, still growing
	if got := ReturnBackoff(p, 4); got != 4*time.Hour {
		t.Errorf("uncapped: %v", got)
	}
}

func TestChooseReturn(t *testing.T) {
	at := func(d time.Duration) time.Time { return rt0.Add(d) }
	primary := ReturnRoute{ID: "primary", LeftAt: rt0, ResetsAt: at(3 * time.Hour)}
	middle := ReturnRoute{ID: "fallback-a", LeftAt: at(time.Hour)}
	cases := []struct {
		name   string
		in     ReturnInput
		want   string
		reason string
		capped bool
	}{
		{name: "before the reset nothing is due", in: ReturnInput{Now: at(2 * time.Hour), OnRouteSince: rt0, Routes: []ReturnRoute{primary}}, reason: ReturnNotDue},
		{name: "after the reset the primary is due", in: ReturnInput{Now: at(3 * time.Hour), OnRouteSince: rt0, Routes: []ReturnRoute{primary}}, want: "primary"},
		{name: "no reset reported waits min_after", in: ReturnInput{Now: at(59 * time.Minute), OnRouteSince: rt0, Routes: []ReturnRoute{{ID: "primary", LeftAt: rt0}}}, reason: ReturnNotDue},
		{name: "no reset reported, min_after passed", in: ReturnInput{Now: at(time.Hour), OnRouteSince: rt0, Routes: []ReturnRoute{{ID: "primary", LeftAt: rt0}}}, want: "primary"},
		{name: "early probes before the reported reset", in: ReturnInput{Now: at(time.Hour), OnRouteSince: rt0, Routes: []ReturnRoute{primary}, Policy: ReturnPolicy{MinAfter: time.Hour, RetryEvery: 30 * time.Minute, RetryMax: 4 * time.Hour, Early: true}}, want: "primary"},
		{name: "early never waits past the reported reset", in: ReturnInput{Now: at(20 * time.Minute), OnRouteSince: rt0, Routes: []ReturnRoute{{ID: "primary", LeftAt: rt0, ResetsAt: at(20 * time.Minute)}}, Policy: ReturnPolicy{MinAfter: time.Hour, Early: true}}, want: "primary"},
		{name: "minimum time on the current route", in: ReturnInput{Now: at(3*time.Hour + 10*time.Minute), OnRouteSince: at(3 * time.Hour), Routes: []ReturnRoute{primary}}, reason: ReturnMinOnRoute},
		{name: "the most preferred due route wins", in: ReturnInput{Now: at(4 * time.Hour), OnRouteSince: at(2 * time.Hour), Routes: []ReturnRoute{primary, middle}}, want: "primary"},
		{name: "a less preferred route is probed while a better one is not due", in: ReturnInput{Now: at(2*time.Hour + 30*time.Minute), OnRouteSince: at(2 * time.Hour), Routes: []ReturnRoute{primary, middle}}, want: "fallback-a"},
		{name: "a skipped route is never chosen", in: ReturnInput{Now: at(5 * time.Hour), OnRouteSince: at(2 * time.Hour), Routes: []ReturnRoute{{ID: "primary", LeftAt: rt0, Skip: "disabled"}, middle}}, want: "fallback-a"},
		{name: "every route skipped", in: ReturnInput{Now: at(5 * time.Hour), OnRouteSince: rt0, Routes: []ReturnRoute{{ID: "primary", Skip: "disabled"}}}, reason: ReturnNone},
		{name: "no route above", in: ReturnInput{Now: at(5 * time.Hour), OnRouteSince: rt0}, reason: ReturnNone},
		{name: "backoff after a failed probe", in: ReturnInput{Now: at(3*time.Hour + 50*time.Minute), OnRouteSince: rt0, Routes: []ReturnRoute{{ID: "primary", LeftAt: rt0, ResetsAt: at(3 * time.Hour), Failed: 2, LastTry: at(3 * time.Hour)}}}, reason: ReturnNotDue},
		{name: "backoff passed", in: ReturnInput{Now: at(4 * time.Hour), OnRouteSince: rt0, Routes: []ReturnRoute{{ID: "primary", LeftAt: rt0, ResetsAt: at(3 * time.Hour), Failed: 2, LastTry: at(3 * time.Hour)}}}, want: "primary"},
		{name: "a reset passing after a failed early probe is probed at once", in: ReturnInput{Now: at(3 * time.Hour), OnRouteSince: rt0, Routes: []ReturnRoute{{ID: "primary", LeftAt: rt0, ResetsAt: at(3 * time.Hour), Failed: 4, LastTry: at(2*time.Hour + 30*time.Minute)}}, Policy: ReturnPolicy{MinAfter: time.Hour, RetryEvery: 30 * time.Minute, RetryMax: 4 * time.Hour, Early: true}}, want: "primary"},
		{name: "daily cap reached", in: ReturnInput{Now: at(5 * time.Hour), OnRouteSince: rt0, ProbesLastDay: 12, Routes: []ReturnRoute{primary}}, reason: ReturnCapped, capped: true},
		{name: "cap not consulted when nothing is due", in: ReturnInput{Now: at(2 * time.Hour), OnRouteSince: rt0, ProbesLastDay: 12, Routes: []ReturnRoute{primary}}, reason: ReturnNotDue},
		{name: "a route never left starts from arrival on the current route", in: ReturnInput{Now: at(2*time.Hour + 59*time.Minute), OnRouteSince: at(2 * time.Hour), Routes: []ReturnRoute{{ID: "fallback-a"}}}, reason: ReturnNotDue},
	}
	for _, c := range cases {
		if c.in.Policy == (ReturnPolicy{}) {
			c.in.Policy = returnPolicy()
		}
		got := ChooseReturn(c.in)
		if got.ID != c.want || got.Capped != c.capped || (c.reason != "" && got.Reason != c.reason) {
			t.Errorf("%s: %+v, want id %q reason %q capped %v", c.name, got, c.want, c.reason, c.capped)
		}
	}
}

// A wrong implementation that probed every check after a failure would spend
// the cap within hours; the backoff keeps a day of failures well under it.
func TestReturnProbesInADayOfFailuresStayUnderTheDefaultCap(t *testing.T) {
	p := returnPolicy()
	r := ReturnRoute{ID: "primary", LeftAt: rt0}
	probes := 0
	for now := rt0; now.Before(rt0.Add(24 * time.Hour)); now = now.Add(5 * time.Minute) {
		c := ChooseReturn(ReturnInput{Now: now, OnRouteSince: rt0, ProbesLastDay: probes, Routes: []ReturnRoute{r}, Policy: p})
		if c.ID == "" {
			continue
		}
		probes++
		r.Failed++
		r.LastTry = now
	}
	if probes < 5 || probes > 10 {
		t.Errorf("probes in a day = %d, want backoff to keep it between 5 and 10", probes)
	}
}
